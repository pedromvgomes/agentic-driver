# Architecture

Read this before moving a package boundary, adding a provider or adding a field to `Request`. Terms in
bold are defined in [CONTEXT.md](../CONTEXT.md), and the reasons are in [adr/](adr/).

## Overview

A program that wants a coding agent to do something builds a `Request` and gives it to a **Driver**. The
Driver owns the process: it starts the vendor's CLI, bounds it, and reads its output. A **Provider** owns
the dialect: how that CLI spells its flags, what it prints, and which variables carry its credential.

```mermaid
flowchart LR
  caller[Calling program] -->|Request| driver[Driver]
  driver -->|StreamCommand| provider[Provider]
  provider -->|Invocation| driver
  driver -->|argv, env, stdin| cli[claude or codex]
  cli -->|stdout lines| driver
  driver -->|line| decoder[Decoder]
  decoder -->|Event, Result| driver
  driver -->|events, then the Result| caller
```

## Code map

All Go code is one module under `source/agentic-driver/`. Paths below are in it.

| Where | Purpose | Depends on |
|---|---|---|
| the root package, `agentic` | `Driver` (`driver.go`, `stream.go`), the interfaces and `Request`, `Result`, `Event` (`provider.go`), the child's environment (`env.go`), redaction (`redact.go`), the sentinel errors (`errors.go`) | the standard library |
| `claudecode` | the Claude Code dialect; installs the CLI and verifies its signature (`install.go`, `release.go`, `openpgp.go`); saves and restores sessions (`session.go`) | the root package, `golang.org/x/mod/semver` |
| `codex` | the Codex dialect; installs the CLI by committed digest (`install.go`, `release.go`) | the root package, `golang.org/x/mod/semver` |
| `agentictest` | a fake CLI for this library's tests (`fake.go`), and `StandIn`, a scripted provider for a caller's tests (`standin.go`) | the root package |

Outside the module: `spikes/` holds throwaway experiments that nothing builds, and the root holds
documentation, CI and agent configuration only (ADR 0010).

In `provider.go`, `Provider` is what every dialect implements, and `Decoder` is what it returns for one
run. Every other interface there is a **Capability**: `Pinner`, `Installer`, `Isolator`, `Resumer`, `Permitter`, `SchemaConstrainer` and the rest.

## Invariants

- **Invariant:** the root package knows no provider. It never imports `claudecode` or `codex`, and never
  branches on a provider's ID. (The compiler refuses the import cycle; `.agentic-toolkit/repo.md`)
- **Invariant:** what a provider can do is the set of interfaces it implements. There is no "supports X"
  field, and each provider states its set as `var _` assertions. (`.agentic-toolkit/repo.md`, ADRs 0002 and
  0009)
- **Invariant:** a `Request` field a provider cannot honour is refused before a process starts, in
  `Driver.prepare` and in that provider's `StreamCommand`. It is never dropped or approximated.
  (`.agentic-toolkit/definitions/rules/refuse-unsupported-request-fields.md`, tests in `driver_test.go` and
  `codex/provider_test.go`)
- **Invariant:** `Run` is `Stream` folded to its last event. There is one command and one decoder for both.
  (ADR 0001, `TestRunAndStreamIssueTheSameArgv`)
- **Invariant:** the prompt travels on stdin, never in the argument list. (ADR 0008,
  `TestAPromptLargerThanAnArgvElementReachesTheCLIOnStdin`)
- **Invariant:** an **Isolated** child's environment is built from nothing, never copied and filtered.
  (`TestAnIsolatedChildInheritsNothingItWasNotGiven`)
- **Invariant:** `StreamCommand` adds no argument that narrows what the CLI loads. Such an argument goes in
  `IsolationArgs`, so an **Ambient** run stays the CLI as a terminal runs it. (ADR 0014,
  `TestOnlyAnIsolatedRunIsKeptFromLoadingConfiguration`)
- **Invariant:** a provider that starts the CLI outside a run uses the Driver's binary.
  (`.agentic-toolkit/definitions/rules/provider-spawns-the-driver-binary.md`)
- **Invariant:** `Installer` is implemented only where a named publisher's signature is checked. Pinning
  bytes alone is `Pinner`. (ADR 0004, `TestTheVendoredProviderPinsWithoutClaimingProvenance`)
- **Invariant:** a CLI that ran and said it failed is a **Verdict**: a `Result` and no error. An error means
  that no outcome is known. (ADRs 0001 and 0006)
- **Invariant:** a decoder reads a wire field, never the CLI's prose. The one exception is Codex's block
  phrase. (ADRs 0006 and 0007)
- **Invariant:** only the provider reads or writes the format of a saved session. (ADR 0013)
- **Invariant:** `agentictest.StandIn` accepts every `Request` field `claudecode` accepts.
  (`.agentic-toolkit/definitions/rules/stand-in-accepts-claudecode-request-fields.md`)
- **Invariant:** a Go library has no mirror repository. Its source repository serves it, through
  `vipengele/go-vanity`.

## Boundaries

- **The CLI process**: the Driver starts every run (`Driver.command`). The one other start is the version
  query a save makes in `claudecode/session.go`.
- **The network**: only `Install` uses it, from `claudecode/release.go` and `codex/release.go`.
- **The disk**: installed CLIs under the folder the caller names, saved sessions in the CLI's
  configuration folder, and Codex's schema files in a folder private to the user.
- **The module path** `go.pedromvgomes.dev/agentic-driver` is resolved by a host outside this repository
  (ADR 0010).

What crosses each and who is trusted is in the [threat model](THREAT_MODEL.md).

## Cross-cutting concerns

- **Errors** are sentinels in `errors.go`, wrapped, so a caller matches them with `errors.Is`.
- **Bounds**: every run has a timeout. On Unix, cancelling a run kills the CLI's whole process group;
  elsewhere only the CLI itself (`process_unix.go`, `process_other.go`).
- **Platforms**: nothing is installed on Windows, and sessions are not saved there.
- **Testing**: decoders are tested against captured CLI output in each provider's `testdata/`. Tests behind
  the `integration` tag drive the real CLIs, cost money, and are compiled but not run in CI.
- **Releases** are made by toleo from the commit history, and refused for a commit that did not pass CI
  (ADR 0010).

## What this is not

- Not a router: it reports a **Block**, and the caller decides whether to use another provider (ADR 0006).
- Not a common vocabulary for agents: model names, permission modes and tool names are each CLI's own.
- Not a sandbox: it passes on the limits a CLI offers and adds none.
- Not a store of history: it passes events on as they arrive and adds nothing up (ADR 0015).
- Not a dialogue protocol: a session asks by answering in the caller's schema (ADR 0011).
