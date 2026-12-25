# Agentic Driver

A Go library that drives headless coding-agent CLIs. The library owns the **process**;
a **Provider** owns the **dialect**. This glossary fixes the words that mean different
things in each vendor's CLI, so that a term in this repo means one thing regardless of
which CLI is behind it.

## Language

**Provider**:
The dialect of one CLI — its flag spelling, its event schema, its credential variables.
_Avoid_: adapter, backend, driver (the **Driver** is the process side).

**Driver**:
The process side: argv assembly, environment construction, timeouts, cancellation,
stderr redaction. Written once and identical for every **Provider**.

**Capability**:
An optional behaviour a **Provider** declares by implementing an interface, discovered
by type assertion. A capability that is absent is absent from the type, so the **Driver**
answers for it before spawning anything.
_Avoid_: feature flag, option, supports-X boolean.

**Concurrency limit**:
How many runs may share one credential at a time, declared by a **Provider** implementing
`ConcurrencyLimiter`. It is a **Capability**: absent means unconstrained. Exceeding it
corrupts the credential rather than slowing anything down, so it is a property of how the
CLI holds its login and not a rate a caller tunes.
_Avoid_: rate limit, throttle, parallelism setting (all three suggest a knob about speed).

**Invocation**:
The argv after the executable, the non-secret environment the dialect requires, and
whatever the dialect writes to the child's stdin — the prompt, so that a request carrying a
full diff is not a single argv element large enough to fail at exec.

**Schema**:
A JSON Schema the final answer must conform to, and always a JSON object — a document that
could not be a schema is refused before a run starts. It is a **Capability**: a provider
that cannot constrain its output does not implement `SchemaConstrainer`, and the **Driver**
refuses the request rather than returning prose nothing marks as unconstrained. Asking for
a schema is asking by setting one, not by setting a non-empty one: an empty schema is a
question about shape that nobody managed to phrase, not the absence of the question.
_Avoid_: format, output format (the latter is a CLI flag about the transcript, not the answer).

**Saved session**:
One copy of a session that has ended its turn: what the **Provider**'s CLI needs to continue it,
as opaque bytes, restorable on another machine. It never holds the working copy or the
**Driver**'s credential, though a session's record holds whatever the session read.
_Avoid_: snapshot, checkpoint (both suggest the working copy is in it), export.

**Lost session**:
A resume of a session the CLI cannot find or cannot use. It is `ErrSessionNotFound`, and it is
neither an **Outage** nor a **Verdict**: the CLI ran and was understood, but no turn was run, so
there is no **Result**.
_Avoid_: expired session, invalid session.

**Ambient**:
A run that uses the machine as it finds it: its environment, its login and its configuration. It
behaves as the CLI does when a person runs it in a terminal in the same directory. It is the
default. What it finds there is the caller's responsibility.

**Isolated**:
A run that gets an environment built for it, the token the caller gave and what the request
names. With `claudecode` it reads no configuration of the machine, the user or the repository. With
`codex` it can still read the user's configuration and saved logins.
_Avoid_: sandboxed (a sandbox restricts what the agent may do, not what it loads).

### Outcomes

**Verdict**:
The CLI ran, was understood, and an outcome was determined — including an outcome it
considers a failure. A verdict is a populated **Result** with a nil error, and `IsError`
distinguishes a bad verdict from a good one. The outcome is usually the CLI's own; an
**unmet constraint** is the one the library determines for itself.
_Avoid_: failure, error (both are ambiguous between the two outcomes).

**Outage**:
The invocation could not be carried out or could not be understood — a missing binary, a
cancellation, or output that is not decodable. An outage is `ErrProviderUnavailable` and
carries no **Result**.
_Avoid_: crash, failure.

**Unmet constraint**:
A run given a **Schema** that produced no structured payload. It is a **Verdict**: the
`Result` is populated, the error is nil, `IsError` is set and `Structured` is nil, and
`Text` carries the agent's own account of why it could not answer in the required shape.
The CLI may have called the run a success — Claude Code does, on exit 0 — but the shape
the caller required is the library's to judge, because a caller that asked for JSON and
received prose has not been answered.
_Avoid_: schema error, validation failure (both suggest an **Outage**).

**Refusal**:
The agent declining to do something because its sandbox forbids it. A refusal is a
**Verdict** of success: the CLI did exactly what it was configured to do. It is not an
**Outage** and it does not set `IsError`.

A run that carried a **Schema** is the exception, and the **unmet constraint** wins:
an agent explaining in prose that it was not allowed to act has not answered in the shape
it was required to answer in, so `IsError` is set. The sandbox still did its job; the
caller still did not get what it asked for, and those are two different questions.
_Avoid_: block, rejection (a **Block** is the opposite outcome — a failed verdict about
the credential, where a refusal is a successful one about an action).

**Block**:
The provider cannot serve this credential right now. A block is a **Verdict** and a failed
one: `Result` is populated, the error is nil, `IsError` is set and `Blocked` names the
reason. It is the one bad verdict that is a statement about the CREDENTIAL rather than
about the request — every other one says the run was considered and went badly, while a
block says the request was never considered at all. That is what makes it the outcome a
caller routes on: it is the only one where trying the same request against a different
**Provider** is the right response.

Two reasons are modelled, and a reason exists only where the caller's correct response
differs. **Exhausted** means the credential's allowance for the current window is spent;
it lifts on a clock, and `ResetsAt` says when where the **Provider** reports it. **Rejected**
means the credential is invalid or expired; it never lifts on its own and a human must act.
An unrecognised failure is not a block: it is `IsError` with no `Blocked`, which correctly
tells a caller not to route on it.

A block is a **Verdict** on whichever channel the **Provider** learns it from. "This
credential is spent" is a statement about the request, so reading it as an **Outage** would
tell a caller "unknown failure, perhaps retry" where the truth is "definitively blocked, go
elsewhere". A **Provider** reads a block from a wire token — a status code, a typed field —
rather than from a CLI's own prose, which is display copy that changes between releases. A
dialect whose stream carries no such token anywhere may fall back to a single phrase, and
only after every wire token has been tried: codex is the one that does, deliberately and
narrowly, per ADR 0007.
_Avoid_: rate limit, throttle (both suggest a **Concurrency limit**, which is about
sharing one credential across simultaneous runs and is not an outcome at all); refusal.

**Detectable blocks**:
Which **Block** reasons a **Provider**'s dialect can actually recognise, declared by
implementing `BlockReporter`. It is a **Capability**: absent means the **Provider** reports
no blocks, and a caller building a fallback chain on one would get a chain that never
fires. It carries the SET of reasons rather than a yes, because a dialect can commonly read
one reason and not another, and the set is the only thing the type assertion cannot answer
by itself.

### The stream

**Event**:
One decoded item from a run, projected onto the provider-neutral `EventKind` vocabulary.
The raw line is carried alongside for a caller that wants a **Provider**'s own detail.

**Main agent**:
The agent the request was given to. The **Result** is its answer, and never a **Sub-agent**'s.
_Avoid_: parent (a **Sub-agent** can be one too), root agent.

**Sub-agent**:
An agent started inside a run, by the **Main agent** or by another sub-agent, to do part of the
work. An **Event** names the sub-agent it came from wherever the **Provider** says which one that
is. Only a request that asks for a sub-agent's text is sure to receive all of it.
_Avoid_: task, thread, worker (each is one CLI's own word, and covers other things there).

**Decoder**:
A per-run, stateful object that consumes the lines of one run and produces **Event**s and,
at the end, the **Result**. Stateful because a **Result** is a fold over the whole run, not
a projection of its last line.

**Result**:
What the run said and what it cost. Deliberately thin: a field the **Provider** has no
counterpart for is left zero.

**Turn**:
**Ambiguous across providers — see Flagged ambiguities.** In this repo, `Result.Turns` is
whatever the CLI itself counted as a turn, in its own units.

## Flagged ambiguities

**"Turn"** — the two CLIs count different things under this word.
Claude Code's `num_turns` counts *iterations of the agent loop*: one turn per
model round-trip, so a run that calls three tools reports several. Codex's
`turn.started` fires once for the *entire* agent loop, so a plain `codex exec`
always reports one however many tools it ran.
Resolution: `Result.Turns` is reported in the provider's own unit and is **not**
comparable across providers. Nothing in the library derives behaviour from it. A caller
wanting a portable bound on a run uses `Request.Timeout`, which the **Driver** enforces
identically everywhere.

**"Envelope"** — used loosely for both a single terminal JSON document and the terminal
line of a stream.
Resolution: reserve **envelope** for a whole document that a **Provider** emits as its
final word, and **Event** for one item of a stream. Codex has no envelope at all; its
`--json` is a stream throughout, and its **Result** exists only as a fold.

**"Permission mode"** — Claude Code has one axis (`--permission-mode`); Codex has two
(`sandbox_mode` and `approval_policy`).
Resolution: `Request.PermissionMode` is spelled in the **Provider**'s own vocabulary and
each **Provider** maps it to the axis that actually constrains authority. For Codex that
is `sandbox_mode`; `approval_policy` is always `never`, because a driven run has
nobody to approve anything.

**"Structured output"** — one word for two mechanisms that fail differently.
Codex constrains the decoder itself: the final `agent_message` cannot be invalid JSON, but
it can be schema-valid nonsense, and a schema nothing satisfies makes the run generate
until it hits its output ceiling and reports a failed turn. Claude Code offers the model a
tool, validates each call against the schema, feeds a rejection back and lets it retry —
and when it gives up it answers in prose, on exit 0, calling the run a success.
Resolution: the library reports the OUTCOME, never the mechanism. A payload is
`Result.Structured`; its absence on a run that required one is an **unmet constraint**.
Nothing in the library derives behaviour from which of the two produced it.

**"Config directory"** — both providers take `WithConfigDir`, and it redirects a
different amount in each.
`CLAUDE_CONFIG_DIR` names where Claude Code keeps its settings, and the claudecode dialect
overrides `HOME` alongside it so a Node program writes its cache inside the nominated
directory rather than the operator's. `CODEX_HOME` names the whole Codex profile —
configuration AND `auth.json` — so the codex dialect sets that one variable and leaves
`HOME` to `Driver.WithHome`.
Resolution: the option means "the directory this run reads its own configuration from" in
both. What differs is the credential. A session in a Codex profile authenticates an
**Ambient** run. An **Isolated** run uses the token it was given, whatever session the
profile holds.

**"Tool allowlist"** — assumed to exist everywhere because Claude Code has one.
Resolution: it is a **Capability**, not a given. Codex has no per-tool allowlist of any
kind, so it refuses `AllowedTools` rather than accepting and discarding it.

**"Tool deny-list"** — the mirror image of the allowlist, and assumed to be easier to
support approximately because "remove one tool" sounds smaller than "name every tool
allowed." It isn't: `Request.DisallowedTools` requires a **Provider** implementing
`Disallower`, a capability distinct from `Permitter` because a provider can grant an
allowlist without being able to remove anything from it, or vice versa. Codex has no
per-tool removal mechanism either — its nearest analogue, `features.multi_agent`, is a
single on/off switch over five tools at once, not a per-tool control — so it refuses
`DisallowedTools` outright rather than mapping a handful of names to that switch and
refusing the rest. A **Capability** that only partially honors what it is asked is the
same silent-scope failure as one that honors nothing while claiming to.

## Example dialogue

> **Dev:** Codex exited 1 and the stream ends in `turn.failed`. Is that an outage?
> **Domain expert:** No — it ran, we understood it, and it told us it failed. That's a
> **Verdict**. Populated **Result**, `IsError` true, nil error.
> **Dev:** And the run where the agent said "I couldn't create out.txt, this workspace is
> read-only"?
> **Domain expert:** Exit 0, `turn.completed`. That's a **Refusal**, and a refusal is a
> successful verdict — the sandbox did its job. `IsError` stays false.
> **Dev:** So when *is* it an outage?
> **Domain expert:** When there's no stream to read. Pass a flag codex doesn't know and you
> get exit 2, empty stdout, and a usage message on stderr. Nothing there is a statement
> about the request, so that's an **Outage**.
> **Dev:** Now one with a **Schema**. Claude Code exited 0, `subtype` is `success`, and it
> answered in prose instead of the shape. Another refusal?
> **Domain expert:** No — nothing forbade it, it just could not satisfy the schema. That's
> an **unmet constraint**, and it's the one outcome we determine ourselves: `IsError` true,
> `Structured` nil, whatever the CLI's own exit code says. A caller that asked for JSON and
> got prose has not been answered.
> **Dev:** And if the sandbox HAD forbidden it, on a run carrying a schema?
> **Domain expert:** Still an unmet constraint. A refusal is a successful verdict about
> authority; the schema is a question about shape. The run failed the second one.
> **Dev:** Last one — both reported one turn. Same thing?
> **Domain expert:** Different units entirely. Claude counted one loop iteration; codex
> counted one whole loop. Don't compare them.
