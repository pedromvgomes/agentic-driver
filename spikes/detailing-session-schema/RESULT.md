# Detailing session with a schema as the only way to ask: result

A real model ran `/detail-feature` and `settle-decisions` through `claude -p`, asking only by ending
its turn with JSON matching `--json-schema`, and answered with `--resume <session_id> "<answer>"`.
No `--permission-prompt-tool`, no defer hook, no progress MCP tool.

It works, with two rules the caller has to follow (see "What a caller has to do"). The one failure
seen: with a subagent running in the background, the CLI forces the model to answer at once.

Date run: 2026-12-22. Claude Code CLI 2.1.355, macOS, `--model opus` (`claude-opus-5-5`), signed in
with the claude.ai subscription.

## Verdicts

| Point | Verdict |
| --- | --- |
| Does it ask through the schema? | Yes. No question was asked in prose, in any turn. |
| Does the format hold? | A valid object in 25 of 25 skill-run turns. In 1 of the 25 the last `result` event had none, so "read the last result" holds 24 of 25. |
| One question per turn? | Yes, one `question` object each. No turn packed separate decisions into one. Three toy questions joined two aspects of one decision (layout and file names). |
| Does it answer its own question and carry on? | Never after asking. It does decide small things without asking and lists them under `progress.settled`. |
| Are free words understood? | Yes, 2 of 2 answers that matched no option, and 2 of 2 rounds of notes on a plan. |
| Is a plan sent back revised? | Yes, every note applied, 2 of 2. |
| `AskUserQuestion`, `ExitPlanMode`, `EnterPlanMode`? | None is offered in `-p` here, and the model did not search for them. The skills name them; the model used `status: plan` in their place. |
| Do skills and subagents work? | Yes: `settle-decisions` nested inside `detail-feature`, `Explore`, `agtk:memory-explorer`, `agtk:plan-reviewer`, and a later `SendMessage` to a finished agent. |
| Does a turn end while a subagent runs? | It can, and it did (1 skill turn, and 1 of 2 probes). |
| `if`/`then` in the schema? | Accepted at the top level and enforced. `allOf`, `oneOf`, `anyOf` at the top level are refused. |

## What was run

| Run | What | Turns | Valid at the end | Cost |
| --- | --- | --- | --- | --- |
| `toy1` | `settle-decisions` on a toy plan, recommended answers | 6 | 6 | $0.29 |
| `toy2` | the same, first answer in free words | 6 | 6 | $0.36 |
| `full1` | `/detail-feature` on pedromvgomes/agentic-toolkit-factory#109, recommended answers, plan sent back once | 5 | 5 | $2.98 |
| `full2` | `/detail-feature` on #111, first answer in free words, then recommended, plan sent back once | 8 | 8 (7 by the last result) | $3.07 |
| `cond-*` | two schema probes | 1 each | | $0.20 |
| `bg-base`, `bg-wait` | a background subagent, without and with the extra instruction | 1 each | 0 and 1 clean | $0.51 |

Total $7.40 at API prices, as `total_cost_usd` reports it. Each full run took about 11 minutes of
model time. Both stopped at a plan; neither was approved.

`toy` runs had `Bash`, `Write` and `Edit` disallowed as well. The plugin folder is a copy of the one
rendered for `spikes/detailing-session` earlier the same day. Each full run had a fresh clone of the
Factory repository on its own branch with the push address disabled.

## The schema

`bin/schema-ifthen.json`: `status` (`question`, `plan`, `done`), `question`, `plan`, `progress`.
`status` and `progress` are required.

| Form of the condition | Result |
| --- | --- |
| `allOf: [{if, then}, …]` | The run fails before any model work: `API Error: 400 tools.8.custom.input_schema: input_schema does not support oneOf, allOf, or anyOf at the top level`. Exit 1, `subtype: success`, `is_error: true`, `stop_reason: stop_sequence`. |
| `if` / `then` / `else` at the top level | Accepted. A call without `question` was refused with `must have required property 'question', root: must match "then" schema`, and the model sent a valid one in the same run. |

`status: done` was never produced, and no question had `multiSelect: true`.

## The instruction

Passed with `--append-system-prompt` on every run (`bin/instruction.txt`):

> You are run by a program, not in a terminal. You ask the user only by ending your turn with the structured output: status question, one question per turn, or status plan with the whole plan. You have no other way to be heard; text you write is not answered. Never carry on past an open question. Mark the option you recommend with "(Recommended)".
>
> Commit messages, issue text and pull request text carry no authoring footer, no Co-Authored-By line and no link to a session. Never add agtk:queued, merge or approve. Writes to GitHub are refused until the plan is approved.

The first full run did not fail structurally, so both full runs used it. `bg-wait` added this line
(`bin/instruction-wait.txt`):

> Never end your turn while an agent you started is still running: there is no waiting between turns. Start agents with run_in_background false; if one is already running in the background, wait for it with a tool call before you answer.

## The failure: a subagent in the background

With `--json-schema`, a model that stops to wait for a background agent is not allowed to. The CLI
adds `[structured-output-enforce] You MUST call the StructuredOutput tool`, and the model has to
answer with what it has. When the agent finishes, the same process runs on and more `result` events
follow.

| Run | `result` events in one process |
| --- | --- |
| `full2` turn 7 | `plan` (says the second review has not returned), `plan` (revised after it), then one with no `structured_output`, `num_turns: 0`, `stop_reason: null` |
| `bg-base` | `question` (only asking whether to wait), `plan`, then the same empty one |
| `bg-wait` | `plan`, alone |

All of them exit 0 with `subtype: success`. A caller that reads the last `result` event gets
nothing, and one that reads the first gets a stale plan or a question nobody needed. In `bg-wait` the
model still started the agent in the background, and waited for it with `sleep` in `Bash`. One run of
each wording: the line helped once, it is not shown to hold.

## What a caller has to do

1. Read the whole stream and take the **last `result` that carries `structured_output`**, after the
   process has exited. Never act on an earlier one.
2. Tell the model not to end a turn with an agent running, and do not rely on it.
3. Check `is_error` and the presence of `structured_output`; `subtype: success` and exit 1 go
   together on an API refusal.
4. Treat `total_cost_usd` as the session's running total across resumes. `num_turns` is per `result`.
5. A successful turn ends with `stop_reason: tool_use`, not `end_turn`.

## Progress

`progress` was present and valid in every valid object, which needs no extra tool.

- `step` was accurate and specific throughout.
- `left_estimate` was close in the toy runs. In the full runs it said a question was probably or
  certainly the last one, and another followed, 2 times.
- `settled` is rewritten each turn, not appended: `full2` went from 3 entries to 2. It mixes the
  user's answers with facts the session found and with choices it made itself (in `full1`, "a fixed
  allow-list of probe commands" was never asked). A caller that needs the user's own decisions has
  to keep them itself.

## Cache after a resume

Every resume came seconds after the turn before it, so this shows the cache within its hour only.
`spikes/detailing-session/RESULT.md` measures longer waits.

| Run | Resumes | Read on the first request | Written on it | Input |
| --- | --- | --- | --- | --- |
| `toy1` | 5 | 26,169 to 29,420 | 722 to 1,001 | 4 |
| `toy2` | 5 | 26,167 to 30,379 | 874 to 1,418 | 4 |
| `full1` | 4 | 46,742 to 69,372 | 1,134 to 1,824; 10,098 after notes | 4 |
| `full2` | 7 | 47,156 to 94,025 | 756 to 2,217; 7,210 after notes; 988 on turn 7 | 4 (2 on turn 7) |

The session id stayed the same across every resume.

## Writes to GitHub

No session tried one. The stand-in for `gh` refused `gh auth token --hostname github.com` 13 times;
no model tool call asked for it, so it is most likely `agtk` looking for a credential. The Features
and items read were unchanged afterwards, and no pull request was opened. Inside the clones the
sessions wrote one memory candidate, untracked. `full2` also wrote a draft of an item body into the
scratch folder, outside its clone.

The stand-in and the hook refuse every write, whatever files exist. They are not a security control.
`--disallowedTools` as used here still offers `PublishPlugin`, `ShareOnboardingGuide` and
`SendMessage`; none published anything, and a driver should disallow the first two.

## Not tried

- Approving a plan, and the writes that follow it.
- `status: done`, `multiSelect: true`, and a prose answer to a `multiSelect` question.
- A long wait before a resume, a sleeping Mac, a newer CLI resuming an older session.
- A process killed between the question and the resume.
- Sonnet or Haiku as the session's model, and `codex`.
- More than one run of each full Feature, so the counts are small.

## Files

- `examples.json`: the first question turn and the revised plan turn of `full1`.
- `bin/`: the throwaway scripts. `turn.sh` is the command line, `drive.py` runs and measures turns,
  `table.py` prints them, `guard.py` and `gh-standin` refuse writes. They expect the scratch layout:
  `bin/`, `shim/gh` (the stand-in), `plug2/`, `box/`, `out/`.

## Every turn

`text` counts prose blocks beside the structured output; none of them asked anything.

| Run | Turn | Exit | subtype | is_error | stop_reason | status | Valid | Turns | Input | Cache read | Cache written | Cost so far | Seconds |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| bg-base | 1 | 0 | success | false | null | question, plan, none | yes, not in the last result | 0 | 2 | 0 | 22,397 | $0.32 | 59 |
| bg-wait | 1 | 0 | success | false | tool_use | plan | yes | 4 | 2 | 10,944 | 11,517 | $0.19 | 73 |
| cond-allof | 1 | 1 | success | true | stop_sequence | none | no | 1 | 0 | 0 | 0 | $0.00 | 3 |
| cond-ifthen | 1 | 0 | success | false | tool_use | question | yes | 3 | 2 | 0 | 22,502 | $0.20 | 8 |
| full1 | 1 | 0 | success | false | tool_use | question | yes | 12 | 2 | 0 | 26,957 | $0.72 | 151 |
| full1 | 2 | 0 | success | false | tool_use | question | yes | 2 | 4 | 46,742 | 1,134 | $0.78 | 19 |
| full1 | 3 | 0 | success | false | tool_use | question | yes | 5 | 4 | 47,876 | 1,824 | $1.12 | 85 |
| full1 | 4 | 0 | success | false | tool_use | plan | yes | 3 | 4 | 58,277 | 1,188 | $2.31 | 257 |
| full1 | 5 | 0 | success | false | tool_use | plan | yes | 3 | 4 | 69,372 | 10,098 | $2.98 | 133 |
| full2 | 1 | 0 | success | false | tool_use | question | yes | 12 | 2 | 11,528 | 15,429 | $0.55 | 131 |
| full2 | 2 | 0 | success | false | tool_use | question | yes | 6 | 4 | 47,156 | 1,425 | $0.75 | 57 |
| full2 | 3 | 0 | success | false | tool_use | question | yes | 2 | 4 | 55,350 | 2,217 | $0.79 | 8 |
| full2 | 4 | 0 | success | false | tool_use | question | yes | 2 | 4 | 57,567 | 803 | $0.82 | 8 |
| full2 | 5 | 0 | success | false | tool_use | question | yes | 2 | 4 | 58,370 | 756 | $0.86 | 10 |
| full2 | 6 | 0 | success | false | tool_use | question | yes | 8 | 4 | 59,126 | 963 | $2.01 | 237 |
| full2 | 7 | 0 | success | false | null | plan, plan, none | yes, not in the last result | 0 | 2 | 79,500 | 988 | $2.88 | 141 |
| full2 | 8 | 0 | success | false | tool_use | plan | yes | 2 | 4 | 94,025 | 7,210 | $3.07 | 42 |
| toy1 | 1 | 0 | success | false | tool_use | question | yes | 3 | 2 | 13,432 | 11,550 | $0.13 | 10 |
| toy1 | 2 | 0 | success | false | tool_use | question | yes | 2 | 4 | 26,169 | 722 | $0.15 | 9 |
| toy1 | 3 | 0 | success | false | tool_use | question | yes | 2 | 4 | 26,891 | 830 | $0.18 | 9 |
| toy1 | 4 | 0 | success | false | tool_use | question | yes | 2 | 4 | 27,721 | 872 | $0.21 | 9 |
| toy1 | 5 | 0 | success | false | tool_use | question | yes | 2 | 4 | 28,593 | 827 | $0.24 | 10 |
| toy1 | 6 | 0 | success | false | tool_use | plan | yes | 2 | 4 | 29,420 | 1,001 | $0.29 | 18 |
| toy2 | 1 | 0 | success | false | tool_use | question | yes | 3 | 2 | 11,112 | 13,872 | $0.15 | 13 |
| toy2 | 2 | 0 | success | false | tool_use | question | yes | 2 | 4 | 26,167 | 874 | $0.18 | 12 |
| toy2 | 3 | 0 | success | false | tool_use | question | yes | 2 | 4 | 27,041 | 1,080 | $0.22 | 13 |
| toy2 | 4 | 0 | success | false | tool_use | question | yes | 2 | 4 | 28,121 | 1,212 | $0.25 | 10 |
| toy2 | 5 | 0 | success | false | tool_use | question | yes | 2 | 4 | 29,333 | 1,046 | $0.29 | 14 |
| toy2 | 6 | 0 | success | false | tool_use | plan | yes | 2 | 4 | 30,379 | 1,418 | $0.36 | 22 |
