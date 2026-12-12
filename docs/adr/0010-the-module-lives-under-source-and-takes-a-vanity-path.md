# The module lives under source/ and takes a vanity path

The repository root holds no Go code. The module is in `source/agentic-driver` and its path is
`go.pedromvgomes.dev/agentic-driver`, which the vanity host resolves to that directory with the
four-field `go-import` tag (`<path> git <repo> source/agentic-driver`, Go 1.25 and later).

A tag for a module in a subdirectory is `<directory>/vX.Y.Z`, so releases are tagged
`source/agentic-driver/vX.Y.Z` and the Go command reads versions from that series. toleo creates the
tag from a merged release pull request.

## Considered options

- **`github.com/pedromvgomes/agentic-driver/source/agentic-driver` as the module path.** Needs no
  host, but puts a repository-layout word into every import.
- **A mirror repository holding the module at its root.** Gives a clean path with no host, but
  needs one extra repository per library and a sync step in every release.
- **Keeping the module at the repository root.** Keeps the old path, but leaves source at the root,
  which the repository layout rejects.

## A release is gated on the attestation of its own commit

`toleo-build.yml` checks, before any tag exists, that the tree of every release commit in
`pending` and `unfinished` carries a passing `gt/validated-tree` status, on the commit or on the head
of the merged pull request that produced it. A tag is an immutable Go module version, so a tree that
never passed `ci-gate` is refused when it reaches `main` by a push that skipped CI.

The commits checked are the commits tagged: toleo documents that `toleo publish` tags the plan at
the checked-out commit and refuses a tag whose commit is not HEAD, and the tag job checks out the
commit the run was started for.

The check trusts a status written by a `GITHUB_TOKEN` of this repository, whose creator is
`github-actions[bot]`. That includes any workflow holding `statuses: write`, among them the
comment-triggered lydite clearance, and it does not tie the status to the run that wrote it. It does
not defend against a principal who can write a status, run such a workflow or administer the
repository: those principals can release by other means, and the gate is there to stop a release of
code nobody ran, not a deliberate one. Reading the run behind a status is tracked in issue 49.

Options considered for the gate:

- **gt's `reusable-attest` called from the build stage.** It checks the tree of the commit that
  triggered the run and takes no other commit, so on a `workflow_dispatch` that finishes an earlier
  release it attests the head of `main` while the tag stage tags the release commit. On a push to
  `main` it also races the CI run that writes the attestation and fails before it lands.
- **Branch protection alone.** It lives outside the repository, which cannot show that it covers
  administrators or has no bypass actors, and `toleo.yml` starts a release on any push to `main` that
  changes `.toleo/release.yaml`, not only on toleo's release pull request.

## Consequences

- A consumer needs Go 1.25 or later to resolve the path; earlier releases ignore the fourth
  `go-import` field.
- A release resolves only while the vanity host answers for the path. While it does not, a version
  that is not already in a consumer's module cache or the public proxy cannot be fetched.
- Versions up to v0.10.1 belong to the old `github.com/pedromvgomes/agentic-driver` path and are
  not served under the new one.
- Whoever controls `go.pedromvgomes.dev`, its DNS and the host that serves the `go-import` tag
  decides which repository the go command fetches for a version the module proxy and checksum
  database have not recorded yet. The checksum database protects versions it already holds, not a
  first fetch from a hijacked host. The domain is kept on auto-renew with a registrar lock, and the
  host's account is the release path's trust boundary.
