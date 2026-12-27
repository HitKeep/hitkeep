import importlib.util
import io
import json
from pathlib import Path
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('classify_changes', Path(__file__).with_name('classify-changes.py'))
classifier = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(classifier)


class ClassifyChangesTests(unittest.TestCase):
    def test_non_pr_runs_full_suite(self):
        got = classifier.classify([], 'schedule')
        self.assertTrue(got['go_lint'])
        self.assertEqual(got['go_race_shards'], ['database', 'server', 'rest'])
        self.assertTrue(got['dashboard'])
        self.assertTrue(got['e2e'])

    def test_release_please_pr_runs_minimal_gates(self):
        paths = [
            '.release-please-manifest.json',
            'CHANGELOG.md',
            'server.json',
            'frontend/dashboard/package.json',
            'frontend/dashboard/package-lock.json',
            'frontend/tracker/package.json',
            'frontend/dashboard/src/tracker/version.ts',
            'charts/hitkeep/Chart.yaml',
            'charts/hitkeep/README.md',
        ]
        got = classifier.classify(paths, 'pull_request', 'release-please--branches--main')
        self.assertFalse(got['go_lint'])
        self.assertEqual(got['go_race_shards'], [])
        self.assertTrue(got['delivery_helm'])
        self.assertTrue(got['developer_docs'])
        self.assertTrue(got['mcp_schema'])
        self.assertTrue(got['tracker_only'])
        self.assertFalse(got['dashboard'])
        self.assertFalse(got['e2e'])

    def test_frontend_only_skips_go_and_delivery(self):
        got = classifier.classify(['frontend/dashboard/src/app/app.ts'], 'pull_request')
        self.assertFalse(got['go_lint'])
        self.assertEqual(got['go_race_shards'], [])
        self.assertTrue(got['dashboard'])
        self.assertTrue(got['e2e'])
        self.assertFalse(got['email'])
        self.assertFalse(got['delivery_helm'])

    def test_server_only_skips_database_shard(self):
        got = classifier.classify(['server/handlers.go'], 'pull_request')
        self.assertTrue(got['go_lint'])
        self.assertEqual(got['go_race_shards'], ['server', 'rest'])
        self.assertTrue(got['e2e'])
        self.assertFalse(got['dashboard'])

    def test_database_dependency_triggers_database_shard(self):
        for path in ('database/store.go', 'api/types.go', 'auth/auth.go', 'config/config.go'):
            with self.subTest(path=path):
                got = classifier.classify([path], 'pull_request')
                self.assertEqual(got['go_race_shards'], ['database', 'server', 'rest'])

    def test_devtool_only_skips_database_server_frontend_e2e(self):
        got = classifier.classify(['devtool/runs.go'], 'pull_request')
        self.assertTrue(got['go_lint'])
        self.assertEqual(got['go_race_shards'], ['rest'])
        self.assertTrue(got['developer_docs'])
        self.assertFalse(got['dashboard'])
        self.assertFalse(got['e2e'])

    def test_email_only_triggers_email_jobs(self):
        got = classifier.classify(['mailer/templates/welcome.mjml'], 'pull_request')
        self.assertTrue(got['email'])
        self.assertTrue(got['email_review'])
        self.assertFalse(got['dashboard'])

    def test_docs_only_runs_developer_docs_only(self):
        got = classifier.classify(['README.md', 'AGENTS.md'], 'pull_request')
        self.assertTrue(got['developer_docs'])
        self.assertFalse(got['go_lint'])
        self.assertEqual(got['go_race_shards'], [])
        self.assertFalse(got['dashboard'])
        self.assertFalse(got['e2e'])

    def test_release_python_runs_delivery_contracts(self):
        paths = ['scripts/release/candidate.py', 'scripts/release/test_delivery.py']
        got = classifier.classify(paths + ['.github/workflows/release-publish.yml'], 'pull_request')
        self.assertTrue(got['delivery_actionlint'])
        self.assertTrue(got['developer_docs'])
        self.assertEqual(got['go_race_shards'], [])
        for other in ('scripts/release/package-source.sh', 'scripts/release/tools/generate.py',
                      'scripts/go-build-tags.sh', 'devtool/release_handoff_test.go', 'server/main.go'):
            with self.subTest(path=other):
                self.assertEqual(classifier.classify(paths + [other], 'pull_request'),
                                 classifier.classify([other, 'README.md'], 'pull_request'))

    def test_rename_preserves_original_checks_and_pagination(self):
        renamed = {'status': 'renamed', 'filename': 'scripts/release/helper.py',
                   'previous_filename': 'scripts/go-build-tags.sh'}
        first = [renamed] + [{'filename': 'README.md'}] * 99
        pages = [io.BytesIO(json.dumps(page).encode()) for page in (first, [{'filename': 'server/main.go'}])]
        with patch.object(classifier.urllib.request, 'urlopen', side_effect=pages):
            paths = classifier.fetch_pr_files('https://example.invalid', 'test/repo', '1', 101, '')
        self.assertIn(renamed['previous_filename'], paths)
        self.assertIn('server/main.go', paths)
        self.assertEqual(classifier.classify(paths, 'pull_request')['go_race_shards'], ['server', 'rest'])

    def test_pr_file_count_must_match(self):
        for count in (0, 2):
            with self.subTest(expected=count), patch.object(classifier.urllib.request, 'urlopen',
                    return_value=io.BytesIO(b'[{"filename":"scripts/release/helper.py"}]')):
                with self.assertRaises(RuntimeError):
                    classifier.fetch_pr_files('https://example.invalid', 'test/repo', '1', count, '')

    def test_unknown_path_fails_closed(self):
        got = classifier.classify(['mystery/new-file.bin'], 'pull_request')
        self.assertTrue(got['go_lint'])
        self.assertEqual(got['go_race_shards'], ['database', 'server', 'rest'])
        self.assertTrue(got['dashboard'])
        self.assertTrue(got['e2e'])
        self.assertTrue(got['email'])
        self.assertTrue(got['delivery_helm'])


if __name__ == '__main__':
    unittest.main()
