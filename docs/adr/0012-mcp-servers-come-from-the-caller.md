# A run's MCP servers come from the caller, never from the machine or the working directory

A claudecode run loads exactly the MCP servers its `Request` defines, and none from the account's
claude.ai connectors, its settings or the working directory's `.mcp.json`. The caller passes each
definition in full, because an MCP server is a command the CLI runs with the session's credentials.

## Considered Options

- **Load the working directory's `.mcp.json`.** Rejected: a library that reviews pull requests runs inside
  checkouts whose authors it does not trust, and the file alone would execute their commands.
- **Let the caller name servers defined in that file.** Rejected for the same reason: the branch under
  review can redefine a named server.
- **Leave claude.ai connectors loading.** Rejected: they hand a session run by a program the account's
  mail and files, which no caller asked for.

## Consequences

A caller that relied on a connector loses it. A server's environment and header values are secrets, so
they never travel in the argument list: the dialect puts each in a variable of the child's environment and
the definition carries only the reference. Values are therefore literal, and visible to the session itself.

This holds for **Isolated** runs. An **Ambient** run loads what the CLI loads
([ADR 0014](0014-an-ambient-run-is-the-cli-as-a-terminal-runs-it.md)).
