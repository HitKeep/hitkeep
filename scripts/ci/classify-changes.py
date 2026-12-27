#!/usr/bin/env python3
"""Classify changed repository paths into exact CI job selections.

Fail-closed: any unknown path enables all CI areas so changes can never
silently bypass a required gate.
"""

from __future__ import annotations

import datetime as dt
import json
import os
import sys
import urllib.request

# Release-please PRs that only bump version metadata do not need Go tests,
# Go linters, Angular unit tests, or Playwright E2E.
RELEASE_PLEASE_ONLY_PATHS = frozenset({
    '.release-please-manifest.json',
    'CHANGELOG.md',
    'server.json',
    'frontend/dashboard/package.json',
    'frontend/dashboard/package-lock.json',
    'frontend/tracker/package.json',
    'frontend/dashboard/src/tracker/version.ts',
    'charts/hitkeep/Chart.yaml',
    'charts/hitkeep/README.md',
})

# Complete transitive Go dependency closure of ./database/... (verified via go list -deps).
DATABASE_DEP_PREFIXES = (
    'database/',
    'aianalytics/',
    'analytics/',
    'api/',
    'auth/',
    'config/',
    'duckdbextensions/',
    'exportfmt/',
    'hklog/',
    'importables/',
    'jsonapi/',
    'reporting/',
    'security/',
    'webhooks/',
    'testutil/testdb/',
)

# Go packages outside the production runtime that do not affect server/ or E2E.
NON_SERVER_GO_PREFIXES = (
    'devtool/',
    'cmd/hk/',
    'cmd/config-export/',
    'cmd/email-preview/',
    'mailpreview/',
    'skills/',
)

EMAIL_PREFIXES = (
    'mailer/',
    'mailables/',
    'mailpreview/',
    'cmd/email-preview/',
)

MCP_PREFIXES = (
    'mcpserver/',
    'analyticstools/',
    'skills/',
)

DEVELOPER_DOCS_EXACT = frozenset({
    'AGENTS.md',
    'CLAUDE.md',
    'CONTRIBUTING.md',
    'README.md',
    'Dockerfile',
    'compose.yaml',
    'compose.cluster.yaml',
    'compose.dev.yaml',
    '.release-please-manifest.json',
    'release-please-config.json',
    'server.json',
    'hitkeep.example.yaml',
    'frontend/dashboard/.npmrc',
    'frontend/dashboard/.node-version',
    'frontend/dashboard/package.json',
    'frontend/dashboard/package-lock.json',
    'frontend/dashboard/src/tracker/version.ts',
    'frontend/tracker/package.json',
})

DEVELOPER_DOCS_PREFIXES = (
    'examples/',
    '.agents/',
    '.codex/',
    '.github/actions/',
    '.github/workflows/',
    'skills/',
    'config/',
    'devtool/',
    'charts/hitkeep/',
)

TRACKER_PREFIXES = (
    'frontend/tracker/',
    'frontend/dashboard/src/tracker/',
    'frontend/dashboard/scripts/',
)

TRACKER_EXACT = frozenset({
    'frontend/dashboard/tsconfig.tracker-package.json',
    'frontend/dashboard/package.json',
    'frontend/dashboard/package-lock.json',
})

KNOWN_NOOP_EXACT = frozenset({
    '.gitignore',
    '.dockerignore',
    '.editorconfig',
    'LICENSE',
    'SECURITY.md',
    'CODE_OF_CONDUCT.md',
    'CHANGELOG.md',
})

KNOWN_NOOP_PREFIXES = (
    '.github/assets/',
    '.github/ISSUE_TEMPLATE/',
    'docs/',
)


def all_selected() -> dict[str, object]:
    return {
        'go_lint': True,
        'go_race_shards': ['database', 'server', 'rest'],
        'delivery_actionlint': True,
        'delivery_helm': True,
        'delivery_goreleaser': True,
        'developer_docs': True,
        'email': True,
        'email_review': False,
        'mcp_schema': True,
        'mcp_audit': True,
        'dashboard': True,
        'tracker_only': False,
        'e2e': True,
    }


def is_go_source(path: str) -> bool:
    return path.endswith('.go') or path.endswith('.sql') or path in ('go.mod', 'go.sum')


def is_known_path(path: str) -> bool:
    if is_go_source(path):
        return True
    if path in (
        '.golangci.yml',
        '.goreleaser.yaml',
        'hk',
        'Dockerfile',
        'hitkeep.example.yaml',
        'server.json',
        'release-please-config.json',
        '.release-please-manifest.json',
    ):
        return True
    if path in DEVELOPER_DOCS_EXACT or path in KNOWN_NOOP_EXACT:
        return True
    known_prefixes = (
        '.github/',
        '.agents/',
        '.codex/',
        'charts/',
        'frontend/',
        'scripts/',
        'tests/',
        'skills/',
        'examples/',
        'docs/',
        'devtool/',
        'cmd/',
        'config/',
        'database/',
        'server/',
        'mailer/',
        'mailables/',
        'mailpreview/',
        'mcpserver/',
        'analyticstools/',
        'public/',
        'duckdbextensions/',
        'ipmeta/',
        'blocking/',
        'aianalytics/',
    )
    return path.startswith(known_prefixes) or path.startswith('compose')


def classify(paths: list[str], event_name: str, head_ref: str = '') -> dict[str, object]:
    if event_name != 'pull_request':
        return all_selected()

    if not paths:
        return all_selected()

    if head_ref.startswith('release-please--branches--main') and all(p in RELEASE_PLEASE_ONLY_PATHS for p in paths):
        return {
            'go_lint': False,
            'go_race_shards': [],
            'delivery_actionlint': False,
            'delivery_helm': True,
            'delivery_goreleaser': False,
            'developer_docs': True,
            'email': False,
            'email_review': False,
            'mcp_schema': True,
            'mcp_audit': False,
            'dashboard': False,
            'tracker_only': True,
            'e2e': False,
        }

    result: dict[str, object] = {
        'go_lint': False,
        'delivery_actionlint': False,
        'delivery_helm': False,
        'delivery_goreleaser': False,
        'developer_docs': False,
        'email': False,
        'email_review': False,
        'mcp_schema': False,
        'mcp_audit': False,
        'dashboard': False,
        'tracker_only': False,
        'e2e': False,
    }
    shards: set[str] = set()

    for path in paths:
        if not is_known_path(path):
            selected = all_selected()
            selected['email_review'] = True
            return selected

        if path in ('go.mod', 'go.sum'):
            result['go_lint'] = True
            shards.update(('database', 'server', 'rest'))
            result['delivery_goreleaser'] = True
            result['developer_docs'] = True
            result['email'] = True
            result['mcp_audit'] = True
            result['e2e'] = True
            continue

        if path.startswith('.github/workflows/') or path.startswith('.github/actions/'):
            result['delivery_actionlint'] = True
            result['developer_docs'] = True
            if path == '.github/workflows/pipeline.yml':
                result['delivery_goreleaser'] = True
            continue

        if path == '.goreleaser.yaml':
            result['delivery_goreleaser'] = True
            result['developer_docs'] = True
            continue

        if path.startswith('charts/'):
            result['delivery_helm'] = True
            result['developer_docs'] = True
            continue

        if path == '.golangci.yml':
            result['go_lint'] = True
            continue

        if path == 'hitkeep.example.yaml':
            result['developer_docs'] = True
            shards.add('rest')
            continue

        if path == 'hk' or path == 'devtool/catalog.json':
            result['go_lint'] = True
            result['developer_docs'] = True
            shards.add('rest')
            continue

        if path in DEVELOPER_DOCS_EXACT or path.startswith(DEVELOPER_DOCS_PREFIXES):
            result['developer_docs'] = True

        if path == 'tests/scripts/mcp-audit.sh' or path == 'server.json':
            result['mcp_schema'] = True
        if path == 'server.json' or path.startswith(MCP_PREFIXES):
            result['mcp_schema'] = True
            result['mcp_audit'] = True

        if path.startswith(EMAIL_PREFIXES) or path == 'compose.dev.yaml':
            result['email'] = True
        if path.startswith(EMAIL_PREFIXES) or path == 'frontend/dashboard/scripts/email-screenshots.mjs':
            result['email_review'] = True

        if path.startswith('frontend/dashboard/') or path.startswith('frontend/tracker/'):
            if path.startswith('frontend/tracker/'):
                result['tracker_only'] = True
            else:
                result['dashboard'] = True
                result['e2e'] = True
            if path in TRACKER_EXACT or path.startswith(TRACKER_PREFIXES):
                result['tracker_only'] = True
            continue

        if path.startswith('tests/e2e/'):
            result['e2e'] = True
            continue

        # The delivery job exercises the release scripts and their Go contracts.
        if path.startswith('scripts/release/') and path.count('/') == 2 and path.endswith('.py'):
            result['developer_docs'] = True
            continue

        if path.startswith('scripts/'):
            result['developer_docs'] = True
            shards.add('rest')
            continue

        if path.startswith('tests/'):
            shards.add('rest')
            continue

        if is_go_source(path) or path.startswith(('duckdbextensions/', 'ipmeta/', 'blocking/', 'aianalytics/', 'public/')):
            result['go_lint'] = True
            if path.startswith('devtool/ci.go'):
                result['delivery_goreleaser'] = True
            if path.startswith(DATABASE_DEP_PREFIXES) or path.endswith('.sql'):
                shards.update(('database', 'server', 'rest'))
                result['e2e'] = True
            elif path.startswith('server/'):
                shards.update(('server', 'rest'))
                result['e2e'] = True
            elif path.startswith(NON_SERVER_GO_PREFIXES):
                shards.add('rest')
            else:
                # Any other Go package (ingest, worker, oauth, cmd/hitkeep, mailer, etc.)
                shards.update(('server', 'rest'))
                result['e2e'] = True
            continue

    ordered_shards = [s for s in ('database', 'server', 'rest') if s in shards]
    result['go_race_shards'] = ordered_shards
    # If the rest shard already runs ./mcpserver with -race, no separate Go mcp-audit run is needed.
    if 'rest' in ordered_shards:
        result['mcp_audit'] = False
    return result


def fetch_pr_files(api_url: str, repo: str, pr_number: str, expected_count: int, token: str) -> list[str]:
    if expected_count > 3000:
        raise RuntimeError(f'PR has {expected_count} changed files, exceeding API limit')
    paths: list[str] = []
    observed = 0
    page = 1
    while True:
        if page > 100:
            raise RuntimeError('PR file pagination exceeded 100 pages')
        url = f'{api_url}/repos/{repo}/pulls/{pr_number}/files?per_page=100&page={page}'
        req = urllib.request.Request(
            url,
            headers={
                'Accept': 'application/vnd.github+json',
                'Authorization': f'Bearer {token}',
                'X-GitHub-Api-Version': '2022-11-28',
            },
        )
        with urllib.request.urlopen(req, timeout=30) as resp:
            items = json.loads(resp.read().decode('utf-8'))
        if not isinstance(items, list):
            raise RuntimeError('PR files response was not a JSON array')
        for item in items:
            paths.append(item['filename'])
            if item.get('status') == 'renamed':
                paths.append(item['previous_filename'])
        # Each rename counts as one API record but both paths need checks.
        observed += len(items)
        if observed > expected_count:
            raise RuntimeError('PR file list exceeds event count')
        if observed == expected_count:
            break
        if len(items) < 100:
            raise RuntimeError(f'PR file list ended early ({observed} < {expected_count})')
        page += 1
    return paths


def main() -> int:
    event_name = os.environ.get('EVENT_NAME', '')
    head_ref = os.environ.get('HEAD_REF', '')
    paths: list[str] = []
    if event_name == 'pull_request':
        paths = fetch_pr_files(
            api_url=os.environ['GITHUB_API_URL'],
            repo=os.environ['GITHUB_REPOSITORY'],
            pr_number=os.environ['PR_NUMBER'],
            expected_count=int(os.environ['CHANGED_FILES']),
            token=os.environ['GITHUB_TOKEN'],
        )

    decision = classify(paths, event_name, head_ref)
    iso_year, iso_week, _ = dt.datetime.now(dt.UTC).isocalendar()
    decision['cache_week'] = f'{iso_year}-W{iso_week:02d}'

    output_path = os.environ.get('GITHUB_OUTPUT')
    lines = []
    for key, value in decision.items():
        if isinstance(value, bool):
            encoded = 'true' if value else 'false'
        elif isinstance(value, list):
            encoded = json.dumps(value, separators=(',', ':'))
        else:
            encoded = str(value)
        lines.append(f'{key}={encoded}')

    if output_path:
        with open(output_path, 'a', encoding='utf-8') as handle:
            handle.write('\n'.join(lines) + '\n')
    else:
        print('\n'.join(lines))
    return 0


if __name__ == '__main__':
    sys.exit(main())
