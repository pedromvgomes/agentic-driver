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

## The release gate is branch protection

A release is made by merging toleo's release pull request into `main`, where `ci-gate` is a
required check. The release pipeline adds no check of its own on the tree it tags.

- **A per-run attestation of the release tree.** gt's `reusable-attest` checks the tree of the
  commit that triggered the run and takes no other commit, so on a `workflow_dispatch` that finishes
  an earlier release it attests the head of `main` while the tag stage tags the release commit. On
  a push to `main` it also races the CI run that writes the attestation and fails before it lands.
  A gate that checks each release entry's own commit would be code in this repository.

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
