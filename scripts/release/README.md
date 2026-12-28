# MCP registry publication

`server.json` identifies the organization registry entry as
`io.github.HitKeep/hitkeep`. GitHub Actions OIDC grants the running repository
owner's namespace, so publication from `HitKeep/hitkeep` can use that identity
without a personal token or additional secret. The workflow checks the selected
release tag's namespace before schema validation and authenticates only in the
publication job. Passing either source check does not prove publication succeeded.

This is a new registry entry, not a transfer or redirect of
`io.github.PascaleBeier/hitkeep`. The legacy entry remains available; this workflow
does not update, deprecate, or delete it. The runtime MCP implementation also
reports `io.github.HitKeep/hitkeep` to match `server.json`. Existing `/mcp`
connection URLs, host substitution, and authorization requirements are unchanged.
Clients connecting directly need no configuration change. Registry-based discovery
and saved registry references can use the organization entry after its first
successful publication.

Maintainers must review the public identity change before merging and publishing.
Publish a new stable release containing this metadata through the existing
workflow, then read back the exact version under the organization name in the
official registry. Do not move existing tags or retry old tags expecting their
metadata to change: validation and publication both read the selected tag's source.
Update public registry/discovery documentation after verifying the new entry;
do not describe the legacy entry as redirected or migrated automatically.

The [official authentication rules](https://modelcontextprotocol.io/registry/authentication)
and [GitHub Actions publishing guide](https://modelcontextprotocol.io/registry/github-actions)
define namespace ownership. Registry metadata and protocol implementation names
serve separate purposes; this delivery change does not rename the runtime server.

## Release reconciliation

Use `reconcile.py` after publication or a partial retry to see what still needs
attention. It reads local evidence without contacting services, publishing,
dispatching, or editing notes. Keep the evidence directory and report private.

Start with the exact `release-candidate.json` authenticated by the producer
verification step. Preserve those bytes. For each publication attempt, save its
`release-publication-<run>-<attempt>` artifact's `publication.json` in a separate
directory. Use artifacts from the reviewed main workflow. Match the repository,
run ID, attempt and revision to the native run before trusting an export. The
report checks consistency of supplied files. It cannot authenticate a local copy.

1. Save the public stable GitHub Release response, including all asset digests,
   as `evidence/release.json`. Use only published notes and advisory links.
2. For each accepted dispatch, use its recorded receiver URL and attempt. Save
   the GitHub API response for `actions/runs/<run>/attempts/<attempt>` as
   `evidence/<destination>-<run>-<attempt>/run.json` and the matching
   `actions/runs/<run>/attempts/<attempt>/jobs` response as `jobs.json`. Include
   the full job list for that attempt. Use `docs`, `cloud` or `homebrew` as the
   destination. No job logs are needed. The digest in the receipt binds the
   receiver's main revision without publishing a private commit in the artifact.
3. For Cloud, copy the single `HITKEEP_DEPLOYMENT` line from each regional job
   summary, including its region prefix, into `delivery.txt` beside the Cloud
   `run.json`. Use exactly one line per region from that attempt in either order.
   Keep the file private. Omit job logs. A preview can pass both jobs without
   installing anything. Missing summaries leave delivery pending. A duplicate,
   conflicting digest, wrong version or unhealthy result fails verification.
4. For docs, copy the four lines of the receiver's delivery summary into
   `delivery.txt` beside its `run.json`. In an isolated export of the deployed
   docs revision, put the full export commit in `revision.txt` alongside `src/`.
   Include the release and configuration metadata, English article directory and
   localized article directories. Supply the current tap formula separately.
5. Pass all publication receipts for that candidate, oldest first. For example,
   after an npm-only retry, run the following from the application checkout.

```sh
python3 scripts/release/reconcile.py \
  --candidate evidence/release-candidate.json --evidence evidence \
  --docs evidence/deployed-docs --tap evidence/hitkeep.rb \
  evidence/original/publication.json evidence/npm-retry/publication.json
```

If any **publisher** attempt is a rerun, export the complete
`actions/runs/<run>/attempts/<attempt>/jobs` response for every supplied
publication receipt to `evidence/publisher-<run>-<attempt>/jobs.json`.
Include prior attempts when a retry reused their results. Order the receipts by
the start of each summary job. An older run can be retried after a newer manual
publication. Sorting by run ID can hide that retry. A job carried over from a
previous attempt leaves the last actual result for that destination in place.

For a receiver rerun, keep its original dispatch receipt intact. Save a complete
sibling directory with the same destination and run ID and the new attempt
number. The highest supplied attempt for that run must pass on its own, with
the same workflow, branch and revision. A partial retry missing a job or region
cannot establish full delivery. A separate run is a new dispatch. Do not rename
it or mix its evidence with the original run. Confirm the current attempt and
rerun authorization at the receiver before relying on a local export.

The report preserves prior results for skipped jobs. Receiver dispatch is
pending until the exact run completes. A metadata no-op still needs a successful
documentation deployment. Both Cloud regions must report healthy installed and
running bytes matching the candidate, whether deployed or unchanged. Homebrew
must match the source archive URL and digest even when the tap already had that version.
Follow the reported run links to inspect failures and ambiguous dispatches
before considering an authorized destination-specific recovery. A successful
npm-only retry leaves a blocked Cloud rollout skipped.

The public notes check compares published asset digests and the links for all
seven editions of a release article, including an earlier article linked by a
patch. It checks warning callouts, public advisory links and reporter links.
Review the translated wording and attribution with an editor. An article is
optional and the script leaves the featured release alone. A metadata-only
export can verify docs delivery. The notes check stays pending until the
article directories establish whether a post exists. Exit status 0
means all required evidence agreed, 1 means pending, skipped or failed delivery,
and 2 indicates invalid input or conflicting publication identities.
