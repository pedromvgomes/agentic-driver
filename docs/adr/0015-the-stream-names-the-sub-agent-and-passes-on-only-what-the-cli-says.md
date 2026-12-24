# The stream names the sub-agent and passes on only what the CLI says

An event names the sub-agent it came from, and new event kinds report a sub-agent's start, progress
and end, a tool call that is still running, and a wait before a request is tried again. A provider
declares which of these kinds it can send. The library passes them on as they arrive: it keeps no
history for the caller, adds nothing up and does not decide that a run is stuck.

- **A sub-agent's text is asked for on the request.** It then arrives as ordinary text naming the
  sub-agent. A provider that cannot give it refuses the request.
- **An event carries the sub-agent's id only.** Its parent is on the start event, because that is
  the one place the CLIs state it.
- **An end is not final.** A CLI may resume a sub-agent under the same id after it ended, and a
  stopped one may still send events. Only the end of the stream says that nothing more will come.
- **A token count is the size of the sub-agent's context**, not what it has spent, because that is
  what the CLI reports.
- **A provider declares only kinds a caller can rely on.** Codex declares the start alone: on most of
  its models an end does not say which sub-agent it belongs to, and a failure is not reported. The
  set lists these kinds only, not the ones every provider sends.
- **A background shell command is not a sub-agent**, although Claude Code reports both through the
  same lines. It gives none of these events.
- **A sign of life does not extend the run's timeout**, which stays the caller's bound on the run.

## Considered Options

- **A separate kind for a sub-agent's text.** Rejected: text a caller receives today would move to
  the new kind.
- **Report an end once, when it is known to be final.** Rejected: that is known only when the run
  ends, so a live view would show finished sub-agents as running.
- **Add up a sub-agent's tokens from its messages.** Rejected: the library would report a number
  the CLI never gave.
- **One "still alive" kind with a reason.** Rejected: most of its fields would be empty on any
  given event.

## Consequences

A caller that needs history, such as a tree of sub-agents, builds it from the start events. A
provider that declares a kind may still not send it in every case, and the kind's documentation
says where the gaps are.
