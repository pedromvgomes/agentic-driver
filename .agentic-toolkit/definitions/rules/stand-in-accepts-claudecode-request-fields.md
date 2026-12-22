---
description: When claudecode accepts a new Request field, make agentictest.StandIn accept it too
---

# Make agentictest.StandIn accept every Request field claudecode accepts

`StandIn` stands in for `claudecode` in callers' tests. A field it does not accept makes `Driver.Run` refuse a request that works against the real provider, and no compile error or existing assertion reports the gap.

## Applies to

A `Request` capability added to `source/agentic-driver/claudecode`.

- Implement the interface in `source/agentic-driver/agentictest/standin.go`, with its `var _` assertion.
- Set the field in `TestStandInRepliesInOrderAndKeepsTheSession` (`standin_test.go`).
