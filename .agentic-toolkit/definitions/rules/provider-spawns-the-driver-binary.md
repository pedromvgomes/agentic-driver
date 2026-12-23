---
description: A provider that spawns the CLI outside a run executes the Driver's binary, never its own PATH lookup
---

# Spawn the Driver's binary when a provider runs the CLI outside a run

A PATH lookup by `Descriptor.Binary` ignores `agentic.WithBinary`, so a binary the caller never chose runs with their environment, API keys included under ambient credentials.

## Applies to

Provider code in `source/agentic-driver` that starts the CLI itself, such as a version query in `claudecode/session.go`.

- Take the path from the Driver (`SessionLocation.Binary` for save and restore).
