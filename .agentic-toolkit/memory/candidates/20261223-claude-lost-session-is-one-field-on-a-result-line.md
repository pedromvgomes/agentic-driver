---
about: "claude answers a resume it cannot use with an ordinary result line, and only startup_failure_reason says the session is lost"
saw:
  - source/agentic-driver/claudecode/parse.go
  - source/agentic-driver/claudecode/testdata/missing-session.ndjson
---

The line has `subtype: error_during_execution`, `is_error: true`, no `result` and exit code 1
(`claudecode/testdata/missing-session.ndjson`, captured on 2.1.354). Only
`startup_failure_reason: resume_target_not_found` separates it from any other error verdict;
`parse.go` keys on that field and never on the `errors` prose. Measured on 2.1.356: an empty or
truncated transcript, and a session kept under another working directory, answer the same way.
