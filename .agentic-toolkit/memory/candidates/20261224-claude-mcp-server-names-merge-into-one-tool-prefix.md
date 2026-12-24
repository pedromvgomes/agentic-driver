---
about: "claude tool prefix of an MCP server: two server names can share it on a run without --strict-mcp-config"
saw:
  - "claude 2.1.357, run directly with --mcp-config naming pro_be beside a .mcp.json naming 'pro be'"
---

On an ambient run the caller's `--mcp-config` servers load beside the working directory's
`.mcp.json` (`source/agentic-driver/claudecode/provider.go`, `MCPArgs` and `IsolationArgs`). With
identical names the `--mcp-config` definition wins and the checkout's command is not started
(2.1.354 and 2.1.357). With `pro_be` from the caller and `pro be` from the checkout both servers
start, and both list their tools under `mcp__pro_be__`, the prefix a caller allowlists. Allowing
`mcp__pro_be` or `mcp__pro_be__*` also permits calls to the checkout's tools (2.1.354, against a
local mock of the Messages API); when both servers define the same tool name, which one receives
the call varies between runs.
