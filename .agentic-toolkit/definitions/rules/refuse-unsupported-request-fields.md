---
description: Refuse an optional Request field a provider cannot express, both in Driver.prepare and in that provider's StreamCommand
---

# Refuse an optional Request field a provider cannot express, never drop it

A dropped field fails silently: the run answers without the instructions, tools or limits the caller asked for. `StreamCommand` is callable without the `Driver`, so `Driver.prepare` alone does not cover it.

## Applies to

A new optional `Request` field in `source/agentic-driver`.

- Add a capability interface in `provider.go` and an `Err*Unsupported` sentinel in `errors.go`.
- Gate the field on the interface in `Driver.prepare` (`driver.go`), before anything is spawned.
- Where a provider's `StreamCommand` refuses sibling fields directly (`codex/provider.go`), refuse the new one there too, with `ErrInvalidRequest`.
