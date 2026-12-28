"""Execute the actual fixed receiver steps against a fake GitHub CLI."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


WORKFLOW = Path(__file__).resolve().parents[2] / '.github/workflows/release-publish.yml'
DESTINATIONS = {
    'docs': ('hitkeep-docs', 'sync-public-hitkeep-release.yml'),
    'cloud': ('hitkeep-infra', 'release-deploy.yml'),
    'homebrew': ('homebrew-hitkeep', 'update-formula.yml'),
}


def step_script(job, name, workflow=WORKFLOW):
    source = re.split(r'\n  [a-z][a-z-]*:\n', workflow.read_text().split(f'\n  {job}:\n', 1)[1], maxsplit=1)[0]
    step = source.split(f'      - name: {name}\n', 1)[1]
    block = step.split('        run: |\n', 1)[1].split('\n      - ', 1)[0]
    return '\n'.join(line.removeprefix('          ') for line in block.splitlines())


class DeliveryTests(unittest.TestCase):
    def setUp(self):
        if not shutil.which('jq'):
            self.skipTest('workflow execution requires jq')
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        cli = self.root / 'gh'
        cli.write_text('''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
with open('calls.jsonl', 'a') as log:
    log.write(json.dumps(args) + '\\n')
fault = os.environ.get('FAULT', '')
repo = 'HitKeep/' + os.environ['RECEIVER_REPO']
workflow = os.environ['RECEIVER_WORKFLOW']
if args[:2] == ['run', 'watch']:
    raise SystemExit('async receiver dispatch must not block on gh run watch')
endpoint = next((arg for arg in args if arg.startswith('repos/')), '')
if endpoint.endswith('/git/ref/heads/main'):
    if os.environ['RECEIVER_REPO'] in ('hitkeep-docs', 'hitkeep-infra'):
        print('PRIVATE_API_STDERR', file=sys.stderr)
    print('a' * 40)
elif endpoint.endswith('/dispatches'):
    assert 'return_run_details=true' in args
    assert 'ref=main' in args
    if os.environ['RECEIVER_REPO'] in ('hitkeep-docs', 'hitkeep-infra'):
        print('PRIVATE_API_STDERR', file=sys.stderr)
    if fault == 'lost': sys.exit(1)
    print('' if fault == 'empty' else json.dumps({'workflow_run_id': 'bad' if fault == 'id' else 42}))
elif endpoint.endswith('/actions/runs/42'):
    if os.environ['RECEIVER_REPO'] in ('hitkeep-docs', 'hitkeep-infra'):
        print('PRIVATE_API_STDERR', file=sys.stderr)
    run = {'id': 42, 'run_attempt': 1, 'repository': {'full_name': repo}, 'head_repository': {'full_name': repo},
           'path': '.github/workflows/' + workflow, 'event': 'workflow_dispatch',
           'head_branch': 'main', 'head_sha': 'a' * 40, 'status': 'queued', 'conclusion': None}
    if fault in ('head_sha', 'event', 'head_branch', 'path', 'run_attempt'): run[fault] = 'wrong'
    if fault in ('repository', 'head_repository'): run[fault] = {'full_name': 'attacker/repo'}
    if fault == 'run_id': run['id'] = 43
    print(json.dumps(run))
else:
    raise SystemExit('unexpected API or discovery: ' + endpoint)
''')
        cli.chmod(0o755)

    def execute(self, target, fault=''):
        repo, workflow = DESTINATIONS[target]
        env = dict(os.environ, PATH=str(self.root) + os.pathsep + os.environ['PATH'],
                   RECEIVER_REPO=repo, RECEIVER_WORKFLOW=workflow, FAULT=fault,
                   TAG='v2.10.0', SOURCE_SHA='c' * 40, CONFIGURATION_SHA256='d' * 64,
                   MANIFEST_SHA256='e' * 64, ARTIFACT_SHA256='f' * 64,
                   PACKAGE_SHA256='1' * 64, ARCHIVE_SHA256='2' * 64,
                   GITHUB_OUTPUT=str(self.root / 'output'), RUNNER_TEMP=str(self.root))
        result = subprocess.run(['bash', '-euo', 'pipefail', '-c', step_script(target, 'Dispatch verified receiver run asynchronously')],
                                cwd=self.root, env=env, capture_output=True, text=True)
        calls = [json.loads(line) for line in (self.root / 'calls.jsonl').read_text().splitlines()]
        return result, calls

    def test_all_receivers_dispatch_and_verify_identity_asynchronously(self):
        for target, (repo, workflow) in DESTINATIONS.items():
            with self.subTest(target=target):
                for name in ('calls.jsonl', 'output'):
                    (self.root / name).unlink(missing_ok=True)
                result, calls = self.execute(target)
                self.assertEqual(result.returncode, 0, result.stderr)
                dispatch = [call for call in calls if any(arg.endswith('/dispatches') for arg in call)]
                self.assertEqual(len(dispatch), 1)
                self.assertIn(f'repos/HitKeep/{repo}/actions/workflows/{workflow}/dispatches', dispatch[0])
                expected = {
                    'docs': dict(release_tag='v2.10.0', configuration_sha256='d' * 64, manifest_sha256='e' * 64),
                    'cloud': dict(stack='both', mode='deploy', release_version='v2.10.0', artifact_sha256='f' * 64,
                                  artifact_url='https://github.com/HitKeep/hitkeep/releases/download/v2.10.0/hitkeep-cloud-linux-arm64'),
                    'homebrew': dict(release_tag='v2.10.0', archive_sha256='2' * 64),
                }[target]
                expected['source_sha'] = 'c' * 40
                self.assertCountEqual([arg for arg in dispatch[0] if arg.startswith('inputs[')],
                                      [f'inputs[{key}]={value}' for key, value in expected.items()])
                self.assertFalse(any('correlation' in arg for arg in dispatch[0]))
                self.assertFalse(any(call[:2] == ['run', 'watch'] for call in calls))
                self.assertEqual(sum(f'repos/HitKeep/{repo}/actions/runs/42' in call for call in calls), 1)
                output = (self.root / 'output').read_text()
                self.assertIn('dispatched=true', output)
                self.assertIn('run_attempt=1', output)
                self.assertRegex(output, r'revision_digest=[0-9a-f]{64}')
                self.assertNotIn('a' * 40, output)
                self.assertIn(f'run_url=https://github.com/HitKeep/{repo}/actions/runs/42', output)

    def test_private_dispatch_never_exposes_api_stderr(self):
        for target in ('docs', 'cloud'):
            for fault in ('', 'lost', 'head_sha'):
                with self.subTest(target=target, fault=fault):
                    result, _ = self.execute(target, fault)
                    self.assertEqual(result.returncode == 0, fault == '')
                    self.assertNotIn('PRIVATE_API_STDERR', result.stdout + result.stderr)

    def test_unknown_dispatch_and_wrong_identity_fail_without_another_destination(self):
        for fault in ('empty', 'lost', 'id', 'run_id', 'run_attempt', 'repository', 'head_repository', 'path', 'event', 'head_branch', 'head_sha'):
            with self.subTest(fault=fault):
                for name in ('calls.jsonl', 'output'):
                    (self.root / name).unlink(missing_ok=True)
                result, calls = self.execute('docs', fault)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertEqual(sum(any(arg.endswith('/dispatches') for arg in call) for call in calls), 1)
                self.assertFalse(any('hitkeep-infra' in arg for call in calls for arg in call))
                self.assertNotIn('dispatched=true', (self.root / 'output').read_text() if (self.root / 'output').exists() else '')

    def test_leaf_retries_only_reach_summary_and_core_channel_stays_isolated(self):
        source = WORKFLOW.read_text()
        for target in DESTINATIONS:
            job = re.split(r'\n  [a-z][a-z-]*:\n', source.split(f'\n  {target}:\n', 1)[1], maxsplit=1)[0]
            self.assertIn("inputs.channel == 'all'", job)
            self.assertNotIn("inputs.channel == 'github'", job)
            for other in DESTINATIONS:
                if other != target:
                    needs = re.search(r'^    needs: (.+)$', job, re.M).group(1)
                    self.assertNotIn(other, needs)
        self.assertFalse((WORKFLOW.parents[2] / 'scripts/release/delivery.py').exists())

    def test_only_explicit_candidate_absence_skips_automatic_publication(self):
        probe = step_script('verify', 'Check whether producer run certified a candidate')
        script = 'gh() { echo "$REPLY"; return "$STATUS"; }\n' + probe
        output = self.root / 'output'
        for automatic, reply, status, expected in (
                ('true', 'false', 0, 'false'), ('true', 'true', 0, 'true'),
                ('true', '', 1, None), ('true', 'false', 1, None),
                ('true', '', 0, None), ('true', 'unexpected', 0, None),
                ('false', '', 1, 'true')):
            with self.subTest(automatic=automatic, reply=reply, status=status):
                output.write_text('')
                env = dict(os.environ, AUTOMATIC=automatic, REPLY=reply, STATUS=str(status),
                           GITHUB_REPOSITORY='HitKeep/hitkeep', SOURCE_RUN_ID='12',
                           SOURCE_RUN_ATTEMPT='2', GITHUB_OUTPUT=str(output))
                result = subprocess.run(['bash', '-c', script], cwd=self.root, env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode == 0, expected is not None, result.stderr)
                self.assertEqual(output.read_text(), '' if expected is None else f'has_candidate={expected}\n')
        verify = step_script('verify', 'Verify attested candidate manifest before publication')
        self.assertIn('--manifest-only', verify)
        self.assertNotIn('--automatic', verify, 'a discovered candidate disappearing must fail verification')

    def test_draft_candidate_resolver_has_push_access(self):
        release = WORKFLOW.with_name('release.yml').read_text()
        resolver = release.split('\n  resolve-candidate:\n', 1)[1].split('\n  build-release:\n', 1)[0]
        self.assertRegex(resolver, r'(?m)^      contents: write(?:\s+#.*)?$',
                         'GitHub only exposes draft releases to tokens with push access')

    def test_tracker_pack_step_accepts_both_native_npm_report_shapes(self):
        tracker = self.root / 'frontend/tracker'
        tracker.mkdir(parents=True)
        (tracker / 'package.json').write_text('{"version":"2.15.1"}')
        report = {'filename': 'hitkeep-tracker-2.15.1.tgz'}
        for metadata in ([report], {'@hitkeep/tracker': report}):
            npm = self.root / 'npm'
            npm.write_text('#!/usr/bin/env python3\nfrom pathlib import Path\n'
                           "Path('hitkeep-tracker-2.15.1.tgz').write_bytes(b'verified payload')\n"
                           f'print({json.dumps(metadata)!r})\n')
            npm.chmod(0o755)
            result = subprocess.run(['bash', '-euo', 'pipefail', '-c',
                                     step_script('package-tracker', 'Verify and pack tracker once', WORKFLOW.with_name('pipeline.yml'))],
                                    cwd=self.root, env=dict(os.environ, VERSION='v2.15.1',
                                                           PATH=str(self.root) + os.pathsep + os.environ['PATH']),
                                    capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((tracker / 'verified-tracker.tgz').read_bytes(), b'verified payload')

    def test_npm_checkout_is_bounded_before_trusted_publishing(self):
        job = WORKFLOW.read_text().split('\n  npm:\n', 1)[1].split('\n  images:\n', 1)[0]
        checkout = job.split('      - uses: actions/checkout@', 1)[1].split('\n      - ', 1)[0]
        self.assertRegex(checkout, r'(?m)^        timeout-minutes: [1-6]$', 'bound the npm checkout')
        self.assertIn('ref: ${{ github.sha }}', checkout)
        self.assertIn('persist-credentials: false', checkout)
        self.assertNotIn('continue-on-error', job)

    def test_archive_checkout_bounds_wait_and_keeps_tag_history(self):
        pipeline = WORKFLOW.with_name('pipeline.yml').read_text()
        job = pipeline.split('\n  build-release-archives:\n', 1)[1].split('\n  upload-release-binaries:\n', 1)[0]
        checkout = job.split('      - uses: actions/checkout@', 1)[1].split('\n      - ', 1)[0]
        self.assertRegex(checkout, r'(?m)^        timeout-minutes: [1-6]$', 'bound the archive checkout')
        self.assertIn('fetch-depth: ${{ inputs.release_prerelease && !inputs.stable_candidate && !inputs.release_source_tag && 1 || 0 }}', checkout)
        self.assertIn('ref: ${{ inputs.release_source_tag || inputs.checkout_ref || github.sha }}', checkout)
        self.assertIn('persist-credentials: false', checkout)
        self.assertNotIn('continue-on-error', job)

    def test_receiver_checkouts_leave_time_for_verification_before_dispatch(self):
        source = WORKFLOW.read_text()
        for target in DESTINATIONS:
            with self.subTest(target=target):
                job = re.split(r'\n  [a-z][a-z-]*:\n', source.split(f'\n  {target}:\n', 1)[1], maxsplit=1)[0]
                budget = int(re.search(r'^    timeout-minutes: (\d+)$', job, re.M).group(1))
                checkout = job.split('      - uses: actions/checkout@', 1)[1].split('\n      - ', 1)[0]
                match = re.search(r'^        timeout-minutes: (\d+)$', checkout, re.M)
                self.assertIsNotNone(match, 'receiver checkout needs an explicit deadline')
                limit = int(match.group(1))
                self.assertGreaterEqual(budget - limit, 3)
                self.assertLessEqual(budget, 10)
                self.assertIn('ref: ${{ github.sha }}', checkout)
                self.assertIn('persist-credentials: false', checkout)
                self.assertIn('sparse-checkout: scripts/release', checkout)
                self.assertNotIn('continue-on-error', job)
                self.assertLess(job.index('candidate.py public'), job.index('actions/create-github-app-token@'))
                self.assertEqual(job.count('gh api --method POST '), 1)

    def test_manual_candidate_jobs_check_their_direct_prerequisites(self):
        source = WORKFLOW.with_name('release.yml').read_text()
        for name, dependencies in (('build-release', ('resolve-candidate',)),
                                   ('candidate', ('resolve-candidate', 'build-release'))):
            block = re.split(r'\n  [a-z][a-z-]*:\n', source.split(f'\n  {name}:\n', 1)[1], maxsplit=1)[0]
            condition = re.search(r'^    if: \$\{\{ (.+) \}\}$', block, re.M)
            self.assertIsNotNone(condition, f'{name} must override skipped release-please status')
            expression = condition.group(1)
            self.assertIn('always()', expression)
            for dependency in dependencies:
                self.assertIn(f"needs.{dependency}.result == 'success'", expression)
                expression = expression.replace(f'needs.{dependency}.result', f"results['{dependency}']")
            expression = expression.replace('always()', 'True').replace('&&', 'and').replace('||', 'or')
            for dependency in dependencies:
                for result in ('success', 'failure', 'cancelled', 'skipped'):
                    results = dict.fromkeys(dependencies, 'success')
                    results[dependency] = result
                    self.assertEqual(eval(expression, {'__builtins__': {}}, {'results': results}), result == 'success')

    def test_release_caller_allows_every_nested_pipeline_permission(self):
        release = WORKFLOW.with_name('release.yml').read_text()
        caller = release.split('\n  build-release:\n', 1)[1].split('\n  candidate:\n', 1)[0]
        granted = dict(re.findall(r'^      ([a-z-]+): (none|read|write)(?:\s+#.*)?$', caller, re.M))
        pipeline = WORKFLOW.with_name('pipeline.yml').read_text()
        requested = re.findall(r'^      ([a-z-]+): (none|read|write)(?:\s+#.*)?$', pipeline, re.M)
        self.assertTrue(requested)
        levels = {'none': 0, 'read': 1, 'write': 2}
        for permission, level in requested:
            with self.subTest(permission=permission, requested=level):
                self.assertGreaterEqual(levels[granted.get(permission, 'none')], levels[level])

    def test_release_groups_keep_all_native_pending_runs(self):
        for path in (WORKFLOW, WORKFLOW.with_name('release.yml')):
            block = path.read_text().split('\nconcurrency:\n', 1)[1].split('\n\n', 1)[0]
            fields = dict(line.strip().split(': ', 1) for line in block.splitlines())
            with self.subTest(workflow=path.name):
                self.assertEqual(fields.get('queue'), 'max')
                self.assertEqual(fields.get('cancel-in-progress'), 'false')

    def test_activation_conditions_preserve_source_channels_and_partial_success(self):
        from types import SimpleNamespace as NS
        source = WORKFLOW.read_text()
        for flag in ('RELEASE_PUBLICATION_ENABLED', 'RELEASE_DOCS_DELIVERY_ENABLED', 'RELEASE_CLOUD_DELIVERY_ENABLED'):
            self.assertNotIn(flag, source)
        github = NS(ref='refs/heads/main', event_name='workflow_dispatch', event=NS(workflow_run=NS(conclusion='success')))
        inputs = NS(channel='all')
        needs = NS(verify=NS(outputs=NS(ready='true')), **{name: NS(result='success') for name in ('github', 'npm', 'images', 'helm')})
        def enabled(job):
            block = re.split(r'\n  [a-z][a-z-]*:\n', source.split(f'\n  {job}:\n', 1)[1], maxsplit=1)[0]
            expression = re.search(r'^    if: \$\{\{ (.+) \}\}$', block, re.M).group(1)
            expression = expression.replace('&&', 'and').replace('||', 'or')
            return eval(expression, {'__builtins__': {}}, {'github': github, 'inputs': inputs, 'needs': needs})
        self.assertTrue(enabled('verify'))
        github.ref = 'refs/heads/untrusted'
        self.assertFalse(enabled('verify'))
        github.ref = 'refs/heads/main'
        github.event_name = 'workflow_run'
        self.assertTrue(enabled('verify'))
        github.event.workflow_run.conclusion = 'failure'
        self.assertFalse(enabled('verify'))
        github.event_name = 'workflow_dispatch'
        github.event.workflow_run.conclusion = 'success'
        for channel in ('github', 'npm', 'images', 'helm'):
            inputs.channel = channel
            for target in ('github', 'npm', 'images', 'helm'):
                self.assertEqual(enabled(target), target == channel)
            for target in DESTINATIONS:
                self.assertFalse(enabled(target))
        inputs.channel = 'all'
        needs.verify.outputs.ready = 'false'
        for target in ('github', 'npm', 'images', 'helm'):
            self.assertFalse(enabled(target))
        needs.verify.outputs.ready = 'true'
        needs.npm.result = 'failure'
        self.assertFalse(enabled('cloud'))
        for target in ('docs', 'homebrew'):
            self.assertTrue(enabled(target))
        needs.github.result = 'failure'
        for target in DESTINATIONS:
            self.assertFalse(enabled(target))

    def test_summary_requires_receiver_readback(self):
        script = step_script('summary', 'Report independent destination results')
        summary = self.root / 'summary'
        results = {'docs': {'result': 'success', 'outputs': {'dispatched': 'true', 'run_url': 'https://github.com/HitKeep/hitkeep-docs/actions/runs/42'}},
                   'cloud': {'result': 'success', 'outputs': {'dispatched': 'false'}},
                   'homebrew': {'result': 'skipped', 'outputs': {}}}
        result = subprocess.run(['bash', '-euo', 'pipefail', '-c', script], cwd=self.root,
                                env=dict(os.environ, RESULTS=json.dumps(results), GITHUB_STEP_SUMMARY=str(summary)), capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        text = summary.read_text()
        self.assertIn('docs: dispatched asynchronously', text)
        self.assertIn('cloud: dispatch unverified', text)
        self.assertIn('homebrew: not attempted', text)


if __name__ == '__main__':
    unittest.main()
