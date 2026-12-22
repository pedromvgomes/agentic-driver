# A session asks by answering in the caller's schema, and the library models no question

A program that puts a person inside a session needs the session's questions and plan as data, and the
library models neither. The caller says in the system prompt that the session asks only through its
structured output, sets a `Schema` that describes a question, a plan and the end, and answers with a new
run on the same `SessionID`. The shape of a question belongs to whoever writes the skills and draws the
screen, and every part the library needs for it, `Schema` and `Resumer`, is provider-neutral.

## Considered Options

- **Defer Claude Code's `AskUserQuestion` and `ExitPlanMode` through a `PreToolUse` hook** and expose
  questions, plans, answers and progress as library types. It works with a real model
  (`spikes/detailing-session`), but it ties the API to two Claude tool names, needs the library to inject
  an instruction and serve a progress tool and a hook, and leaves a text ending with no way to tell
  "finished" from a question.
- **The schema loop**, chosen. It works with a real model (`spikes/detailing-session-schema`), "done" is a
  value the model states, and progress is a required field rather than a tool it may skip.

## Consequences

- The process ends at every question, so there is no live session to keep waiting.
- The asking instruction travels in the argument list, the only place the CLI takes it, unlike the prompt
  (ADR 0008). The library refuses one too large for a single argument.
- The library cannot check that a session asked properly; a turn that does not match the schema is an
  unmet constraint like any other.
- A provider that cannot resume cannot be used this way, and `Resumer` is how a caller learns that.
