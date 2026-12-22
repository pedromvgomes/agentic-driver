# Detailing session spike: result

A real model on the Claude subscription detailed a real Feature through `claude -p`. Every question
and the plan came out as data and were answered from outside. The session wrote its items and
opened its documents pull request after the plan was approved.

Date run: 2026-12-22. Claude Code CLI 2.1.355, macOS, Max plan, signed in with claude.ai.
Models: Opus 5.6 for the real sessions and the interviews, Haiku 5.5 for the timed ones.

## Verdicts

| Question | Verdict |
| --- | --- |
| Does it ask through the tool? | Yes, with one instruction (3 of 3). Without it, never (0 of 3). |
| Does a question wait for an hour? | Yes, 62 minutes in one process, when the hook's timeout is raised. It also survives a sleeping Mac: 15 minutes of sleep. |
| Does a saved session go on? | Yes. Answers, and a plan sent back in a resumed session, both reach the model. |
| Does a resume within the hour use Claude's cache? | Yes, after 50 minutes. Not after 60 or 75. One run each. |
| Is the Mac's sign-in found? | With no settings files read: yes. With a configuration folder of its own: no. |
| Do the skills work when loaded by folder? | Skills yes, by plain or prefixed name. Agents only by prefixed name. |
| Can progress travel with a question? | Yes, through a small MCP tool. Not as a line of text. |

## What a caller has to do

1. Pass `--permission-prompt-tool stdio`. Without it the CLI offers neither `AskUserQuestion` nor
   `ExitPlanMode` in `-p`, and the model asks in plain text.
2. Set the hook's `timeout` above the longest wait. The default is 600 seconds; at that point the
   question fails with `AbortError: Stream closed`, the model asks again and then gives up.
3. Append an instruction that every question goes through `AskUserQuestion` and every plan through
   `ExitPlanMode`.
4. Mark the progress tool `readOnlyHint: true`. In plan mode an MCP tool without it needs a
   permission, and with nobody answering on stdin the call fails.
5. Keep `SSH_AUTH_SOCK` in the environment when commits are signed. Without it `git commit` waits
   for a passphrase and never returns.
6. Handle a run that ends with plain text. `--resume <id> "<reply>"` continues it.

A question is held with a `PreToolUse` hook on `AskUserQuestion|ExitPlanMode`. It waits for the
answer, then returns `allow` with `updatedInput.answers` (an option's label or free words), or for
a plan `allow`, or `deny` with the notes as the reason. When the time runs out it returns `defer`:
the process exits 0 with `stop_reason: tool_deferred` and the call in `deferred_tool_use`. After
`--resume <id>` with no prompt the hook runs again for the same call and gives the answer.

## Waiting, saving and the cache

Tokens read from and written to the cache by the first request after the answer. The first 16,492
are the part every session shares.

| Session | Answer after | Process | Cache read | Cache written |
| --- | --- | --- | --- | --- |
| Kept alive | 62 min | the same | 16,492 | 18,401 |
| Saved at 60 min | 60 min | resumed | 16,492 | 18,466 |
| Saved at once | 50 min | resumed | 34,697 | 288 |
| Saved at once | 75 min | resumed | 16,492 | 18,496 |

Saving early costs nothing within the hour. Keeping a process alive past the hour gains nothing.

**A sleeping Mac.** A question waited 21 minutes, 15 of them with the Mac asleep by hand on mains
power, in three stretches. After waking, the same process took the answer, a plan sent back and an
approval, and ended normally. The hook measures its wait by the clock on the wall, so time asleep
counts toward the hour. While it waited, `claude -p` held nothing that keeps the Mac awake, so a Mac
set to sleep when idle would sleep. Sleep during a model request was not tried.

## Files a saved session needs

Tried by moving every file of a saved session out of the configuration folder and putting copies
back. All of it on one Mac: a new container is for pedromvgomes/agentic-toolkit-factory#103.

| File, under the configuration folder | Needed |
| --- | --- |
| `projects/<cwd with - for other characters>/<id>.jsonl` | Always. Enough on its own for a question, also in another working folder. |
| `plans/<name>-of-<id>.md` | When stopped at a plan. Without it the answer is lost silently and the model submits the same plan again. |
| `projects/<cwd>/<id>/` (`subagents`, `tool-results`) | Not tried without. The transcript refers to files in it. |
| `session-env/<id>`, `file-history/<id>` | Not for the two small sessions tried. |

With no transcript the CLI exits 1 with `No conversation found with session ID` and starts nothing.
The real session held 2.0 MB of transcript and 3.4 MB beside it; a search for Anthropic, GitHub and
private key formats found none. The working tree's uncommitted changes are part of a session too:
the interview edits `CONTEXT.md` and ADRs before the plan is approved.

## Sign-in

`--setting-sources ""` with the usual `CLAUDE_CONFIG_DIR` finds the sign-in. An empty
`CLAUDE_CONFIG_DIR` answers `Not logged in`. A driver either uses the user's folder or holds a
credential of its own. `--setting-sources ""` still loads the claude.ai connectors;
`--strict-mcp-config` keeps them out. It also drops the user's settings, so attribution lines have
to be turned off in `--settings`.

## Skills by folder

| How | Result |
| --- | --- |
| `--plugin-dir <plugin>` | `agtk:<skill>`; a skill calling another by its plain name works. `agtk:<agent>`; an agent called by its plain name is refused, and the model retries with the prefix or picks another agent. |
| `--add-dir <dir>` with `--setting-sources ""` | nothing is loaded |
| `--add-dir <dir>` with `--setting-sources project` | plain names for both, and the project's settings are read too |

An agent has to be `agents/<name>.md` in a plugin. `agents/<name>/AGENT.md` is not found.

## Progress

| How | Reported before a question |
| --- | --- |
| A line of text before the question | 3 of 12 |
| An MCP tool, by instruction | 4 of 4 |
| An MCP tool, and the hook refuses a question without a new report | 4 of 4, no refusal needed |

The tool takes the step, the settled decisions and the estimate of what is left.

## The real sessions

**`/detail-feature`** on pedromvgomes/agentic-toolkit#359: two questions, one plan, approved. It
created pedromvgomes/agentic-toolkit#477, wrote #363, changed one sentence of #359 and opened #478.
It took three processes: one ended because of point 4 above, one was stopped because of point 5.
Each resume went on from the same place and wrote nothing twice.

Writes to GitHub were blocked until the plan was approved, by a stand-in for `gh` on `PATH`, a hook
on `Bash` and a disabled push address. It refused a few harmless reads, and nothing it had to stop
got through. It is not a security control.

**`/plan-initiative`** on a Usage screen for the Factory app: 11 questions, five mocks and two plan
submissions in one process that ran 92 minutes, 72 of them waiting. The first plan was sent back
with notes and came back revised. After approval it created
pedromvgomes/agentic-toolkit-factory#108 with three Features and eight stubs, two stubs in
agentic-toolkit (#479, #480), a commit with the mocks and pull request #120. Parents, waits, labels
and pictures were compared with the plan and match it.

A mock is an SVG file whose path is named in the question. The caller draws the picture, and has to
load the mock's font, or the picture is wrong.

`agtk backlog labels sync` failed in this run, because the stand-in for `gh` gives out no token. The
labels were already there.

## Plan limits

`claude -p "/usage"` returns the subscription's limits as data (`usage_report.rate_limits.limits`)
with no model call. It listed a weekly limit and one for a single model, and no 5-hour limit.

## The fallback: questions through the Factory's own MCP server

Not needed. Questions, plans and answers work through the CLI's own tools. The only MCP tool a session
needs is the small one that reports progress.

## Not tried

- A resume by a newer CLI than the one that saved the session.
- A host that answers permission requests on stdin. Every run had stdin closed.
- A session saved while a subagent runs.

## Files

- `examples.json`: one real question, plan and progress report.
- `bin/`: the throwaway scripts. `hook.py` waits, defers and answers; `mcp.py` is the progress tool.
