# agentic-driver

A Go library for driving headless coding-agent CLIs.

The library owns the **process**; a provider owns the **dialect**.

- **Process** — argv assembly, context and timeout handling, exit-code
  interpretation, stderr redaction, environment construction. Written once, in
  this package, and no provider touches it.
- **Dialect** — flag spelling, event schema, the environment variables that can
  hijack a given CLI, resume semantics. Declared per provider.

Providers live in their own subpackages (`claudecode`, `codex`) and declare
their capabilities by which interfaces they implement, discovered by type
assertion rather than by a boolean field or a switch on provider ID.

## Usage

On a developer machine, run the CLI that is already installed and already
authenticated:

```go
provider, err := claudecode.NewOnPath()
if err != nil {
    return err
}

driver, err := agentic.New(provider, agentic.WithModel("opus"))
if err != nil {
    return err
}

result, err := driver.Run(ctx, agentic.Request{Prompt: "What does this repo do?"})
if err != nil {
    return err
}
fmt.Println(result.Text, result.Usage.CostUSD)
```

## Where the binary comes from

Each provider ships two constructors, one dialect, differing in the capability
that actually separates them:

- `NewOnPath()` runs whichever CLI is on PATH. It implements neither `Pinner`
  nor `Installer`, because a provider that runs someone else's binary has
  chosen no version and can vouch for none.
- `New(providersRoot)` installs its own copy at a pinned version and executes it
  by absolute path — so no PATH entry and no repointed symlink can substitute a
  different build.

Those are two guarantees, not one, and they are two interfaces:

- **`Pinner`** — I control which version runs. Both vendored providers implement
  it. It is what keeps each decoder and the fixtures it was written against
  describing the same CLI: an unpinned agent that updates itself moves its
  output schema silently, and the break lands on a user mid-run instead of on a
  red test at the bump.
- **`Installer`** — `Pinner`, plus a named publisher signed the artifact.
  `claudecode` implements it, verifying a signed manifest against an embedded
  key, and `SigningIdentity()` returns the fingerprint an operator compares
  against Anthropic's published one. `codex` does not: OpenAI signs its
  linux-musl release assets alone, and the npm channel that attests every
  platform needs a dependency tree an order of magnitude larger than this
  library. `codex` pins a committed tarball digest instead and checks the
  attestation by hand when the pin moves — see
  [ADR 0004](docs/adr/0004-pinning-and-provenance-are-separate-capabilities.md).

`Driver.SigningIdentity()` answers `ErrProvenanceUnsupported` for a provider
that pins without verifying a signature, and wraps `ErrInstallUnsupported`
alongside it for one that vendors nothing at all — a different state, acted on
differently, and distinguishable from the one call.

A vendoring provider is constructed before its binary exists, because `Install`
is how it gets there. `Driver.Ready()` reports whether a run could actually
start, so "configured" and "runnable" are distinguishable without spawning a
process:

```go
if err := driver.Ready(); err != nil {
    if _, err := driver.Install(ctx, ""); err != nil {
        return err
    }
}
```

`Run` returns an error only when the invocation could not be carried out or
could not be understood. A CLI that ran and reported a failure of its own comes
back as a `Result` with `IsError` set and a nil error — that is a verdict, and
reporting it as an outage sends people hunting a problem that is not there.

`Stream` returns the same run as an `iter.Seq2[Event, error]`, ending with a
terminal event whose `Result` is what `Run` would have produced.

## Choosing a model

`agentic.WithModel` sets the model every invocation uses; `Request.Model`
overrides it for one call. `Driver.Model()` reports the resolved model currently
in effect — the concrete name a request that names none would be answered by —
and is empty when no model has been chosen and the CLI's own default applies.

Where a provider implements `ModelResolver`, a family alias resolves to the
newest build in that family. Both providers do, and each dialect's aliases are
its own vendor's family names:

| claudecode alias | resolves to |
| --- | --- |
| `opus` | `claude-opus-5-6` |
| `sonnet` | `claude-sonnet-5-6` |
| `haiku` | `claude-haiku-5-5` |
| `fable` | `claude-fable-5-2` |

| codex alias | resolves to |
| --- | --- |
| `astra` | `gpt-6.3-astra` |
| `sol` | `gpt-6.2-sol` |
| `terra` | `gpt-6.1-terra` |
| `luna` | `gpt-6-luna` |
| `mini` | `gpt-5.4-mini` (needs an API key; a ChatGPT login is refused) |

There is deliberately no vocabulary shared between the two. A `sonnet` that also
meant something on codex would have this library assert that one vendor's model
is the counterpart of another's — an editorial claim it has no standing to make,
and one that would silently answer a provider swap with a model nobody chose. A
caller that wants the same model everywhere names it concretely.

Anything else is passed through untouched, so a concrete ID works and so does a
family newer than this library. An alias always means the newest build, so a
caller that has to stay on an earlier one names it: `claude-opus-5` reaches
Opus 5 while `opus` resolves to Opus 5.6.

`Result.Model` reports which model actually answered, which is not necessarily
the one that was asked for — and is what the cost beside it in `Usage` was
charged against.

```go
driver, _ := agentic.New(provider, agentic.WithModel("opus"))
driver.Model()                     // "claude-opus-5-6"
result, _ := driver.Run(ctx, req)
result.Model                       // what answered
```

## Structured output

`Request.Schema` binds a run's final answer to a JSON Schema. It requires a
provider implementing `SchemaConstrainer`: a request carrying a schema for a
provider that does not is refused by the driver with `ErrSchemaUnsupported`,
before a process starts, rather than answering in prose nothing marks as
unconstrained. Assert on the interface to know whether a provider offers it.

The schema must be a JSON object; anything else is `ErrInvalidRequest`.

```go
result, err := driver.Run(ctx, agentic.Request{
    Prompt: "Review this diff and report each finding.",
    Schema: findingsSchema,
})
if err != nil {
    return err
}
if result.IsError {
    return fmt.Errorf("the run reported a failure: %s", result.Text)
}
json.Unmarshal(result.Structured, &findings)
```

`IsError` does not say *why* a run failed, and an unmet constraint is not
distinguishable from any other bad verdict — a rejected credential and a turn
that ran out of turns both arrive the same way. `Text` is the only account a
caller gets, which is why it is worth propagating.

Both CLIs genuinely constrain the answer rather than suggesting a shape: a
prompt arguing against the schema still comes back conforming. They constrain by
different mechanisms — codex constrains the decoder, Claude Code validates a
tool call and retries — and the difference shows up when the model cannot
satisfy the schema at all. Claude Code eventually answers in prose and reports
the run a success; codex generates until it hits its output ceiling and reports
a failed turn.

Either way the outcome is the same to a caller: `IsError` set, `Structured` nil,
and `Text` carrying whatever account there is — the agent's own on Claude Code,
codex's own on a turn it failed, and a line the library supplies when codex
completes a turn having produced no answer at all. That is an **unmet
constraint**: a verdict, not an outage, because the run happened and whatever
account exists is worth reading.

A sandbox refusal on a schema-constrained run is an **unmet constraint** too.
Refusing is a successful verdict about authority, but it still leaves the caller
without the shape it asked for, and the shape is what this outcome reports.

`Result` carries a `json.RawMessage` and so is not comparable with `==`; compare
with `reflect.DeepEqual`.

## Asking the person running your program

A session asks by answering in your schema, and you answer by resuming it
([ADR 0011](docs/adr/0011-asking-is-a-schema-and-a-resume.md)). The library
models no question or plan: give the instruction as `SystemPrompt`, set
`Schema`, read `Structured`, and run again with `SessionID` set and the answer
as the prompt. The process ends at every question, so nothing is kept waiting.

Both capabilities the loop needs beyond a schema are optional, so check them
before the first run. Without this, a provider that cannot resume is found out
only after a question has been asked and paid for.

```go
if _, ok := driver.Provider().(agentic.Resumer); !ok {
    return agentic.ErrResumeUnsupported
}
if _, ok := driver.Provider().(agentic.SystemPrompter); !ok {
    return agentic.ErrSystemPromptUnsupported
}

req := agentic.Request{
    SystemPrompt: `You are run by a program. You ask the user only by ending your turn with the
structured output, one question per turn. Never end your turn while an agent you
started is still running.`,
    Schema: json.RawMessage(`{
        "type": "object",
        "required": ["status"],
        "properties": {
            "status": {"type": "string", "enum": ["question", "plan", "done"]},
            "question": {"type": "string"},
            "plan": {"type": "string"}
        },
        "if": {"properties": {"status": {"const": "question"}}},
        "then": {"required": ["question"]},
        "else": {
            "if": {"properties": {"status": {"const": "plan"}}},
            "then": {"required": ["plan"]}
        }
    }`),
    Prompt:  task,
    Timeout: 30 * time.Minute,
}

for {
    result, err := driver.Run(ctx, req)
    if err != nil {
        return err
    }
    if result.IsError {
        return fmt.Errorf("the run reported a failure: %s", result.Text)
    }

    var turn struct{ Status, Question, Plan string }
    if err := json.Unmarshal(result.Structured, &turn); err != nil {
        return err
    }
    if turn.Status == "done" {
        return nil
    }

    // answer is yours: show the question or the plan, return what the person said.
    req.Prompt, err = answer(turn.Status, turn.Question, turn.Plan)
    if err != nil {
        return err
    }
    req.SessionID = result.SessionID
}
```

- A resumed run is a new process. Pass the same `SystemPrompt`, `Schema`,
  `MCPServers` and `PermissionMode` on every run, and keep the same
  configuration directory and `HOME`, where the CLI stores the session.
- Resume a session once at a time.
- A resume that finds no usable transcript for this working directory is
  `ErrSessionNotFound`, from `Run` and `Stream` alike. An empty or truncated
  transcript and a session kept under another working directory both count.
- A run is bounded at five minutes unless `Request.Timeout` or
  `agentic.WithTimeout` says otherwise. A turn that does real work needs more.
- `Usage.CostUSD` is the session's total so far, so do not add it up across
  runs. The token counts are the run's own.
- Tell the session not to end a turn while an agent it started is running,
  because there is no waiting between turns. It is an instruction to a model,
  not a guarantee.
- The API refuses a schema with a top-level `allOf`, `oneOf` or `anyOf`, and the
  run comes back with `IsError` set. `if`/`then`/`else` works.
- `SystemPrompt` is appended to the CLI's own system prompt, which stays in
  force. It travels in the argument list, so the process list shows it, and one
  of 128 KiB or more is `ErrInvalidRequest`.

## Saving a session

A session can be copied into a stream and put back, on another machine if need
be. Only the provider reads the stream's format
([ADR 0013](docs/adr/0013-a-saved-session-is-a-stream-the-provider-owns.md)).
It requires a `SessionSaver`, which `claudecode` implements on every platform but
Windows. There, and with a provider that is not a `SessionSaver` such as `codex`,
both calls answer `ErrSaveUnsupported`.

```go
f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
if err != nil {
    return err
}
_, err = driver.SaveSession(ctx, result.SessionID, workDir, f)
if err := errors.Join(err, f.Close()); err != nil {
    os.Remove(path) // a failed save leaves nothing worth keeping
    return err
}
```

To continue it, restore the copy and resume:

```go
f, err := os.Open(path)
if err != nil {
    return err
}
defer f.Close()

saved, err := driver.RestoreSession(ctx, workDir, f)
if err != nil {
    return err
}
result, err := driver.Run(ctx, agentic.Request{
    SessionID: saved.SessionID,
    WorkDir:   workDir,
    Prompt:    "Carry on.",
})
```

- Save only a session whose run has ended.
- The working copy is yours to keep, uncommitted changes included, and has to be
  at the same path at restore.
- With `claudecode`, use the same configuration directory path on both machines.
  The transcript names saved large outputs by absolute path inside it, so under
  another path they cannot be re-read.
- `claudecode` cannot save a session whose working directory path holds
  decomposed Unicode characters, and answers `ErrSessionNotFound`: the CLI
  composes the path (NFC) before naming the project folder.
- A copy is as sensitive as the session, whose record holds whatever it read.
- After a failed save, discard whatever reached the writer.
- A successful restore replaces whatever is there for that session id. One that
  fails while writing may leave part of a session, and restoring again replaces
  it.
- `SavedSession.CLIVersion` is the CLI version that saved, or empty when
  unknown. It is not checked at restore. A `claudecode.NewOnPath` provider asks
  the binary the driver runs for it.

| error | meaning |
| --- | --- |
| `ErrSaveUnsupported` | the provider cannot save or restore on this platform |
| `ErrInvalidRequest` | the session id to save is not a plain name |
| `ErrSessionNotFound` | there is nothing to save under the session id |
| `ErrSessionCopy` | the stream is damaged, incomplete or another provider's |
| `ErrWorkDirMismatch` | the working copy is missing, or is at another path than the one saved |

## MCP servers

`Request.MCPServers` defines MCP servers for a run. It requires an
`MCPConfigurer`; any other provider refuses it with `ErrMCPUnsupported`.

```go
result, err := driver.Run(ctx, agentic.Request{
    Prompt: "What is left to do on the login work?",
    MCPServers: map[string]agentic.MCPServer{
        "tracker": {
            URL:     "https://tracker.example.com/mcp",
            Headers: map[string]string{"Authorization": "Bearer " + trackerToken},
        },
        "files": {
            Command: "mcp-files",
            Args:    []string{"--root", "docs"},
            Env:     map[string]string{"FILES_KEY": filesKey},
        },
    },
    AllowedTools: []string{"mcp__tracker__search", "mcp__files__read"},
})
```

Each server has exactly one of `Command` (spoken to over stdio) and `URL`
(streamable HTTP), under a name made of letters, digits, underscores and
hyphens. Its tools are named `mcp__<server>__<tool>` in `AllowedTools`.

An [isolated](#credential-modes) claudecode run loads these servers and no
others: not the account's claude.ai connectors, not the servers in its settings,
and not the working directory's `.mcp.json`, even when `MCPServers` is empty
([ADR 0012](docs/adr/0012-mcp-servers-come-from-the-caller.md)). An ambient run
also loads whatever servers and connectors the CLI finds for itself, and those
are the caller's responsibility
([ADR 0014](docs/adr/0014-an-ambient-run-is-the-cli-as-a-terminal-runs-it.md)).
On such a run an `AllowedTools` grant does not tell your server from one with a
look-alike name: a checkout's server named `pro be` shares the prefix
`mcp__pro_be__` with yours named `pro_be`, so allowing your server allows its
tools too.

Every value is literal: `${NAME}` is never replaced with a variable's value. A
header value containing `${` cannot be delivered as written and is refused with
`ErrInvalidRequest`.

`Env` and `Headers` values are secrets: they stay out of the argument list, and
are redacted from the stderr an error quotes where they appear literally,
JSON-escaped or URL-encoded. Other encodings, such as base64, are not covered. A
form of 8 bytes or more is redacted wherever it appears. A shorter one is
redacted only where it stands as a whole word, so it can appear in an error when
glued to other letters, digits or underscores, and a short value that is not
secret, such as `true`, is blanked too. They are not secret from the session, which can read them, nor from the other servers it
starts. `Args` and `URL` are visible in the process list.

## Credential modes

Two, chosen by the caller:

- **Ambient** — the CLI as a person runs it in a terminal in the same
  directory: it inherits the environment the process already has, uses whatever
  it is already authenticated with, and loads what it finds there. It is the
  default.
- **Isolated** — build the child environment from a fixed allowlist and hand
  the provider a specific token. The environment is *constructed*, never
  filtered from `os.Environ()`, so a variable nobody thought of cannot arrive
  by accident. The provider supplies the vocabulary through `agentic.Isolator`:
  which variables carry auth (`AuthEnv`), which ones can redirect the CLI
  somewhere else (`DenyEnv`), and which arguments keep it from loading
  configuration (`IsolationArgs`). The driver puts those arguments first in the
  argument list of an isolated run only, so a caller that runs a
  `StreamCommand` invocation itself gets none of them. A provider of your own
  implements all three, or `New` refuses isolated credentials for it.

An isolated claudecode run passes `--setting-sources "" --strict-mcp-config`, so
it loads no settings file and no MCP server but the request's. `codex` passes no
argument that narrows configuration in either mode: an isolated codex run has a
constructed environment and the given token, and can still read configuration.
Every codex run sets `approval_policy="never"`, over whatever the profile says:
nobody is there to approve a command, and an automatic reviewer could otherwise
let one write outside the sandbox the request named.

What an ambient run loads is the caller's responsibility: the library does not
filter, inspect or harden it
([ADR 0014](docs/adr/0014-an-ambient-run-is-the-cli-as-a-terminal-runs-it.md)).
An ambient claudecode run loads settings, hooks, skills, MCP servers and
connectors. In a checkout, it runs that repository's hooks and MCP servers with
the run's credential, and a settings file there or in the user's profile can
replace the credential. So check what each working directory and profile holds.
A caller that does not trust one runs claudecode `Isolated`, or prepares what it
hands over.

```go
driver, err := agentic.New(provider,
    agentic.WithCredentials(agentic.Isolated(token)),
    agentic.WithHome(configDir))
```

An isolated child has no SSH agent unless the driver is built with
`agentic.WithSSHAgent()`, which passes the parent's `SSH_AUTH_SOCK` through when
there is one. The socket lets the run, and anything it runs, authenticate with
every key loaded in the agent, to any host that accepts one. An ambient child
inherits it regardless.

A run that signs commits therefore needs Ambient, or `WithSSHAgent` plus git's
signing settings in the run's `HOME`, the directory given to `WithHome`.

Either provider can also be pointed at its own configuration directory, so a run
does not read or mutate the profile of the human at the machine. An ambient run
still loads what its working directory holds:

```go
provider, err := codex.NewOnPath(codex.WithConfigDir(profile))       // CODEX_HOME
provider, err := claudecode.NewOnPath(claudecode.WithConfigDir(dir)) // CLAUDE_CONFIG_DIR
```

For Codex that directory carries the credential as well as the settings: an
ambient run authenticates with the `auth.json` session it holds. An isolated run
uses the token `Isolated` was given, whatever session the profile holds.

## Falling back to another provider

A run can fail because the work failed, or because the provider will not serve the
credential at all. Only the second is worth retrying somewhere else — falling back on
the first spends a second subscription on a task that fails wherever it runs — and
`IsError` is `true` for both. `Result.Blocked` is what separates them:

```go
result, err := driver.Run(ctx, req)
if err != nil {
    return err // an outage: nothing was said about the request
}
if result.Blocked != nil {
    switch result.Blocked.Reason {
    case agentic.BlockExhausted:
        // The allowance is spent. It lifts on a clock; ResetsAt says when, if
        // the provider reported one. Route elsewhere.
    case agentic.BlockRejected:
        // The credential is invalid. It never lifts on its own.
    }
}
```

Ask what a provider can actually recognise BEFORE building a chain on it:

```go
reasons := driver.DetectableBlocks() // nil means nothing is claimed
```

- **claudecode** implements `BlockReporter` and names both reasons. Claude Code reports a
  blocked run the way it reports a rejected token — `subtype: "success"`, `is_error` set,
  and the HTTP status in `api_error_status` — so the status is the whole signal.
- **codex** implements it and names both reasons too, from less. Its terminal `turn.failed`
  carries one prose message, so the status is recovered from inside it — the API's own JSON
  error document, or codex's `unexpected status <code>` or `last status: <code>` — and only when neither is present
  does a `usage limit` phrase decide. `ResetsAt` is always zero; see
  [ADR 0007](docs/adr/0007-codex-reads-a-block-out-of-a-prose-message.md).
  With no credential at all the CLI exits before it starts a turn, which is an outage
  (`ErrProviderUnavailable`) and not a block.

Ask rather than assume: the two answer alike today and a dialect that cannot read a reason
looks identical to one that can, right up to the night a window runs out, when the run comes
back as an ordinary failed turn and the fallback never fires.

The library signals; it does not route. A `Driver` binds one provider at `New`, and a
`Request` is not portable between dialects — `AllowedTools` and `PermissionMode` are
spelled in the provider's own vocabulary, `SessionID` does not cross at all — so retrying
"the same request" elsewhere would silently run a different one. Composition over two
drivers belongs above this library. See
[ADR 0006](docs/adr/0006-blocks-are-verdicts-and-the-caller-routes.md).

## Running several agents at once

A credential is not always shareable, and which one is shareable is dialect.
`ConcurrencyLimiter` is how a caller finds out before it fans out:

```go
limit := driver.MaxConcurrentRuns() // 0 means nothing is claimed: unconstrained
```

- **codex** implements it and answers `1`. `codex exec` authenticates from
  `auth.json` under `CODEX_HOME`, rewrites that file in place as it refreshes,
  and its refresh tokens are effectively single-use — so two runs sharing a
  profile race to refresh it and leave a broken login behind, not a slow queue.
- **claudecode** does not implement it. A static bearer token in an environment
  variable is read, never rewritten, and any number of runs can read it at once.

Copying a profile into a directory per run does not lift the limit: the same
single-use refresh token is in every copy, so the first refresh invalidates the
rest. Only genuinely separate logins run concurrently — one driver each. See
[ADR 0005](docs/adr/0005-concurrency-is-a-property-of-the-credential.md).

The answer is the provider's and does not change with the credential mode: which
credential the CLI resolves is dialect, and the driver does not guess at it.

`DetectableBlocks` and `MaxConcurrentRuns` exist because those two capabilities
are worth asking about often enough to earn a convenience accessor; most are
not. `Driver.Provider()` returns the underlying `Provider` for any of the
rest — `Permitter`, `AgentDefiner`, `Resumer`, `TurnLimiter`, `Disallower`,
`SchemaConstrainer`, `SystemPrompter`, `MCPConfigurer`, `SessionSaver`, or one
not yet invented — so a caller can type-assert it directly, without
holding on to its own reference to the concrete provider passed to
`agentic.New` or submitting a `Request` just to read the refusal back:

```go
if _, ok := driver.Provider().(agentic.Disallower); ok {
    // this provider can apply Request.DisallowedTools
}
```

## Testing

Three layers, and only the third costs money:

1. **Golden envelopes** — `claudecode/testdata` holds raw output captured from
   the real CLI — success, a rejected credential, a turn limit, a usage error, a
   stream, a constrained answer and a run that gave up on producing one — so
   `Parse` is a pure function tested against what it actually has to survive.
2. **A fake binary** — `agentictest` builds a scripted stand-in that records its
   own argv, environment and working directory. Timeouts, cancellation, exit
   codes, process-group kill and credential isolation are all deterministic.
   `agentictest.NewStandIn` is a scripted provider for testing your own code
   (unix only).
3. **`go test -tags integration ./...`** — drives the real CLIs. Excluded from
   the default suite and from CI, and run by hand.

The `NewStandIn` provider answers runs with the replies you give it, in order,
and keeps its sessions under a directory you name. It accepts every `Request` field
`claudecode` accepts, and it saves and restores. Stand-ins with separate stores
share no session, so a session moves between them only through a saved copy.

```go
standIn := agentictest.NewStandIn(t, t.TempDir(), agentictest.Reply{Text: "done"})
driver, err := agentic.New(standIn)
```

## Releasing

The module is released by [toleo](https://github.com/pedromvgomes/toleo). `toleo release` opens a
release pull request that proposes the next version from the conventional commits since the last
release and writes the module's `CHANGELOG.md`; merging it to `main` tags
`source/agentic-driver/vX.Y.Z` and creates the GitHub release. Commit subjects are the release notes,
so a subject says what the change does for a consumer. A release is refused unless the tree of each release commit carries a passing `gt/validated-tree`
attestation written by a workflow token of this repository; the ADR states what that trusts. The check runs in `toleo-build.yml` before any tag exists, so a
push to `main` that bypassed branch protection is not tagged, and a dispatch that finishes an earlier
release is checked at that release's own commit.

The module path is `go.pedromvgomes.dev/agentic-driver`. The vanity host answers the go command with
the repository and the `source/agentic-driver` subdirectory, which is why the tag carries that
prefix and the import path does not:

```sh
go get go.pedromvgomes.dev/agentic-driver@latest
```

Versions up to `v0.10.1` were published under `github.com/pedromvgomes/agentic-driver`, with
their notes in `docs/releases/`.

## Status

Early. The API is not stable. `claudecode` implements every optional
capability interface it can. `codex` drives single-turn runs:
`StreamCommand`, the decoder, `PermissionArgs`, `SchemaArgs`, `AuthEnv` and
`DenyEnv` are written against captured output from the real CLI, at the version
`codex.New` pins. It declares no `TurnLimiter` (codex has no turn bound), no
`Resumer`, no `SessionSaver`, no `SystemPrompter`, no `MCPConfigurer`, no
`AgentDefiner`, no `Installer` and no `Disallower` (codex's nearest analogue,
`features.multi_agent`, is a single switch over five tools at once, not a
per-tool control), and its `PermissionArgs` refuses `AllowedTools` outright —
codex has no per-tool allowlist, and accepting one could only mean discarding
it. `codex.New` vendors on darwin and linux; Windows uses `codex.NewOnPath`.

## License

MIT
