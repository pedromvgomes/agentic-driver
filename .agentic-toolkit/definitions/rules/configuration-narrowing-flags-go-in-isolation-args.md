---
description: A CLI flag that narrows what configuration is loaded goes in IsolationArgs, never in StreamCommand
---

# Put a flag that narrows what the CLI loads in IsolationArgs, never in StreamCommand

`StreamCommand` does not see the credential mode, so a narrowing flag there also applies to Ambient runs, which load what the CLI loads in a terminal (ADR 0014).

## Applies to

Provider argv in `source/agentic-driver`, such as `claudecode/provider.go` and `codex/provider.go`.
