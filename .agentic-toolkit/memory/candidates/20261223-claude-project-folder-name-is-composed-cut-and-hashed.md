---
about: "claude names a session's project folder from the NFC-composed working directory, cut to 200 units plus a hash"
saw:
  - source/agentic-driver/claudecode/session.go
---

`--resume` finds a transcript only under the folder named after the working directory
(`projectFolderPrefix`, `claudecode/session.go`): every character outside `[A-Za-z0-9]` becomes `-`,
one per UTF-16 unit, and past 200 units a `-` and a hash follow. The CLI composes the path (NFC)
first, measured on 2.1.354 (`cafe` + U+0301 became `caf-`). This library does not, so such a
session cannot be saved. The hash is not computable here, so a copy records the folder name.
