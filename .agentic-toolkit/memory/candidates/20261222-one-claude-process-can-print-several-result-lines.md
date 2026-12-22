---
about: "one claude -p process can print several result lines, and the last can be empty, so the last result line is not the verdict"
saw:
  - source/agentic-driver/claudecode/parse.go
  - source/agentic-driver/claudecode/testdata/multi-result.ndjson
---

A background subagent that finishes after the turn has answered makes the CLI report again. Each
line's tokens and turns count since the previous line, while its cost is the session's running
total (`decoder.fold` in source/agentic-driver/claudecode/parse.go; the capture is
source/agentic-driver/claudecode/testdata/multi-result.ndjson).
