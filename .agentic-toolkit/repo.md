# agentic-driver

A Go library for driving headless coding-agent CLIs. The library owns the **process**
(argv assembly, timeouts, exit-code interpretation, stderr redaction); a **Provider**
owns the **dialect** (flag spelling, event schema, credential variables). Providers live
in their own subpackages — `claudecode`, `codex` — and declare capabilities by which
interfaces they implement, discovered by type assertion rather than a boolean field or a
switch on provider ID.

Full usage docs are in [README.md](README.md). Vocabulary that means one specific thing
in this repo (Provider, Capability, Verdict, Outage, Block, Refusal, etc.) is fixed in
[CONTEXT.md](CONTEXT.md) — read it before naming something, since several of these terms
have a different everyday meaning that is deliberately avoided here.

## Commands

Run from `source/agentic-driver`, the only directory with a `go.mod`.

- **Build**: `go build ./...`
- **Vet**: `go vet ./...` and `go vet -tags integration ./...`
- **Unit tests**: `go test -race -count=1 ./...`
- **Integration tests** (drives real CLIs, costs money, not run in CI): `go test -tags integration ./...`

## Project structure

- `source/agentic-driver/` — all Go code; the module is `go.pedromvgomes.dev/agentic-driver`. The repository root holds no source. Package paths below are relative to it; `docs/` and `CONTEXT.md` stay at the repository root.
- Root package (`agentic-driver`) — the `Driver`, `Provider` interface, `Request`/`Result`/`Event`, environment and process handling. Identical for every provider.
- `claudecode/` — the Claude Code CLI dialect. Complete: implements every optional capability interface it can (`Pinner`, `Installer`, `ModelResolver`, `SchemaConstrainer`, `SessionSaver`, `BlockReporter`, ...). Saving and restoring a session answer `ErrSaveUnsupported` on Windows.
- `codex/` — the Codex CLI dialect. `codex.New` vendors a pinned binary on darwin/linux; `codex.NewOnPath` runs whichever is on PATH (Windows always uses this). Declares no `Resumer`, `SessionSaver`, `SystemPrompter`, `MCPConfigurer`, `TurnLimiter`, `AgentDefiner`, `Installer`, or `Disallower` (codex's nearest analogue, `features.multi_agent`, is a single switch over five tools at once, not a per-tool control); `PermissionArgs` refuses `AllowedTools` outright.
- `agentictest/` — a scripted fake binary used by unit tests to assert argv, environment, stdin, and working directory without spawning a real CLI; and `StandIn` (unix), a scripted provider that keeps its sessions on disk and saves and restores them.
- `docs/adr/` (repository root) — architecture decision records. Read the relevant ADR before changing behavior it governs; each one records the rejected alternative, which is the reasoning a diff alone won't show.
- `docs/ARCHITECTURE.md` and `docs/THREAT_MODEL.md` (repository root) — the package map with its invariants, and who and what is trusted. Read the first before moving a package boundary, the second before touching security.

## Conventions

- **Capabilities, not flags.** A provider that can do something implements the interface for it; a provider that cannot simply doesn't implement it. Never add a boolean "supports X" field or a switch on provider identity — callers assert on the interface (see `driver.DetectableBlocks()`, `driver.MaxConcurrentRuns()` in README.md for the pattern).
- **Compile-time capability proof.** Every provider file ends with a block of `var _ agentic.SomeInterface = (*Type)(nil)` assertions. When you add a capability to a provider, add its assertion there too — for both the vendoring type and its `*PathProvider` counterpart when applicable.
- **Request secrets are known material to redaction.** `Driver.suffix` passes the credential token and every `MCPServers` `Env`/`Headers` value to `redact`; a new secret-bearing `Request` field joins that list, and its value travels in `Invocation.Env`, never in argv.
- **Golden fixtures over hand-rolled ones.** `claudecode/testdata` and `codex/testdata` hold real captured CLI output (see each dialect's `testdata/README.md` for provenance). Decoders are tested against what they actually have to survive, not against JSON invented for the test.
- **Never key on prose to answer a supported question**, except where an ADR has recorded a specific, narrow exception (see ADR 0006 and ADR 0007). If you find yourself adding a new prose-parsing branch, check whether the question already has a modelled field elsewhere first, and write the ADR if it genuinely doesn't.

## Git workflow

- Conventional commits (`feat:`, `fix:`, `docs:`, `test:`, ...), scoped to the package touched, e.g. `feat(codex): ...`.
- Releases are made by toleo: `toleo release` opens a release pull request, and merging it tags `source/agentic-driver/vX.Y.Z` on `main` and creates the GitHub release. The release notes are the conventional-commit subjects, so a subject says what the change does for a consumer (see README.md "Releasing").

## Boundaries

### Always do
- Add compile-time interface assertions when a provider gains a capability.
- Add or update golden fixtures under `<dialect>/testdata` when decoder behavior changes, and record their provenance in that directory's `README.md`.
- Write or update an ADR when introducing a new exception to an existing documented rule (e.g., a new dialect that must read a status out of prose).

### Ask first
- Adding a new capability interface to the root package (it's a contract every provider is measured against).
- Changing the credential/environment allowlist for either dialect.

### Never do
- Compare `agentic.Result` with `==` (it carries a `json.RawMessage`); use `reflect.DeepEqual`.
- Commit secrets, tokens, or captured CLI output that embeds real credentials.
- Run `go test -tags integration ./...` as part of an automated check — it drives real, billed CLIs.
- Filter, inspect or harden what an ambient run loads. It is the caller's responsibility (ADR 0014).
