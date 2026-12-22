---
about: "the Claude CLI expands ${...} inside --mcp-config (headers twice) and silently drops a URL server with no type, so MCP values cannot be passed through as written"
saw:
  - source/agentic-driver/claudecode/provider.go
---

Observed against the pinned CLI, and encoded in `MCPArgs` and `checkMCPServer`
(source/agentic-driver/claudecode/provider.go): command, args, env and URL are expanded once, so a
value routed through a generated variable stays literal; header values are expanded a second time,
so a header containing `${` is refused. A URL entry without `"type":"http"` is dropped with no
error.
