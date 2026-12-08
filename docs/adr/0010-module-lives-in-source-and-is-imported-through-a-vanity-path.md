# 0010. The module lives in `source/` and is imported through a vanity path

## Context

All source sits in a `source/` folder at the repository root, as in the owner's other
repositories; the root holds documentation, CI and agent configuration. For a library that
consumers `go get`, that placement fixes three things at once: the module path, the shape of
the release tags, and the host that resolves the path.

The Go command reads a module's versions from the repository's tags. A module whose
`go.mod` is in a subdirectory is read from tags prefixed with that subdirectory
(`source/vX.Y.Z`), and the subdirectory is taken from the fourth field of the `go-import`
tag that the module's host serves. A module path is the single name in `go.mod`'s `module`
line, and the command refuses a fetch whose path does not match it.

## Decision

- `go.mod` sits in `source/` and declares `go.pedromvgomes.dev/agentic-driver`. Subpackages
  are `go.pedromvgomes.dev/agentic-driver/claudecode`, `/codex` and `/agentictest`.
- A vanity import service (the `vipengele/go-vanity` project: a manifest of module paths
  mapped to a repository and subdirectory, published to a Cloudflare Worker that serves
  several domains) answers `?go-get=1` for that path with this repository and subdirectory
  `source`.
- Release tags are `source/vX.Y.Z`. They are created by the release tool, never by hand.
- The versions `v0.1.0` to `v0.10.1` stay resolvable under the old path
  `github.com/pedromvgomes/agentic-driver`. Later versions exist only under the new path.

## Rejected alternatives

- **Declare the repository's own path with `go.mod` in `source/`.** Imports would not
  change, but the Go command looks for `go.mod` at the repository root of a `github.com`
  path and finds none, so `go get` fails for every consumer. That works for a binary
  distributed as release assets, and not for a library.
- **`github.com/pedromvgomes/agentic-driver/source`.** It works without any service, but
  the path exposes the repository layout and changes again whenever the layout does.
- **`go.mod` at the repository root.** Tags stay bare, but a package's path is its module
  path plus its directory below `go.mod`, so `/source` appears in every import.
- **A mirror repository with bare tags.** This is how hatua ships its Go modules. It gives
  importers clean tags, at the price of a second repository, a push credential and a mirror
  pipeline, for a gain that is only cosmetic: the importer never types a tag. This
  repository diverges from hatua to avoid operating that second repository.

## Consequences

- The domain becomes part of every consumer's import path, and tags are permanent. A lapsed
  domain or an outage of the vanity service breaks resolution of versions the Go proxy has
  not yet cached.
- The path change is a breaking change for consumers, taken once.
- The vanity service must exist and serve the path before the first release under it can be
  fetched. Until it does, the module cannot be released under either path: the old path has
  no `go.mod` at its root, and the new host is not served. The move therefore lands only
  once the service answers for the path.
- Consumers of the old path receive no deprecation signal. Go delivers one only through a
  `// Deprecated:` line in a released `go.mod` of the old path, and none is released.
- Version numbers continue from the old line: the first release under the new path is
  `v0.11.0`, with its notes drawn from the commits since `v0.10.1`.
