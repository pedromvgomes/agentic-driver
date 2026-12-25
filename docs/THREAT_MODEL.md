# Threat model

Read this before writing, reviewing or triaging code that touches access, secrets, personal data,
logging, untrusted input or network exposure. To report a vulnerability, see
[SECURITY.md](../SECURITY.md).

Go paths are in `source/agentic-driver/`. Terms such as **Ambient**, **Isolated** and **Provider** are
defined in [CONTEXT.md](../CONTEXT.md).

## What this is and where it runs

A Go library that starts the `claude` or `codex` command-line tool on behalf of the program that imports
it, and reads back what the tool prints. It runs inside that program, as its user, on whatever machine
that is. It listens on no port. It uses the network only to download a CLI, when the caller calls
`Install`.

## What we protect

1. The integrity of a published version: a tag is an immutable Go module version that other programs
   compile in (ADR 0010, "takes a vanity path").
2. The integrity of a CLI this library installs, which then runs with the caller's authority.
3. The credential a run is given: the token of an **Isolated** run, and that no other variable takes
   its place.
4. The `Env` and `Headers` values of a request's MCP servers, which are secrets (ADR 0012).
5. A session's record and its saved copy, which hold whatever the session read (ADR 0013).
6. The restrictions a caller asks for: tools, permission mode, sandbox and turn limit.

## Who is trusted

- **The calling program, and whoever runs or configures it.** Choosing a wide permission mode, an MCP
  server or a folder is its right. The prompt is not covered: it may carry text from anywhere.
- **The maintainers of this repository**, to merge and to release. This does not extend to the content of
  a change under review: that is untrusted whoever wrote it. Forks and issue text are untrusted too.
- **The owner's own tools** in CI, such as `gt`, `toleo` and `lydite`.
- **Anthropic's release key**, for what `claudecode` installs. Its fingerprint is a constant in
  `claudecode/release.go`.
- **The digests committed in `codex/release.go`**, for what `codex` installs (ADR 0004).
- **The host of `go.pedromvgomes.dev`**, its DNS and its account: it decides which repository a first
  fetch of a version comes from (ADR 0010, "takes a vanity path").

Other accounts on the same machine are not trusted.

## Untrusted input

**Rule:** a value from the caller that becomes part of a path or of a command-line argument must be checked
by the library before it is used.

Anything fetched from the network is untrusted.

| Input | Enters at | Before it is used |
|---|---|---|
| The working directory's own configuration: settings, hooks, `.mcp.json` | the CLI, in `Request.WorkDir` | an **Isolated** `claudecode` run loads none of it (`IsolationArgs`, ADR 0012); an **Ambient** run loads it, and the caller answers for that (ADR 0014) |
| The parent's environment | `env.go` | an **Isolated** child's environment is built from a fixed list, never filtered from the parent's; `DenyEnv` is a second check |
| A downloaded Claude Code manifest and binary | `claudecode/release.go` | the signature is checked against the embedded key, then the version, then the binary's SHA-256 and size, before anything is put where it can run |
| A downloaded Codex package | `codex/release.go` | the whole archive matches a committed SHA-512 before it is unpacked; links, devices and paths that leave the folder are refused, and the unpacked size is bounded |
| A saved session copy | `claudecode/session.go` | `sessionRecord.check` lists the only files a copy may write, sizes are bounded, and every write goes through an `os.Root` that no link leads out of |
| What the CLI prints | `stream.go` and each provider's `parse.go` | a line is bounded at 4 MiB and kept stderr at 64 KiB; text goes to the caller as it came, model output included |
| Pull request content in CI | `.github/workflows` | the jobs that tag and publish run on `main` only; an untrusted value reaches a script through `env:` |

## Logs, errors and output

The library writes no log and prints nothing. What leaves it is an error, an `Event` or a `Result`.

- **Errors** may quote the CLI's stderr, redacted and cut to 256 bytes (`redact.go`). The run's token and
  every MCP `Env` and `Headers` value are removed as written, JSON-escaped or URL-encoded, and so is
  anything shaped like an `sk-` key or an `Authorization` header. Other encodings, such as base64, are not
  covered, and neither is a value shorter than 8 bytes that is glued to other word characters.
- **`Event` and `Result`** are not redacted. They carry what the agent said and, in `Event.Raw`, the CLI's
  own line, so they are as sensitive as what the run could read.
- **The process list** shows the argument list: the system prompt, and an MCP server's `Args` and `URL`. A
  secret never goes there. The prompt goes on stdin (ADR 0008), and the token and the MCP secrets go in
  the child's environment (ADR 0012).

A change that adds a log, or puts more into an error, keeps to these rules:

- Opaque internal IDs may be logged. Every method that takes an ID assumes it is opaque, so a session ID is
  safe to log. Passing an email address, a name or another contact detail as an ID is the caller's error.
- A request or a user object may be logged only when it is redacted.
- Credentials, session and reset tokens, and contact details, email addresses included, are never logged.

## Folders

**Rule:** a folder that holds something the library runs or trusts must belong to the user and be closed to
other accounts. This covers both CLIs: the folders they are installed in and the files written for a run.

## CI secrets and releases

- **Rule:** a stored secret may be used only through a GitHub environment that is protected to `main`. The
  `GITHUB_TOKEN` a job is given is not a stored secret.
- **Rule:** a release is made by merging toleo's release pull request on `main`, never by pushing a tag.

## Mechanisms to reuse

- **A new secret on `Request`** travels in `Invocation.Env` and joins the list `Driver.suffix` passes to
  `redact` (`driver.go`).
- **A value the driver injects into an isolated run** is added in `baseEnv` (`env.go`), ahead of `scrub`.
- **An argument that stops a CLI loading configuration** goes in `IsolationArgs`, not in `StreamCommand`.
- **A restriction a provider cannot apply** is refused in `Driver.prepare` and in that provider's
  `StreamCommand`, never dropped.
- **A tool pattern** goes through `checkToolPattern` (`claudecode/provider.go`), because the CLI reads a
  misplaced space as a wider grant.
- **A version** goes through `validateVersion` before it becomes part of a path or a URL.
- **A folder that must be closed to other accounts** is checked as `prepare` (`codex/install.go`) and
  `schemaDir` (`codex/provider.go`) do: a real folder, not a link, owned by this user and closed to others.
  Both read a Unix permission model; elsewhere schema files go in the account's own cache folder (ADR 0003).
- **A CLI started outside a run** uses the Driver's own binary (`SessionLocation.Binary`), never a second
  `PATH` lookup.

## Accepted risks

| Risk | Why it is accepted | Holds as long as |
|---|---|---|
| An **Ambient** run in a checkout runs that repository's hooks and MCP servers with the run's credential, and its settings can replace the credential | an ambient run is the CLI as a terminal runs it (ADR 0014) | an **Isolated** `claudecode` run, for a directory the caller does not trust, loads none of it |
| An **Isolated** `codex` run can still read the user's Codex configuration and saved logins | the `codex` dialect passes no argument that stops it (`IsolationArgs`, README) | the README and [CONTEXT.md](../CONTEXT.md) say so, and the run is given the caller's token, which Codex uses ahead of a saved login |
| `codex` proves which bytes it installs, not who built them | checking the attestation needs a dependency tree many times this library's size (ADR 0004) | a person checks the attestation when a digest is added, and `codex` does not implement `Installer` |
| Something running as the same user can replace the Codex schema file between the check and the run | Codex takes a path, so there is no handle to pass (ADR 0003) | the folder stays closed to other users |
| The session, and every MCP server it starts, can read all the MCP secrets of the run | the CLI needs the values in its environment (ADR 0012, README) | the caller defines every server of an **Isolated** run |
| A release is allowed by a commit status that any workflow with `statuses: write` could write | the check stops a release of code nobody ran, not a deliberate one (ADR 0010, "takes a vanity path") | whoever can write that status could release by other means |
| The owner's own tools run at moving versions in CI | their owner is this repository's owner | that stays true, and every third-party action or download is pinned |
| Dependabot's minor and patch updates merge without a person reading them | the waiting period and the checks stand in front | both stay in place, and a major update needs a person |
| Once added, a dependency is trusted in every job, its install scripts included, even where a job publishes or signs | adding a dependency means vetting it | it was vetted when it was added |

## Out of scope

- Whoever already controls the user's account or the machine.
- Inspecting, filtering or hardening what an **Ambient** run loads (ADR 0014).
- Restricting what the agent does beyond the arguments a CLI offers. **Isolated** says what a run loads,
  and is not a sandbox ([CONTEXT.md](../CONTEXT.md)).

## Judging a finding

1. Does the attacker it needs already hold a trusted position above, without going through a change
   under review? Then it is a correctness bug at most, not a vulnerability.
2. Does untrusted input reach something it can harm, without the handling stated above? Then it is a
   vulnerability.
3. Is its whole harm an accepted risk, under the stated condition? Then it is settled.
4. Is it not covered here? Say so, and judge it on its own.
