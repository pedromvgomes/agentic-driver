# An ambient run is the CLI as a terminal runs it

An Ambient run loads what the CLI loads when a person runs it in the same directory with the same
environment: settings, skills, commands, agents, hooks, MCP servers and connectors. The library
passes no flag that narrows this. An Isolated claudecode run reads no configuration. An Isolated codex run
gets a constructed environment and the given token, and can still read the user's configuration and saved
logins, which is an accepted limit.

What an Ambient run finds is the caller's responsibility. The library does not inspect, filter or
harden it. A caller that does not trust a
working directory or a profile runs claudecode Isolated, or prepares what it hands over.

## Considered Options

- **Name plugin folders on the request and load them into an otherwise unconfigured run.** Rejected:
  the caller describes a second time what it already prepared, and the library mirrors how the CLI
  discovers what a folder holds.
- **Keep every run unconfigured and add an opt-in.** Rejected: the credential mode already says
  whether a run is the machine's own or built from nothing.

## Consequences

An Ambient run in a checkout runs that repository's hooks and MCP servers with the run's credential,
and a settings file there or in the user's profile can replace the credential. This narrows ADR 0012
to Isolated runs.
