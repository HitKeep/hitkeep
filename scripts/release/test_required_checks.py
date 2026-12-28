"""Run the checked-in aggregate scripts against GitHub needs-result fixtures."""
import copy
import itertools
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

from test_delivery import step_script


WORKFLOWS = Path(__file__).resolve().parents[2] / '.github/workflows'
CI_JOBS = (
    'changes',
    'lint',
    'delivery-checks',
    'email-checks',
    'test',
    'mcp-audit',
    'dashboard-checks',
    'e2e-dashboard',
    'email-review',
)
CI_FLAGS = (
    'go_lint',
    'delivery_actionlint',
    'delivery_helm',
    'delivery_goreleaser',
    'developer_docs',
    'email',
    'email_review',
    'mcp_schema',
    'mcp_audit',
    'dashboard',
    'tracker_only',
    'e2e',
)
RELEASE_JOBS = ('select', 'homebrew-source', 'homebrew-candidate', 'cross-cgo', 'helm-lifecycle')


def job_source(workflow, job):
    return re.split(r'\n  [a-z][a-z-]*:\n',
                    (WORKFLOWS / workflow).read_text().split(f'\n  {job}:\n', 1)[1], maxsplit=1)[0]


def job_predicate(workflow, job):
    source = job_source(workflow, job)
    folded = re.search(r'^    if: >-\n((?:      .+\n)+)', source, re.M)
    if folded:
        return ' '.join(line.strip() for line in folded.group(1).splitlines())
    inline = re.search(r'^    if: (.+)$', source, re.M)
    if inline:
        return inline.group(1).strip()
    return None


def expression(value, needs, event, same_repo=True, release=False):
    """Evaluate only the expression subset used by these workflow contracts."""
    values = {
        'toJSON(needs)': json.dumps(needs),
        'github.event_name': event,
        'github.repository': 'HitKeep/hitkeep',
        'github.event.pull_request.head.repo.full_name': 'HitKeep/hitkeep' if same_repo else 'contributor/hitkeep',
        'github.head_ref': 'release-please--branches--main' if release else 'fix/example',
    }
    if value in values:
        return values[value]
    value = re.sub(r'needs\.([\w-]+)\.outputs\.([\w-]+)',
                   lambda m: repr(needs.get(m[1], {}).get('outputs', {}).get(m[2], '')), value)
    value = re.sub(r'needs\.([\w-]+)\.result',
                   lambda m: repr(needs.get(m[1], {}).get('result', '')), value)
    for key in sorted(values, key=len, reverse=True):
        value = value.replace(key, repr(values[key]))
    value = value.replace('&&', ' and ').replace('||', ' or ')
    return eval(value, {'__builtins__': {}}, {'always': lambda: True, 'startsWith': str.startswith})


def all_ci_outputs(enabled=True, shards='["database","server-auth","server-admin-user","rest"]'):
    outputs = {flag: ('true' if enabled else 'false') for flag in CI_FLAGS}
    outputs['go_race_shards'] = shards if enabled else '[]'
    return outputs


class RequiredChecksTests(unittest.TestCase):
    def execute(self, workflow, job, step, needs, event='pull_request', same_repo=True, release=False):
        source = job_source(workflow, job)
        env = dict(os.environ, GITHUB_REPOSITORY='HitKeep/hitkeep')
        for key, value in re.findall(r'^          ([A-Z_]+): \$\{\{ (.+) \}\}$', source, re.M):
            env[key] = str(expression(value, needs, event, same_repo, release))
        script = step_script(job, step, WORKFLOWS / workflow)
        script = re.sub(r'\$\{\{ (.+?) \}\}',
                        lambda m: str(expression(m[1], needs, event, same_repo, release)), script)
        return subprocess.run(['bash', '-euo', 'pipefail', '-c', script],
                              env=env, capture_output=True, text=True)

    def ci(self, needs, event='pull_request'):
        return self.execute('ci.yml', 'required-ci', 'Enforce CI results', needs, event)

    def release(self, needs, event='pull_request', same_repo=True, release=False):
        return self.execute('release-validation.yml', 'required', 'Enforce selected validation',
                            needs, event, same_repo, release)

    def test_ci_requires_every_selected_job_and_agrees_with_job_predicates(self):
        scenarios = [
            ('pull_request', all_ci_outputs(True)),
            ('pull_request', {**all_ci_outputs(False), 'developer_docs': 'true'}),
            ('pull_request', {**all_ci_outputs(False), 'dashboard': 'true', 'e2e': 'true'}),
            ('pull_request', {**all_ci_outputs(False), 'go_lint': 'true', 'go_race_shards': '["rest"]', 'email': 'true'}),
            ('schedule', {**all_ci_outputs(True), 'email_review': 'false'}),
            ('workflow_dispatch', {**all_ci_outputs(True), 'email_review': 'false'}),
        ]
        for event, outputs in scenarios:
            with self.subTest(event=event, outputs=outputs):
                needs = {'changes': {'result': 'success', 'outputs': outputs}}
                for job in CI_JOBS:
                    if job == 'changes':
                        continue
                    predicate = job_predicate('ci.yml', job)
                    self.assertIsNotNone(predicate, job)
                    enabled = bool(expression(predicate, needs, event))
                    needs[job] = {'result': 'success' if enabled else 'skipped'}
                self.assertEqual(self.ci(needs, event).returncode, 0, self.ci(needs, event).stderr)

                for job in CI_JOBS:
                    for bad in ('failure', 'cancelled', '', None, True, 'neutral', 'skipped', 'success'):
                        if bad == needs[job]['result']:
                            continue
                        broken = copy.deepcopy(needs)
                        broken[job]['result'] = bad
                        self.assertNotEqual(self.ci(broken, event).returncode, 0, (job, bad))
                    missing = copy.deepcopy(needs)
                    del missing[job]
                    self.assertNotEqual(self.ci(missing, event).returncode, 0, job)

    def test_ci_rejects_missing_flags_bad_events_and_skipped_scheduled_checks(self):
        base_needs = {job: {'result': 'success'} for job in CI_JOBS}
        base_needs['changes'] = {'result': 'success', 'outputs': all_ci_outputs(True)}
        self.assertNotEqual(self.ci(base_needs, 'push').returncode, 0)

        for bad_flag in ('', 'TRUE', 'null', True, None):
            broken = copy.deepcopy(base_needs)
            broken['changes']['outputs']['go_lint'] = bad_flag
            self.assertNotEqual(self.ci(broken, 'pull_request').returncode, 0, bad_flag)

        for event in ('schedule', 'workflow_dispatch'):
            skipped = copy.deepcopy(base_needs)
            skipped['email-review']['result'] = 'skipped'
            skipped['changes']['outputs']['email_review'] = 'false'
            self.assertEqual(self.ci(skipped, event).returncode, 0)
            skipped['changes']['outputs']['go_lint'] = 'false'
            skipped['lint']['result'] = 'skipped'
            self.assertNotEqual(self.ci(skipped, event).returncode, 0, event)

    @unittest.skipUnless(shutil.which('jq'), 'workflow execution requires jq')
    def test_release_selector_counts_each_rename_once_and_checks_both_paths(self):
        script = job_source('release-validation.yml', 'select').split('        run: |\n', 1)[1]
        script = 'curl() { printf "%s" "$PAGE"; }\n' + script
        for change, selected in (
            (dict(status='renamed', previous_filename='go.mod', filename='old.txt'),
             {'run_cross_cgo', 'run_helm', 'run_homebrew'}),
            (dict(status='renamed', previous_filename='scripts/release/package-source.sh', filename='scripts/helm-smoke.sh'),
             {'run_homebrew', 'run_helm'}),
            (dict(status='modified', previous_filename='go.mod', filename='old.txt'), set()),
            (dict(status='renamed', filename='old.txt'), None),
        ):
            with self.subTest(change=change), tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp) / 'output'
                env = dict(PATH=os.environ['PATH'], GITHUB_OUTPUT=str(output), GITHUB_TOKEN='',
                           GITHUB_API_URL='https://example.invalid', PR_NUMBER='1', CHANGED_FILES='1',
                           GITHUB_REPOSITORY='HitKeep/hitkeep', HEAD_REPOSITORY='HitKeep/hitkeep',
                           HEAD_REF='release-please--branches--main', PAGE=json.dumps([change]))
                run = subprocess.run(['bash', '-euo', 'pipefail', '-c', script], env=env,
                                     capture_output=True, text=True)
                if selected is None:
                    self.assertNotEqual(run.returncode, 0)
                    continue
                self.assertEqual(run.returncode, 0, run.stderr)
                flags = dict(line.split('=', 1) for line in output.read_text().splitlines())
                for key in ('run_cross_cgo', 'run_helm', 'run_homebrew'):
                    self.assertEqual(flags[key], 'true' if key in selected else 'false')

    def test_release_selection_truth_table_and_actual_job_predicates_agree(self):
        for event, cross, helm, brew in itertools.product(
                ('pull_request', 'workflow_dispatch'), ('true', 'false'), ('true', 'false'), ('true', 'false')):
            with self.subTest(event=event, cross=cross, helm=helm, brew=brew):
                want_cross = event == 'workflow_dispatch' or cross == 'true'
                want_helm = event == 'workflow_dispatch' or helm == 'true'
                want_brew = event == 'workflow_dispatch' or brew == 'true'
                needs = {job: {'result': 'skipped'} for job in RELEASE_JOBS}
                needs['select'] = {
                    'result': 'success' if event == 'pull_request' else 'skipped',
                    'outputs': {
                        'run_cross_cgo': cross if event == 'pull_request' else '',
                        'run_helm': helm if event == 'pull_request' else '',
                        'run_homebrew': brew if event == 'pull_request' else '',
                    },
                }
                for job, enabled in (
                    ('cross-cgo', want_cross),
                    ('helm-lifecycle', want_helm),
                    ('homebrew-source', want_brew),
                    ('homebrew-candidate', want_brew),
                ):
                    predicate = job_predicate('release-validation.yml', job)
                    self.assertIsNotNone(predicate, job)
                    self.assertEqual(bool(expression(predicate, needs, event)), enabled, job)
                    needs[job]['result'] = 'success' if enabled else 'skipped'
                self.assertEqual(self.release(needs, event).returncode, 0)
                for job in RELEASE_JOBS:
                    for bad in ('failure', 'cancelled', '', None, True, 'neutral', 'skipped'):
                        if bad == 'skipped' and needs[job]['result'] == 'skipped':
                            continue
                        broken = copy.deepcopy(needs)
                        broken[job]['result'] = bad
                        self.assertNotEqual(self.release(broken, event).returncode, 0, (job, bad))
                    broken = copy.deepcopy(needs)
                    del broken[job]
                    self.assertNotEqual(self.release(broken, event).returncode, 0, job)

    def test_selector_output_must_be_a_boolean_string(self):
        for key in ('run_cross_cgo', 'run_helm', 'run_homebrew'):
            for bad in ('', 'TRUE', 'null', True, False, None, [], {}):
                needs = {job: {'result': 'skipped'} for job in RELEASE_JOBS}
                needs['select'] = {
                    'result': 'success',
                    'outputs': {'run_cross_cgo': 'false', 'run_helm': 'false', 'run_homebrew': 'false', key: bad},
                }
                self.assertNotEqual(self.release(needs).returncode, 0, (key, bad))

    def test_aggregates_use_only_current_run_dependencies_and_all_matrix_results(self):
        for workflow, job, dependencies in (('ci.yml', 'required-ci', CI_JOBS),
                                            ('release-validation.yml', 'required', RELEASE_JOBS)):
            source = job_source(workflow, job)
            self.assertIn('    if: always()\n', source)
            declared = re.search(r'    needs:\n((?:      - .+\n)+)', source)[1]
            self.assertCountEqual(re.findall(r'      - (.+)', declared), dependencies)
            self.assertIn('RESULTS: ${{ toJSON(needs) }}', source)
            # No API lookup, checkout, historical SHA or synthetic status can replace needs.
            self.assertNotIn('uses:', source)
            self.assertNotRegex(source, r'\b(gh|curl|wget)\b|continue-on-error|head_sha|GITHUB_TOKEN')
        self.assertIn('fromJSON(needs.changes.outputs.go_race_shards)', job_source('ci.yml', 'test'))
        self.assertIn('fail-fast: false', job_source('ci.yml', 'test'))
        self.assertIn('fail-fast: false', job_source('release-validation.yml', 'homebrew-candidate'))

    def test_all_required_contexts_are_eligible_on_every_main_pr(self):
        for workflow, job, name in (('ci.yml', 'required-ci', 'Required CI'),
                                    ('release-validation.yml', 'required', 'Required release validation'),
                                    ('zizmor.yml', 'zizmor', 'Run zizmor'),
                                    ('govulncheck.yml', 'govulncheck', 'Run govulncheck')):
            source = (WORKFLOWS / workflow).read_text()
            trigger = re.search(r'^  pull_request:([^\n]*(?:\n    .*)*)', source, re.M)
            self.assertIsNotNone(trigger, workflow)
            self.assertNotRegex(trigger[0], r'paths|branches-ignore|types:')
            self.assertIn(f'name: {name}', job_source(workflow, job))
            self.assertNotIn('pull_request_target:', source)
        self.assertIn("github.event_name == 'pull_request'", job_source('ci.yml', 'email-review'))


if __name__ == '__main__':
    unittest.main()
