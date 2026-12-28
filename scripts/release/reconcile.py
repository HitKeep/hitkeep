"""Read local release evidence without executing receiver or publisher actions."""
import argparse
from datetime import datetime
import hashlib
import json
from pathlib import Path
import re

import candidate

RECEIVERS = {
    'docs': ('HitKeep/hitkeep-docs', 'sync-public-hitkeep-release.yml'),
    'cloud': ('HitKeep/hitkeep-infra', 'release-deploy.yml'),
    'homebrew': ('HitKeep/homebrew-hitkeep', 'update-formula.yml'),
}
CHANNELS = (*candidate.CHANNELS, *RECEIVERS)
PUBLIC = 'https://github.com/' + candidate.REPO


def digest(data):
    return hashlib.sha256(data).hexdigest()


def positive(number):
    return type(number) is int and number > 0


def validate_receipt(receipt, manifest, sha256):
    if (receipt['repository'] != candidate.REPO or not candidate.SHA.fullmatch(receipt['revision'])
            or not all(positive(receipt[key]) for key in ('run_id', 'attempt', 'producer_run_id', 'producer_run_attempt'))
            or receipt['candidate_sha256'] != sha256
            or any(receipt[key] != manifest[key] for key in ('producer_run_id', 'producer_run_attempt', 'tag', 'source_commit'))):
        raise ValueError('publication does not match the frozen candidate')
    if (set(receipt['results']) != set(CHANNELS) or not receipt['receivers'].keys() <= RECEIVERS.keys()
            or any(result not in ('success', 'skipped', 'failure', 'cancelled') for result in receipt['results'].values())):
        raise ValueError('incomplete publication receipt')


def receiver_identity(name, dispatch):
    repo, workflow = RECEIVERS[name]
    base = f'https://github.com/{repo}/actions/runs/'
    url, attempt = dispatch['run_url'], dispatch['run_attempt']
    if (not re.fullmatch(re.escape(base) + r'[1-9][0-9]*', url)
            or not re.fullmatch(r'[1-9][0-9]*', attempt)
            or not re.fullmatch(r'[0-9a-f]{64}', dispatch['revision_digest'])):
        raise ValueError('invalid receiver reference')
    return repo, workflow, int(url[len(base):]), int(attempt)


def receiver_attempt(name, dispatch, folder):
    # A receiver rerun retains the original run and head. Never combine two
    # attempts or fall back to a prior success when newer evidence is incomplete.
    _, _, run_id, attempt = receiver_identity(name, dispatch)
    prefix = f'{name}-{run_id}-'
    for path in folder.glob(prefix + '*'):
        suffix = path.name.removeprefix(prefix)
        if re.fullmatch(r'[1-9][0-9]*', suffix) and path.is_dir():
            attempt = max(attempt, int(suffix))
    return dict(dispatch, run_attempt=str(attempt))


def attempt_jobs(root, run_id, attempt, revision):
    page = json.loads((root / 'jobs.json').read_text())
    jobs = {job['name']: job for job in page['jobs']}
    if (len(jobs) != len(page['jobs']) or len(jobs) != page['total_count']
            or any(job['run_id'] != run_id or job['run_attempt'] != attempt or job['head_sha'] != revision
                   for job in jobs.values())):
        raise ValueError('wrong or incomplete job inventory')
    return jobs


def publisher_jobs(folder, receipt, prior):
    # The summary's needs can include jobs retained from an earlier attempt.
    run_id, attempt = receipt['run_id'], receipt['attempt']
    if prior and (attempt <= prior['attempt'] or receipt['revision'] != prior['revision']):
        raise ValueError('inconsistent publisher rerun')
    try:
        jobs = attempt_jobs(folder / f'publisher-{run_id}-{attempt}', run_id, attempt, receipt['revision'])
        summary = jobs['summary']
    except (FileNotFoundError, KeyError) as exc:
        raise ValueError('need complete publisher job inventories for reruns') from exc
    if summary['conclusion'] != 'success':
        raise ValueError('incomplete publisher summary')
    stamp = datetime.strptime(summary['started_at'], '%Y-%m-%dT%H:%M:%SZ')
    for name in CHANNELS:
        result = receipt['results'][name]
        if name in jobs:
            if jobs[name]['conclusion'] != result:
                raise ValueError('publisher job result mismatch')
        elif result != 'skipped' and (not prior or prior['attempt'] != attempt - 1
                                      or prior['results'][name] != result
                                      or prior['receivers'].get(name) != receipt['receivers'].get(name)):
            raise ValueError('missing evidence for inherited publisher job')
    return stamp, jobs


def read_receiver(name, dispatch, folder, docs, tap, manifest):
    repo, workflow, run_id, attempt = receiver_identity(name, dispatch)
    root = folder / f'{name}-{run_id}-{attempt}'
    run = json.loads((root / 'run.json').read_text())
    if (run['repository']['full_name'] != repo or run['head_repository']['full_name'] != repo
            or run['id'] != run_id or run['run_attempt'] != attempt or run['head_branch'] != 'main'
            or run['event'] != 'workflow_dispatch' or run['path'] != '.github/workflows/' + workflow
            or not candidate.SHA.fullmatch(run['head_sha'])
            or digest(run['head_sha'].encode()) != dispatch['revision_digest']):
        raise ValueError('receiver identity mismatch')
    if run['status'] != 'completed':
        return 'pending', 'await completion'
    if run['conclusion'] != 'success':
        return 'failed', 'inspect receiver'
    jobs = attempt_jobs(root, run_id, attempt, run['head_sha'])

    def passed(job, allow_skip=False):
        status = jobs[job]['conclusion']
        return status == 'success' or (allow_skip and status == 'skipped')

    if name == 'docs':
        metadata = 'Commit verified public release metadata'
        deploy = 'Deploy exact public release documentation / Publish verified site artifact'
        if not (passed('Authenticate and validate public release') and passed(metadata, allow_skip=True)
                and passed('Build exact synchronized documentation') and passed(deploy)
                and passed('Record independent docs delivery result')):
            return 'failed', 'inspect docs validation, metadata, build and deployment'
        lines = (root / 'delivery.txt').read_text().splitlines()
        delivery = dict(line.split(': ', 1) for line in lines)
        if len(lines) != 4 or len(delivery) != 4:
            raise ValueError('ambiguous deployment summary')
        revision = delivery['Docs revision']
        if (not candidate.SHA.fullmatch(revision) or delivery['Release'] != manifest['tag']
                or delivery['Metadata'] != jobs[metadata]['conclusion'] or delivery['Deployment'] != 'success'):
            raise ValueError('invalid deployment result')
        if not docs:
            return 'pending', 'need deployed documentation snapshot'
        data = docs / 'src/data'
        if (docs / 'revision.txt').read_text().strip() != revision:
            return 'failed', 'documentation snapshot revision mismatch'
        latest = json.loads((data / 'product-release.json').read_text())['latest']
        config = json.loads((data / 'product-configuration.json').read_text())
        tag = manifest['tag']
        if (latest['tag'] != tag or latest['version'] != tag[1:] or latest['releaseUrl'] != PUBLIC + '/releases/tag/' + tag
                or config['release_tag'] != tag or config['release_version'] != tag[1:]):
            return 'failed', 'docs metadata mismatch'
        change = 'unchanged' if jobs[metadata]['conclusion'] == 'skipped' else 'updated'
        return 'verified', f'metadata {change}, deployment verified at {revision}'
    if name == 'cloud':
        missing = {'prod-eu', 'prod-us'}
        if not passed('validate') or not all(passed(job) for job in missing):
            return 'failed', 'check both regional results'
        # Preview-only uses the same jobs. Only an actual delivery checks the
        # installed and running bytes, including a healthy unchanged install.
        sha = next(item['sha256'] for item in manifest['artifacts'] if item['name'] == 'hitkeep-cloud-linux-arm64')
        identity = f"HITKEEP_DEPLOYMENT version={manifest['tag']} installed_sha256={sha} running_sha256={sha} health=healthy result="
        summary = root / 'delivery.txt'
        if summary.is_file():
            for line in summary.read_text().splitlines():
                region, _, result = line.partition(': ')
                if region not in missing or result not in (identity + 'deployed', identity + 'unchanged'):
                    return 'failed', 'check regional deployment identities and health'
                missing.remove(region)
        if missing:
            return 'pending', 'need both regional deployment summaries, preview alone is insufficient'
        return 'verified', 'both regions running the verified artifact'
    if not (passed('verify') and passed('publish', allow_skip=True)):
        return 'failed', 'inspect source validation and formula publication'
    if not tap:
        return 'pending', 'need current tap formula'
    version = manifest['tag'][1:]
    archive = f'hitkeep-source-{version}.tar.gz'
    expected = next(item['sha256'] for item in manifest['artifacts'] if item['name'] == archive)
    formula = tap.read_text()
    if (re.findall(r'^  url "([^"]+)"$', formula, re.M) != [f'{PUBLIC}/releases/download/v{version}/{archive}']
            or re.findall(r'^  sha256 "([^"]+)"$', formula, re.M) != [expected]):
        return 'failed', 'formula URL or source checksum mismatch'
    return 'verified', 'tap source and checksum match'


def check_notes(release, manifest, sha256, docs):
    tag = manifest['tag']
    if (release['draft'] is not False or release['prerelease'] is not False or release['tag_name'] != tag
            or release['html_url'] != PUBLIC + '/releases/tag/' + tag):
        return 'failed', 'expected a matching public stable release'
    expected = {item['name']: 'sha256:' + item['sha256'] for item in manifest['artifacts']}
    expected['release-candidate.json'] = 'sha256:' + sha256
    if (len(release['assets']) != len(expected)
            or {item['name']: item.get('digest') for item in release['assets']} != expected):
        return 'failed', 'read back complete public asset digests'
    if not docs:
        return 'pending', 'need documentation snapshot'
    body = release['body'] or ''
    # A patch may link to the previous minor's article. Never assume featured == latest.
    posts = set(re.findall(r'https://hitkeep\.com/(?:[a-z]{2}/)?blog/(hitkeep-\d+-\d+-\d+)/', body))
    content = docs / 'src/content'
    current = 'hitkeep-' + tag[1:].replace('.', '-')
    locales = ('', 'de', 'es', 'fr', 'it', 'nl', 'pt')
    roots = {locale: (content / 'docs' / locale if locale else content) / 'blog' for locale in locales}
    if any((root / (current + '.mdx')).is_file() for root in roots.values()):
        posts.add(current)
    if not posts:
        if not all(root.is_dir() for root in roots.values()):
            return 'pending', 'need the deployed article directories to confirm absence'
        return 'skipped', 'public assets verified, no release article'
    # Only match links already public in the release. Never echo the body or a draft.
    warnings = '[!WARNING]' in body or '[!CAUTION]' in body
    markers = re.findall(r'<a name="([^"]+)"></a>', body) if warnings else []
    # A patch can point back to the exact warning in an earlier release.
    # Keep local markers mandatory whenever this release publishes them.
    targets = {release['html_url'] + '#user-content-' + marker for marker in markers}
    if warnings:
        for quote in re.findall(r'^> \[!(?:WARNING|CAUTION)\].*(?:\n>.*)*', body, re.M):
            for version, anchor in re.findall(
                    r'\]\(' + re.escape(PUBLIC) + r'/releases/tag/v(\d+\.\d+\.\d+)#(user-content-[\w-]+)\)', quote):
                if tuple(map(int, version.split('.'))) < tuple(map(int, tag[1:].split('.'))):
                    targets.add(f'{PUBLIC}/releases/tag/v{version}#{anchor}')
    credits = {line for line in body.splitlines() if '/security/advisories/GHSA-' in line}
    links = {url for line in credits for url in re.findall(r'\]\((https://github\.com/[^)]+)\)', line)}
    for post in sorted(posts):
        for locale, root in roots.items():
            prefix = locale + '/' if locale else ''
            url = f'https://hitkeep.com/{prefix}blog/{post}/'
            path = root / (post + '.mdx')
            if f']({url})' not in body or not path.is_file():
                return 'failed', f'missing article or release link ({locale or "en"})'
            article = path.read_text()
            if warnings and (not re.search(r'<Aside type="(?:danger|caution)"', article)
                             or (not targets and release['html_url'] not in article)
                             or any(f']({target})' not in article for target in targets)):
                return 'failed', f'check public warning ({locale or "en"})'
            if any(f']({link})' not in article for link in links):
                return 'failed', f'check public advisory and credit ({locale or "en"})'
    return 'verified', 'public assets, article links, warnings and credit checked'


def check(func, *args):
    try:
        return func(*args)
    except FileNotFoundError:
        return 'pending', 'collect the missing evidence'
    except (ValueError, TypeError, KeyError, AttributeError):
        return 'failed', 'check evidence identity and required fields'


def reconcile(raw, receipts, evidence, docs=None, tap=None):
    manifest = json.loads(raw)
    candidate.validate_manifest(manifest)
    sha256 = digest(raw)
    print(f"{manifest['tag']} source {manifest['source_commit']} candidate {sha256}")
    print(f"Producer {PUBLIC}/actions/runs/{manifest['producer_run_id']}/attempts/{manifest['producer_run_attempt']} "
          f"revision {manifest['producer_workflow_sha']}")
    effective = {}
    receipts = list(receipts)
    if not receipts:
        raise ValueError('missing publication receipts')
    rerun = any(receipt['attempt'] > 1 for receipt in receipts)
    publishers = {}
    previous = None
    for receipt in receipts:
        validate_receipt(receipt, manifest, sha256)
        key = receipt['run_id'], receipt['attempt']
        # A rerun of an older run can follow a newer manual publication.
        if rerun:
            stamp, jobs = publisher_jobs(evidence, receipt, publishers.get(key[0]))
            publishers[key[0]] = receipt
        else:
            stamp, jobs = key, CHANNELS
        if previous is not None and stamp <= previous:
            raise ValueError('supply distinct publication attempts oldest first')
        previous = stamp
        url = f'{PUBLIC}/actions/runs/{key[0]}/attempts/{key[1]}'
        print(f"Publisher {url} revision {receipt['revision']}")
        for name in CHANNELS:
            result = receipt['results'][name]
            dispatch = receipt['receivers'].get(name)
            if result == 'skipped':
                print(f'  {name}: skipped')
                effective.setdefault(name, ('skipped', 'review prerequisites', url))
                continue
            if name not in jobs:
                print(f'  {name}: inherited')
                continue
            if result != 'success':
                state, detail = 'failed', 'inspect publisher'
            elif name not in RECEIVERS:
                state, detail = 'verified', 'published or matched'
            elif not dispatch:
                state, detail = 'pending', 'inspect unknown dispatch before retrying'
            else:
                selected = receiver_attempt(name, dispatch, evidence)
                link = f"{dispatch['run_url']}/attempts/{dispatch['run_attempt']}"
                print(f"  {name}: dispatched {link} revision SHA-256 {dispatch['revision_digest']}")
                link = f"{selected['run_url']}/attempts/{selected['run_attempt']}"
                state, detail = check(read_receiver, name, selected, evidence, docs, tap, manifest)
                effective[name] = (state, detail, link)
                continue
            print(f'  {name}: {state}')
            effective[name] = (state, detail, url)

    def notes():
        return check_notes(json.loads((evidence / 'release.json').read_text()), manifest, sha256, docs)

    effective['public notes'] = (*check(notes), PUBLIC + '/releases/tag/' + manifest['tag'])
    print('Effective results and recovery links')
    for name, (state, detail, link) in effective.items():
        print(f'  {name}: {state} ({detail}) {link}')
    return all(state == 'verified' or (name == 'public notes' and state == 'skipped')
               for name, (state, _, _) in effective.items())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--candidate', required=True, type=Path)
    parser.add_argument('--evidence', required=True, type=Path)
    parser.add_argument('--docs', type=Path)
    parser.add_argument('--tap', type=Path)
    parser.add_argument('receipts', type=Path, nargs='+')
    args = parser.parse_args()
    try:
        complete = reconcile(args.candidate.read_bytes(), [json.loads(p.read_text()) for p in args.receipts],
                             args.evidence, args.docs, args.tap)
    except (OSError, KeyError, ValueError, TypeError, AttributeError):
        parser.error('check candidate identity, required fields, publication order and rerun job inventories')
    return 0 if complete else 1


if __name__ == '__main__':
    raise SystemExit(main())
