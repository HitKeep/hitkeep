"""Exercise publication retry and receiver readback without network or credentials."""
import contextlib
import copy
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import candidate
import reconcile
from test_delivery import step_script


class ReconciliationTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.manifest = {
            'schema_version': 1, 'tag': 'v2.10.1', 'source_commit': 'a' * 40, 'producer_workflow_sha': 'b' * 40,
            'producer_run_id': 12, 'producer_run_attempt': 2, 'image_digest': 'sha256:' + 'c' * 64,
            'docs_revision': 'd' * 40, 'checks': dict.fromkeys(candidate.CHECKS, 'success'),
            'artifacts': [{'name': name, 'type': kind, 'sha256': reconcile.digest(name.encode())}
                          for name, kind in candidate.required_files('2.10.1').items()],
        }
        self.raw = json.dumps(self.manifest).encode()
        self.sha = reconcile.digest(self.raw)
        self.release = dict(tag_name='v2.10.1', draft=False, prerelease=False, body='',
                            html_url=reconcile.PUBLIC + '/releases/tag/v2.10.1',
                            assets=[dict(name=i['name'], digest='sha256:' + i['sha256']) for i in self.manifest['artifacts']]
                            + [dict(name='release-candidate.json', digest='sha256:' + self.sha)])
        (self.root / 'release.json').write_text(json.dumps(self.release))
        self.tap = self.root / 'hitkeep.rb'
        archive = 'hitkeep-source-2.10.1.tar.gz'
        self.tap.write_text(f'  url "{reconcile.PUBLIC}/releases/download/v2.10.1/{archive}"\n'
                            f'  sha256 "{reconcile.digest(archive.encode())}"\n')
        data = self.root / 'src/data'
        data.mkdir(parents=True)
        (data / 'product-release.json').write_text(json.dumps(dict(
            latest=dict(tag='v2.10.1', version='2.10.1', releaseUrl=self.release['html_url']),
            featured=dict(version='2.10.0'))))
        (data / 'product-configuration.json').write_text('{"release_tag":"v2.10.1","release_version":"2.10.1"}')
        (self.root / 'revision.txt').write_text('1' * 40)
        content = self.root / 'src/content'
        for locale in ('', 'de', 'es', 'fr', 'it', 'nl', 'pt'):
            directory = content / 'docs' / locale if locale else content
            (directory / 'blog').mkdir(parents=True)

    def publication(self, run, **changes):
        needs = {'verify': dict(result='success', outputs=dict(
            ready='true', tag='v2.10.1', source_sha='a' * 40, candidate_sha256=self.sha))}
        for name in reconcile.CHANNELS:
            result = changes.get(name, 'success')
            outputs = {}
            if result == 'success' and name in reconcile.RECEIVERS:
                repo, _ = reconcile.RECEIVERS[name]
                outputs = dict(dispatched='true', run_url=f'https://github.com/{repo}/actions/runs/42',
                               run_attempt='1', revision_digest=reconcile.digest(b'd' * 40))
            needs[name] = dict(result=result, outputs=outputs)
        env = dict(os.environ, GITHUB_STEP_SUMMARY=str(self.root / 'summary'), RESULTS=json.dumps(needs),
                   GITHUB_RUN_ID=str(run), GITHUB_RUN_ATTEMPT='1', GITHUB_REPOSITORY=candidate.REPO,
                   GITHUB_SHA='f' * 40, SOURCE_RUN_ID='12', SOURCE_RUN_ATTEMPT='2')
        subprocess.run(['bash', '-eu', '-c', step_script('summary', 'Report independent destination results')],
                       cwd=self.root, env=env, check=True)
        return json.loads((self.root / 'publication.json').read_text())

    def receiver(self, name, conclusion='success', **changes):
        repo, workflow = reconcile.RECEIVERS[name]
        root = self.root / f'{name}-42-1'
        root.mkdir(exist_ok=True)
        run = dict(id=42, run_attempt=1, repository=dict(full_name=repo), head_repository=dict(full_name=repo),
                   head_branch='main', head_sha='d' * 40, path='.github/workflows/' + workflow,
                   event='workflow_dispatch', status='completed', conclusion=conclusion)
        run.update(changes)
        (root / 'run.json').write_text(json.dumps(run))
        names = {
            'docs': ['Authenticate and validate public release', 'Commit verified public release metadata',
                     'Build exact synchronized documentation',
                     'Deploy exact public release documentation / Publish verified site artifact',
                     'Record independent docs delivery result'],
            'cloud': ['validate', 'prod-eu', 'prod-us'],
            'homebrew': ['verify', 'publish'],
        }[name]
        jobs = [dict(run_id=42, run_attempt=1, head_sha='d' * 40, name=job,
                     conclusion='skipped' if job in ('Commit verified public release metadata', 'publish') else 'success')
                for job in names]
        (root / 'jobs.json').write_text(json.dumps(dict(jobs=jobs, total_count=len(jobs))))
        if name == 'docs':
            (root / 'delivery.txt').write_text(f"Release: v2.10.1\nDocs revision: {'1' * 40}\nMetadata: skipped\nDeployment: success\n")
        if name == 'cloud':
            sha = reconcile.digest(b'hitkeep-cloud-linux-arm64')
            identity = f'HITKEEP_DEPLOYMENT version=v2.10.1 installed_sha256={sha} running_sha256={sha} health=healthy'
            (root / 'delivery.txt').write_text(f'prod-us: {identity} result=unchanged\nprod-eu: {identity} result=deployed\n')
        return root

    def report(self, receipts):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            complete = reconcile.reconcile(self.raw, receipts, self.root, self.root, self.tap)
        return complete, output.getvalue().split('Effective results and recovery links')[-1]

    def publish_jobs(self, receipt, second, *names):
        run, attempt = receipt['run_id'], receipt['attempt']
        root = self.root / f'publisher-{run}-{attempt}'
        root.mkdir(exist_ok=True)
        rows = [dict(name=name, run_id=run, run_attempt=attempt, head_sha=receipt['revision'],
                     started_at=f'2026-12-27T07:35:{second:02d}Z', conclusion=receipt['results'].get(name, 'success'))
                for name in (*names, 'summary')]
        (root / 'jobs.json').write_text(json.dumps(dict(jobs=rows, total_count=len(rows))))

    def test_publisher_retries_follow_summary_times_across_manual_runs(self):
        for name in reconcile.RECEIVERS:
            self.receiver(name)
        initial = self.publication(61)
        manual = self.publication(62, **{name: 'skipped' for name in reconcile.CHANNELS if name != 'npm'})
        late = dict(self.publication(61, npm='failure', cloud='skipped'), attempt=2)
        self.publish_jobs(initial, 10, *reconcile.CHANNELS)
        self.publish_jobs(manual, 20, 'npm')
        self.publish_jobs(late, 30, 'npm')
        with self.assertRaises(ValueError):
            self.report([initial, late, manual])
        complete, text = self.report([initial, manual, late])
        self.assertFalse(complete)
        self.assertIn('npm: failed (inspect publisher) ' + reconcile.PUBLIC + '/actions/runs/61/attempts/2', text)

    def test_partial_publisher_rerun_does_not_recredit_inherited_jobs(self):
        for name in reconcile.RECEIVERS:
            self.receiver(name)
        initial = self.publication(61, homebrew='cancelled')
        retry = dict(self.publication(61), attempt=2)
        self.publish_jobs(initial, 10, *reconcile.CHANNELS)
        self.publish_jobs(retry, 20, 'homebrew')
        complete, text = self.report([initial, retry])
        self.assertTrue(complete, text)
        self.assertIn('github: verified (published or matched) ' + reconcile.PUBLIC + '/actions/runs/61/attempts/1', text)
        manual = self.publication(62, npm='failure',
                                  **{name: 'skipped' for name in reconcile.CHANNELS if name != 'npm'})
        self.publish_jobs(manual, 15, 'npm')
        complete, text = self.report([initial, manual, retry])
        self.assertFalse(complete)
        self.assertIn('npm: failed', text)
        self.assertIn('homebrew: verified', text)

    def test_rerun_requires_consistent_publisher_and_job_evidence(self):
        initial = self.publication(61, homebrew='cancelled')
        retry = dict(self.publication(61), attempt=2)
        self.publish_jobs(initial, 10, *reconcile.CHANNELS)
        with self.assertRaises(ValueError):
            self.report([initial, retry])
        self.publish_jobs(retry, 20, 'homebrew')
        for change in [dict(revision='9' * 40), dict(attempt=1),
                       dict(results=dict(retry['results'], github='failure'))]:
            with self.subTest(change=list(change)), self.assertRaises(ValueError):
                self.report([initial, dict(retry, **change)])
        with self.assertRaises(ValueError):
            self.report([retry])
        changed = copy.deepcopy(retry)
        changed['receivers']['cloud']['run_url'] += '7'
        with self.assertRaises(ValueError):
            self.report([initial, changed])
        self.publish_jobs(dict(retry, revision='9' * 40), 20, 'homebrew')
        with self.assertRaises(ValueError):
            self.report([initial, dict(retry, revision='9' * 40)])
        self.publish_jobs(retry, 20, 'homebrew')
        path = self.root / 'publisher-61-2/jobs.json'
        page = json.loads(path.read_text())
        for change in [dict(total_count=7), dict(jobs=page['jobs'][:-1], total_count=1)]:
            path.write_text(json.dumps(dict(page, **change)))
            with self.assertRaises(ValueError):
                self.report([initial, retry])
        for change in [dict(run_attempt=1), dict(run_id=60), dict(head_sha='8' * 40), dict(conclusion='failure')]:
            edited = copy.deepcopy(page)
            edited['jobs'][0].update(change)
            path.write_text(json.dumps(edited))
            with self.assertRaises(ValueError):
                self.report([initial, retry])

    def test_retry_stays_with_one_receiver_run_revision_and_attempt(self):
        receipt = self.publication(61)
        original = copy.deepcopy(receipt)
        self.receiver('docs')
        self.receiver('homebrew')
        initial = self.receiver('cloud', 'failure')
        self.assertIn('cloud: failed', self.report([receipt])[1])
        retry = self.root / 'cloud-42-2'
        retry.mkdir()
        run = dict(json.loads((initial / 'run.json').read_text()), run_attempt=2, conclusion='success')
        jobs = json.loads((initial / 'jobs.json').read_text())
        for job in jobs['jobs']:
            job['run_attempt'] = 2
        (retry / 'run.json').write_text(json.dumps(run))
        (retry / 'jobs.json').write_text(json.dumps(jobs))
        self.assertIn('cloud: pending', self.report([receipt])[1])
        summary = (initial / 'delivery.txt').read_text()
        (retry / 'delivery.txt').write_text(summary.splitlines()[0] + '\n')
        self.assertIn('cloud: pending', self.report([receipt])[1])
        (retry / 'delivery.txt').write_text(summary)
        complete, text = self.report([receipt])
        self.assertTrue(complete, text)
        self.assertIn('/actions/runs/42/attempts/2', text)
        self.assertEqual(receipt, original)
        (retry / 'run.json').write_text(json.dumps(dict(run, head_sha='a' * 40)))
        self.assertIn('cloud: failed', self.report([receipt])[1])
        (retry / 'run.json').write_text(json.dumps(run))
        jobs['jobs'][1]['run_attempt'] = 1
        (retry / 'jobs.json').write_text(json.dumps(jobs))
        self.assertIn('cloud: failed', self.report([receipt])[1])

    def test_docs_require_final_result_and_an_unambiguous_summary(self):
        receipt = self.publication(61)
        root = self.receiver('docs')
        jobs = json.loads((root / 'jobs.json').read_text())
        jobs['jobs'][-1]['conclusion'] = 'skipped'
        (root / 'jobs.json').write_text(json.dumps(jobs))
        self.assertIn('docs: failed', self.report([receipt])[1])
        self.receiver('docs')
        summary = root / 'delivery.txt'
        summary.write_text('Deployment: failure\n' + summary.read_text())
        self.assertIn('docs: failed', self.report([receipt])[1])

    def test_patch_notes_can_refer_to_the_original_upgrade_warning(self):
        post = 'hitkeep-2-10-0'
        warning = reconcile.PUBLIC + '/releases/tag/v2.10.0#user-content-breaking-change'
        article = f'<Aside type="danger">[Upgrade]({warning})</Aside>'
        body = ['> [!WARNING]', f'> [Original upgrade notice]({warning})']
        for locale in ('', 'de', 'es', 'fr', 'it', 'nl', 'pt'):
            source = self.root / 'src/content'
            prefix = locale + '/' if locale else ''
            body.append(f'[Read](https://hitkeep.com/{prefix}blog/{post}/)')
            page = (source / 'docs' / locale if locale else source) / 'blog' / (post + '.mdx')
            page.write_text(article)
        self.release['body'] = '\n'.join(body)
        def state():
            return reconcile.check_notes(self.release, self.manifest, self.sha, self.root)[0]
        self.assertEqual(state(), 'verified')
        self.release['body'] = self.release['body'].replace('> [Original', '\n> [!NOTE]\n> [Original')
        self.assertEqual(state(), 'failed')
        self.release['body'] = '\n'.join(body)
        for broken in ('danger', 'v2.10.0', '#user-content-breaking-change'):
            page.write_text(article.replace(broken, 'other'))
            self.assertEqual(state(), 'failed')

    def test_receiver_preflight_rejects_different_public_candidate_bytes(self):
        (self.root / 'release-candidate.json').write_bytes(self.raw + b'\n')
        args = ['candidate.py', 'public', '--tag', 'v2.10.1', '--source-sha', 'a' * 40,
                '--directory', str(self.root)]
        with patch('sys.argv', args), patch.object(candidate, 'public_candidate', return_value=self.manifest), \
                patch.dict(os.environ, EXPECTED_CANDIDATE_SHA256=self.sha), \
                self.assertRaisesRegex(ValueError, 'original release candidate'):
            candidate.main()

    def test_npm_only_retry_preserves_failed_docs_and_verified_tap(self):
        first = self.publication(61, npm='failure', cloud='skipped')
        retry = self.publication(62, **{name: 'skipped' for name in reconcile.CHANNELS if name != 'npm'})
        self.receiver('homebrew')
        self.assertIn('npm: failed', self.report([first])[1])
        self.assertIn('docs: pending', self.report([first])[1])
        self.receiver('docs', 'failure')
        complete, text = self.report([first, retry])
        self.assertFalse(complete)
        for expected in ('docs: failed', 'npm: verified', 'cloud: skipped', 'homebrew: verified',
                         'hitkeep-docs/actions/runs/42/attempts/1', 'hitkeep/actions/runs/62/attempts/1'):
            self.assertIn(expected, text)
        with self.assertRaises(ValueError):
            self.report([retry, first])
        for key, bad in [('producer_run_id', 11), ('producer_run_attempt', 1), ('candidate_sha256', '5' * 64),
                         ('source_commit', 'c' * 40), ('repository', 'wrong')]:
            with self.subTest(key=key), self.assertRaises(ValueError):
                self.report([first, dict(retry, **{key: bad})])

    def test_mismatched_or_unverified_readback_does_not_pass(self):
        receipt = self.publication(61)
        for change in [dict(id=2), dict(run_attempt=2), dict(head_sha='e' * 40), dict(head_branch='other'),
                       dict(repository=dict(full_name='wrong')), dict(path='wrong'), dict(event='push')]:
            self.receiver('docs', **change)
            self.assertIn('docs: failed', self.report([receipt])[1])
        for name in reconcile.RECEIVERS:
            self.receiver(name)
        complete, text = self.report([receipt])
        self.assertTrue(complete, text)
        self.assertIn('metadata unchanged, deployment verified', text)
        self.assertIn('public notes: skipped', text)
        for name, missing in [('docs', 'Publish verified site artifact'), ('cloud', 'prod-eu')]:
            path = self.receiver(name) / 'jobs.json'
            path.write_text(path.read_text().replace(missing, 'missing'))
            self.assertIn(name + ': failed', self.report([receipt])[1])
        self.receiver('docs')
        (self.root / 'revision.txt').write_text('2' * 40)
        self.tap.write_text(self.tap.read_text().replace('2.10.1', '2.10.0'))
        _, text = self.report([receipt])
        self.assertIn('docs: failed', text)
        self.assertIn('homebrew: failed', text)

    def test_cloud_requires_both_running_identities_even_when_all_jobs_succeeded(self):
        receipt = self.publication(61)
        self.receiver('docs')
        self.receiver('homebrew')
        summary = self.receiver('cloud') / 'delivery.txt'
        valid = summary.read_text()
        us, eu = valid.splitlines()
        self.assertTrue(self.report([receipt])[0])
        # Preview-only also succeeds but emits no deployment identities.
        summary.unlink()
        for missing in (None, '', us, eu):
            if missing is not None:
                summary.write_text(missing)
            complete, text = self.report([receipt])
            self.assertFalse(complete)
            self.assertIn('cloud: pending', text)
        sha = reconcile.digest(b'hitkeep-cloud-linux-arm64')
        for field, invalid in [('prod-us', 'prod-eu'), ('v2.10.1', 'v2.10.0'),
                               ('installed_sha256=' + sha, 'installed_sha256=' + '0' * 64),
                               ('running_sha256=' + sha, 'running_sha256=' + '1' * 64),
                               ('healthy', 'unhealthy'), ('unchanged', 'preview-only')]:
            with self.subTest(field=field):
                summary.write_text(valid.replace(field, invalid, 1))
                complete, text = self.report([receipt])
                self.assertFalse(complete)
                self.assertIn('cloud: failed', text)
                self.assertNotIn('HITKEEP_DEPLOYMENT', text)

    def test_notes_require_an_inventory_and_ignore_unrelated_featured_posts(self):
        receipt = self.publication(61)
        for name in reconcile.RECEIVERS:
            self.receiver(name)
        blog = self.root / 'src/content/blog'
        (blog / 'hitkeep-2-10-0.mdx').write_text('Earlier featured release')
        self.assertTrue(self.report([receipt])[0])
        (self.root / 'src/content/docs/de/blog').rmdir()
        complete, text = self.report([receipt])
        self.assertFalse(complete)
        self.assertIn('docs: verified', text)
        self.assertIn('public notes: pending', text)
        (blog / 'hitkeep-2-10-1.mdx').write_text('Current article missing from release links')
        self.assertIn('public notes: failed', self.report([receipt])[1])

    def test_public_notes_require_all_existing_locales_warnings_credit_and_assets(self):
        article = 'hitkeep-2-10-0'
        credit = '[@example](https://github.com/example) [notice](https://github.com/HitKeep/hitkeep/security/advisories/GHSA-demo)'
        urls = []
        for locale in ('', 'de', 'es', 'fr', 'it', 'nl', 'pt'):
            prefix = locale + '/' if locale else ''
            urls.append(f'[{locale}](https://hitkeep.com/{prefix}blog/{article}/)')
            path = self.root / 'src/content' / ('docs/' + locale if locale else '') / 'blog' / (article + '.mdx')
            post = f'<Aside type="danger">[Warning]({self.release["html_url"]}#user-content-breaking-change) {credit}</Aside>'
            path.write_text(post)
        self.release['body'] = '> [!WARNING]\n<a name="breaking-change"></a>\n' + credit + '\n' + ' '.join(urls)
        def result(release):
            return reconcile.check_notes(release, self.manifest, self.sha, self.root)[0]
        self.assertEqual(result(self.release), 'verified')
        self.assertEqual(result(dict(self.release, draft=True)), 'failed')
        self.assertEqual(result(dict(self.release, body=self.release['body'].replace(urls[0], ''))), 'failed')
        conflict = copy.deepcopy(self.release)
        conflict['assets'][0]['digest'] = 'sha256:' + '1' * 64
        self.assertEqual(result(conflict), 'failed')
        for missing in ['danger', 'user-content-breaking-change', 'github.com/example', 'GHSA-demo']:
            path.write_text(post.replace(missing, 'gone'))
            self.assertEqual(result(self.release), 'failed')
