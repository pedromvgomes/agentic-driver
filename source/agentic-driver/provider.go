// Package agentic drives headless coding-agent CLIs.
//
// The library owns the PROCESS and a provider owns the DIALECT. Argv assembly,
// timeouts, exit-code interpretation, stderr redaction and environment
// construction are written once, here, and no provider touches them. Flag
// spelling, the result-envelope schema, which variables carry auth and which
// ones can hijack the CLI are declared per provider.
//
// A provider declares what it can do by WHICH INTERFACES IT IMPLEMENTS, and the
// driver discovers that by type assertion — never a boolean field, never a
// switch on the provider ID, and never a method that exists only to return
// "not supported". A capability that is absent is absent from the type, so the
// driver can answer for it before spawning anything.
package agentic

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

// Provider is the mandatory interface. Every provider implements it.
type Provider interface {
	// Descriptor identifies the provider and names the binary it drives.
	Descriptor() Descriptor

	// StreamCommand translates a Request into the provider's own flags. It
	// returns ErrInvalidRequest for a request this CLI cannot express, so the
	// refusal arrives before a process is started rather than as a usage
	// message on stderr.
	//
	// It does not see the credential mode. The arguments an isolated run adds
	// come from Isolator, and the Driver puts them ahead of these, so a caller
	// running the Invocation without the Driver gets none of them.
	//
	// It is the only argv builder. A provider that spelled one invocation for
	// a streamed run and another for a batched one would have two dialects to
	// keep in step, and the day they drift is the day Run and Stream answer
	// the same Request differently.
	StreamCommand(Request) (Invocation, error)

	// NewDecoder returns a decoder for exactly one run, and is handed the
	// request that run is answering.
	//
	// The request is there because some outcomes are only legible against what
	// was asked for. A run given a Schema that produces no structured payload
	// has not answered, however cheerfully the CLI reports it — and the decoder
	// is the only thing positioned to read the provider's own signal for that,
	// rather than guessing from whether the text happens to parse.
	NewDecoder(Request) Decoder
}

// Decoder consumes the lines of one run, in order, and folds them into a
// Result.
//
// It is stateful, and per-run, because a Result is a fold rather than a
// projection of any single line. Codex spreads one across a whole stream — the
// session id arrives on the first line, the answer on the last agent message,
// the token usage on the terminal line — so a stateless function of the final
// line could not build one at all.
//
// Being an ordinary object fed lines from a slice is what keeps it testable
// against committed output from the real CLI, with no process involved.
type Decoder interface {
	// Decode consumes one line and reports what it means.
	//
	// A line the provider does not model yields the zero Event, which the
	// driver skips: a CLI adding an event type is not a reason to fail a run
	// that is otherwise working. An error means the line could not be
	// understood at all, which ends the run.
	//
	// It never returns EventKindResult. The terminal event is built by the
	// driver from Result, so there is exactly one thing in the library that
	// decides what a run finally said.
	Decode(line []byte) (Event, error)

	// Result is the fold over every line decoded so far.
	//
	// ok reports whether the run reached a terminal outcome. False means the
	// stream stopped before the CLI said how it ended, which is an outage: no
	// statement was made about the request, so there is no verdict to report.
	// A CLI that ended a turn badly returns true with IsError set — that is a
	// verdict, and the difference between the two is the whole point of the
	// second return value.
	Result() (result Result, ok bool)
}

// Isolator is optional: the provider can be handed a specific credential and
// run in an environment built from a fixed list, with whatever arguments keep
// it from loading configuration.
//
// An ambient run is the opposite on both counts: it inherits the parent's
// environment and loads what the CLI loads for a person in the same directory.
// What it finds there is the caller's responsibility, and the library neither
// filters nor inspects it.
//
// Only the provider can know this vocabulary. That ANTHROPIC_CUSTOM_HEADERS can
// carry an Authorization header and reroute billing outright is a fact about
// Claude Code; Codex's list is entirely different.
type Isolator interface {
	// DenyEnv names the variables that can redirect THIS CLI away from the
	// credential it was given.
	//
	// The guarantee comes from constructing the environment rather than
	// filtering os.Environ(), so nothing here can arrive by accident. The list
	// is the backstop for the day someone adds a pass-through option or copies
	// a parent environment in for a debugging session.
	DenyEnv() []string

	// AuthEnv renders a credential as the variables that carry it.
	AuthEnv(token string) map[string]string

	// IsolationArgs returns the arguments that keep the CLI from loading
	// configuration, or none for a CLI that takes no such argument. The Driver
	// puts them first in the argument list, ahead of everything StreamCommand
	// returns, when its credentials are isolated, and leaves them off an
	// ambient run.
	IsolationArgs() []string
}

// ModelResolver is optional: the provider understands family aliases, so a
// caller can ask for "opus" without naming a version.
//
// Resolution belongs to the provider because model naming is dialect: which
// families exist, and which build is currently the newest in one, is a fact
// about that CLI's vendor and nothing the library could know.
type ModelResolver interface {
	// ResolveModel turns a family alias into the concrete model it currently
	// means. A name that is already concrete, or that names no family the
	// provider knows, is returned unchanged — the CLI is the authority on what
	// it accepts, and rejecting a name here would break the day the vendor adds
	// one.
	ResolveModel(name string) string
}

// ConcurrencyLimiter is optional: the provider's credential cannot be shared by
// an unlimited number of concurrent runs.
//
// Absent means unconstrained, which is the honest default — a caller that
// discovers nothing here is being told nothing, and running one agent at a time
// is always safe. Present, the limit is a property of how the CLI holds its
// credential and not a tuning knob: exceeding it corrupts the credential rather
// than slowing anything down, and a run that starts with a credential another
// run has since rewritten fails as an authentication error miles from its
// cause.
//
// It carries a count rather than reporting a fact the type already states. A
// method answering "yes, serialise" would say exactly what implementing the
// interface says, so a caller building a semaphore would still have nothing to
// size it from; the number is the only thing the assertion cannot answer by
// itself.
type ConcurrencyLimiter interface {
	// MaxConcurrentRuns is how many runs may share one credential at a time.
	// It is at least 1: a provider that could run nothing at all would be
	// unusable rather than limited.
	MaxConcurrentRuns() int
}

// Resumer is optional: the provider can continue a prior session.
type Resumer interface {
	// ResumeArgs returns the arguments that continue sessionID. The provider's
	// own Command uses it; the driver asserts on the interface so a Request
	// carrying a SessionID is refused outright by a provider that would
	// otherwise start a fresh session and answer as though it had read the
	// history.
	ResumeArgs(sessionID string) []string
}

// SessionSaver is optional: the provider can copy a session into a stream and
// put it back, on another machine if need be. Only the provider reads the
// stream's format.
//
// An implementation keeps these terms:
//
//   - The session id and every path inside a copy are untrusted. An id that is
//     not a plain name, or an unexpected entry, is refused with ErrSessionCopy.
//   - RestoreSession checks the whole copy before changing anything, buffering
//     it on disk rather than in memory. A failure while writing may leave part
//     of a session, and restoring again replaces it.
//   - A successful restore replaces whatever is there for that id.
//   - SavedSession.CLIVersion is the version that saved, from both calls, and is
//     empty when unknown. It is reported and never checked.
//   - The working copy's path is checked at restore only, answering
//     ErrWorkDirMismatch when it differs from the one saved.
//   - SaveSession answers ErrSessionNotFound when there is nothing under the id.
//     A failed save may have written part of a stream: the caller discards it,
//     and RestoreSession refuses it with ErrSessionCopy.
//
// The caller saves only a session whose run has ended.
type SessionSaver interface {
	// SaveSession writes a copy of the session at.SessionID to w.
	SaveSession(ctx context.Context, at SessionLocation, w io.Writer) (SavedSession, error)
	// RestoreSession puts back the session copied in r.
	RestoreSession(ctx context.Context, at SessionLocation, r io.Reader) (SavedSession, error)
}

// AgentDefiner is optional: the provider accepts a roster of subagents on the
// command line, so a run that reads no configuration off disk can still
// delegate to one.
//
// It is a capability and not a Request field a provider may ignore, for the
// same reason resuming is: the failure of dropping it is silent. A run whose
// roster went missing does not fail — it answers the prompt itself, competently
// and with the wrong context, and nothing in the reply says a delegation never
// happened.
type AgentDefiner interface {
	// AgentArgs returns the arguments that declare the roster. It returns
	// ErrInvalidRequest for a roster this CLI cannot express, so the refusal
	// arrives before a process is started.
	AgentArgs(agents map[string]Agent) ([]string, error)
}

// Permitter is optional: the provider can be told on the command line what a
// scripted run may do, which holds for a run that reads no settings file.
//
// Separate from AgentDefiner because the two are separately absent: a CLI may
// take a roster and have no vocabulary for tool permissions, or the reverse.
type Permitter interface {
	// PermissionArgs returns the arguments that apply mode and allowedTools.
	// Either may be zero, meaning the CLI's own default.
	PermissionArgs(mode string, allowedTools []string) ([]string, error)
}

// Disallower is optional: the provider can name tools a scripted run must
// never be able to use, regardless of what AllowedTools or PermissionMode
// otherwise grant.
//
// Separate from Permitter because an allowlist alone cannot close this gap: a
// tool that needs no permission is invisible to it, so removing one from the
// run needs its own vocabulary. A provider may grant an allowlist without
// being able to remove anything from it, or the reverse, and folding this
// into PermissionArgs would force every existing implementer to change its
// signature to accommodate a capability some of them don't have.
type Disallower interface {
	// DisallowArgs returns the arguments that remove tools from what the run
	// may use. It returns ErrInvalidRequest for a deny-list this CLI cannot
	// express, so a provider with no per-tool vocabulary refuses the request
	// outright rather than silently honouring part of the list.
	DisallowArgs(tools []string) ([]string, error)
}

// SystemPrompter is optional: the provider can add to the CLI's own system
// prompt for one run.
//
// A capability rather than a Request field every provider honours, because a
// dropped system prompt fails silently: the run answers the prompt, without the
// instructions it was meant to answer under.
type SystemPrompter interface {
	// SystemPromptArgs returns the arguments that append prompt to the system
	// prompt, or none for an empty prompt.
	SystemPromptArgs(prompt string) []string
}

// MCPConfigurer is optional: the provider can be given MCP servers for one run,
// defined in full by the caller.
//
// A capability rather than a Request field every provider honours, because a
// dropped server fails silently: the run answers without the tools it was given
// and nothing in the reply says they were missing.
type MCPConfigurer interface {
	// MCPArgs returns the arguments that define servers, and the variables of
	// the child's environment those arguments refer to. A value of Env or
	// Headers appears in env and never in args, because an argument list is
	// readable by every process on the machine.
	//
	// It returns ErrInvalidRequest for a definition this CLI cannot express.
	MCPArgs(servers map[string]MCPServer) (args []string, env map[string]string, err error)
}

// MCPServer defines one MCP server: either a local command spoken to over its
// standard input and output, or a URL spoken to over streamable HTTP. Exactly
// one of Command and URL is set.
//
// Every string is literal. A `${NAME}` in one reaches the server as those
// characters, or the request is refused, and never becomes the value of a
// variable.
type MCPServer struct {
	// Command is the executable to start.
	Command string
	// Args are the command's arguments. They are visible in the process list,
	// so a secret belongs in Env.
	Args []string
	// Env is added to the command's environment. The values are secrets: they
	// stay out of the argument list, and are redacted from an error where they
	// appear literally, JSON-escaped or URL-encoded. Other encodings, such as
	// base64, are not covered. A form of 8 bytes or more is redacted wherever it
	// appears. A shorter one is redacted only where it stands as a whole word,
	// so it can appear in an error when glued to other letters, digits or
	// underscores, and a short value that is not secret, such as "true", is
	// blanked too.
	//
	// They are not secret from the run itself, nor from the other servers it
	// starts, which may inherit the CLI's environment.
	Env map[string]string

	// URL is the server's endpoint. It is visible in the process list, so a
	// secret belongs in Headers.
	URL string
	// Headers are sent with every request to URL. The values are secrets, on
	// the same terms as Env.
	Headers map[string]string
}

// Agent is one entry in a Request's roster.
//
// Deliberately two fields. Both are documented by the CLIs this drives; a
// richer definition — a tool grant, a model, a colour — would be written from
// memory, and a dialect written from memory produces a provider that passes its
// own tests and nothing else. A run-wide tool restriction is Request's
// AllowedTools, which is real.
type Agent struct {
	// Description tells the delegating agent when to use this one.
	Description string
	// Prompt is the subagent's instructions.
	Prompt string
}

// TurnLimiter is optional: the provider can bound the agent loop.
//
// A capability rather than a Request field every provider honours, because the
// two CLIs do not merely spell it differently — one has no concept at that
// granularity. Claude Code counts a turn as one iteration of the agent loop and
// bounds it with a flag. Codex counts a turn as the WHOLE loop, and has no
// configuration field for a limit at all; the nearest-looking spelling is
// accepted and silently ignored, which is the failure this interface exists to
// make impossible.
//
// A caller wanting one bound that behaves identically everywhere uses
// Request.Timeout, which the driver enforces itself and which asks nothing of
// the CLI.
type TurnLimiter interface {
	// TurnLimitArgs returns the arguments that bound the loop to maxTurns. It
	// returns ErrInvalidRequest for a bound this CLI cannot express.
	TurnLimitArgs(maxTurns int) ([]string, error)
}

// SchemaConstrainer is optional: the provider can bind the run's final answer
// to a JSON Schema.
//
// A capability rather than a Request field every provider honours, for the
// reason every gate here exists: a dropped schema fails silently and in the
// direction that looks like success. The run answers the prompt in prose,
// competently, and nothing in the reply says the shape was never applied — so
// the caller discovers it by feeding that prose to a JSON decoder somewhere
// else entirely.
type SchemaConstrainer interface {
	// SchemaArgs returns the arguments that bind the answer to schema.
	//
	// The schema is already a well-formed JSON object: the driver checks that
	// before any provider sees it. What remains is dialect, and it differs —
	// one CLI takes the document inline, another takes a path to it — so a
	// provider that needs the schema on disk puts it there itself, and owns
	// where that file lives and what it can be trusted to hold.
	//
	// It returns ErrInvalidRequest for a schema this CLI cannot express, and
	// ErrProviderUnavailable when the arguments could not be built at all: a
	// schema file that cannot be written is not a statement about the request.
	SchemaArgs(schema json.RawMessage) ([]string, error)
}

// Pinner is optional: the provider vendors its own copy of the CLI and runs it
// at an exact version.
//
// What it buys is not immobility but knowing when the CLI changed. Every
// provider decodes an output schema it does not own, against fixtures captured
// from a real binary, and a CLI that updates itself underneath one moves that
// schema without saying so. The break then surfaces on a user's machine as a
// decode failure. Pinned, it surfaces at the bump, as a failing test against a
// re-captured fixture.
//
// Implementing it also settles where the binary comes from. A vendored CLI is
// executed by absolute path, so there is no PATH lookup for something else to
// win and no launcher symlink to repoint — the binary that runs is the one
// whose bytes were checked against a digest this repository commits.
type Pinner interface {
	// BinaryPath is the absolute path of the pinned version. It is answered
	// whether or not that version is installed yet, because Install is how it
	// gets there.
	BinaryPath() string

	// Install fetches a version and refuses any bytes but the ones the pin
	// names. An empty version means the provider's pin.
	Install(ctx context.Context, version string) (InstallResult, error)
	// Installed lists the versions present, newest first.
	Installed(ctx context.Context) ([]string, error)
	// Prune trims old versions, never removing the pin.
	Prune(ctx context.Context, keep int) error
}

// Installer is Pinner plus provenance: the artifact is signed by a named
// publisher, and the trust anchor that names them is embedded in this
// repository rather than fetched alongside the artifact.
//
// The two are separate capabilities because they answer different questions and
// are separately achievable. "Which version runs" is settled by a committed
// digest, which any publisher's bytes can satisfy. "Who built it" needs a
// signature and a key, and a provider whose vendor publishes no signature this
// library can check cannot make that claim on any platform where the signature
// does not exist. Folding both into one interface would make every pinning
// provider assert a provenance it may not have.
//
// SigningIdentity is what keeps the two distinguishable by type assertion. An
// Installer that added no method would be satisfied by every Pinner, so the
// driver could not tell a verified build from a merely pinned one — which is
// the whole distinction.
type Installer interface {
	Pinner

	// SigningIdentity names the trust anchor the artifact was verified
	// against, in whatever form a human can compare with the publisher's own
	// published value.
	//
	// It carries a value rather than reporting a capability. A method whose
	// only job is to answer "yes, verified" states nothing an auditor can
	// check, and the question a caller actually has — verified by WHOM — would
	// still have nowhere to be answered.
	SigningIdentity() string
}

// BlockReporter is optional: the provider's dialect can recognise that the CLI
// refused to serve the credential, and say which of the reasons it was.
//
// It is a capability because the failure of its absence is silent and expensive.
// A caller routing around an exhausted subscription cannot tell a provider that
// never blocks from one whose dialect cannot read a block, and the two look
// identical right up to the night the window runs out — at which point the run
// fails as an ordinary bad turn and the fallback that was built for exactly this
// never fires.
//
// It carries the SET of reasons rather than reporting a capability the type
// assertion already states. A dialect commonly reads one reason and not another:
// an HTTP status distinguishes a spent allowance from a rejected token, while a
// CLI that reports only prose can honestly claim neither. A method answering
// "yes, I detect blocks" would leave a caller building a chain for one specific
// reason with nothing to check.
type BlockReporter interface {
	// DetectableBlocks names the reasons this dialect can recognise. Every
	// reason it names is one a run CAN come back carrying; a reason absent from
	// the list will never appear in a Result from this provider.
	DetectableBlocks() []BlockReason
}

// BlockReason says why a provider will not serve the credential it was given.
//
// The vocabulary is closed and small, and a reason earns a place in it only
// where the caller's correct response differs. Anything else is an ordinary bad
// verdict: IsError with no Block, which correctly tells a caller not to route
// on it.
type BlockReason string

const (
	// BlockExhausted means the credential's allowance for the current window is
	// spent. It lifts on a clock, so a caller may come back to this provider.
	BlockExhausted BlockReason = "exhausted"

	// BlockRejected means the credential is invalid or expired. It never lifts
	// on its own: coming back later reaches the same refusal, and a human has
	// to act.
	BlockRejected BlockReason = "rejected"
)

// Block is a provider declining to serve the credential.
//
// It is the one bad verdict that is a statement about the CREDENTIAL rather
// than about the request. Every other one says the run was considered and went
// badly; a block says the request was never considered at all — which is what
// makes it the only outcome where trying the same request against a different
// provider is the right response.
type Block struct {
	// Reason is why the provider will not serve the credential.
	Reason BlockReason

	// ResetsAt is when the allowance returns. Zero means the provider did not
	// report one, which is NOT a claim that it resets now: a caller with no
	// timestamp backs off on its own.
	//
	// It refines the routing decision and never drives it — Reason already says
	// whether the block lifts on a clock at all. Absolute rather than a
	// duration, because a caller that holds a Block in a routing table would
	// otherwise believe a window reopens as late as the value is old.
	ResetsAt time.Time
}

// Descriptor identifies a provider.
type Descriptor struct {
	// ID is the stable identifier, e.g. "claude-code".
	ID string
	// DisplayName is for humans.
	DisplayName string
	// Binary is the executable name looked up on PATH when the caller has not
	// pinned an absolute path.
	Binary string
}

// Request is what a caller asks for, in terms every CLI can be asked to
// honour. A field a provider cannot express is an ErrInvalidRequest from
// Command, not a silently dropped flag.
type Request struct {
	// Prompt is the single-shot instruction.
	Prompt string
	// SystemPrompt is appended to the CLI's own system prompt, which stays in
	// force. Empty appends nothing. It requires a SystemPrompter.
	SystemPrompt string
	// Model names a model, or is empty for the driver's WithModel default and
	// then the CLI's own, which an ambient run may take from its
	// configuration. A provider implementing ModelResolver also accepts a
	// family alias such as "opus" here.
	Model string
	// MaxTurns bounds the agent loop, or is zero for the CLI's default. It
	// requires a TurnLimiter, and it is counted in that provider's own unit —
	// see Result.Turns. Request.Timeout is the bound that means the same thing
	// everywhere.
	MaxTurns int
	// SessionID continues a prior session. It requires a Resumer.
	SessionID string
	// Agents is the roster of subagents the run may delegate to, keyed by the
	// name it delegates by. It requires an AgentDefiner.
	//
	// An isolated run reads no configuration, so the agent definitions a repo
	// has on disk are out of its reach and this roster is how a caller supplies
	// one. An ambient run loads the definitions on disk as well.
	Agents map[string]Agent
	// AllowedTools restricts the run to these tools, spelled in the provider's
	// own tool vocabulary. Empty leaves the CLI's own default in force, which
	// is broader, not narrower. An ambient run also loads the permission rules
	// of its configuration, which this list does not replace. It requires a
	// Permitter.
	AllowedTools []string
	// PermissionMode decides how the run answers permission prompts, spelled in
	// the provider's own vocabulary. Empty leaves the CLI's default, which an
	// ambient run may take from its configuration. It requires a Permitter.
	//
	// A mode that waives prompting outranks AllowedTools rather than combining
	// with it, so the two together leave the allowlist as documentation. The
	// provider does not reconcile them: which modes exist, and what each one
	// overrides, is dialect.
	PermissionMode string
	// DisallowedTools names tools the child process must not be able to use,
	// regardless of what AllowedTools or PermissionMode otherwise grant. It
	// requires a Disallower.
	//
	// A tool that needs no permission is invisible to AllowedTools, so an
	// allowlist alone cannot close it off — DisallowedTools is the field that
	// reaches it.
	DisallowedTools []string
	// MCPServers defines the MCP servers the run may use, keyed by a name made
	// of letters, digits, underscores and hyphens. It requires an
	// MCPConfigurer.
	//
	// In an isolated run these are the only servers a provider implementing
	// MCPConfigurer loads: one defined in the working directory, in the CLI's
	// settings or on the account is ignored. An ambient run loads those too,
	// and a server is a command the CLI runs, so a caller that does not trust
	// the working directory runs isolated.
	MCPServers map[string]MCPServer
	// WorkDir is the working directory of the child process, or empty for the
	// parent's.
	WorkDir string
	// Timeout bounds this invocation, overriding the driver's default.
	Timeout time.Duration
	// Schema binds the run's final answer to a JSON Schema, or is nil for an
	// unconstrained answer. It must be a JSON object, and it requires a
	// SchemaConstrainer.
	//
	// Set-or-not is the question, not empty-or-not: a schema that was set and
	// holds nothing is a request to be answered in a shape that nobody managed
	// to phrase, and it is refused rather than run unconstrained.
	//
	// A run carrying one answers in Result.Structured. A run that was given a
	// schema and produced no payload comes back with IsError set, because a
	// caller that asked for JSON and received prose has not been answered —
	// even where the CLI itself called the run a success.
	Schema json.RawMessage
}

// Invocation is what a provider says to run: the arguments after the binary,
// and the environment the dialect requires.
type Invocation struct {
	// Args is the argv after the executable.
	Args []string
	// Env is the provider's environment contribution: the variables that make
	// the CLI behave like a program being scripted rather than a TUI being
	// watched, and the values of a Request's MCPServers, which are secret. It
	// applies in both credential modes, because none of it is the credential.
	Env map[string]string
	// Stdin is piped to the child's standard input, or is nil to leave it on
	// the null device. A payload travels here rather than in Args because the
	// kernel caps a single argument (128 KiB on Linux), and a prompt carrying
	// a whole diff exceeds that and fails at exec.
	Stdin []byte
}

// Result is deliberately thin: what did it say, and what did it cost. A
// provider whose envelope has no counterpart for a field leaves it zero.
//
// Modelling each CLI's envelope faithfully would put the union of every
// provider's schema in the one type every caller has to read.
type Result struct {
	// Text is the agent's answer.
	Text string
	// SessionID identifies this session, for a later Resumer.
	SessionID string
	// Model is the model that actually answered, as the provider reported it.
	//
	// It is not the name that was asked for: a family alias resolves to a
	// build, and a CLI may substitute one. Since the model is what determines
	// the cost sitting next to it in Usage, a Result that reported only what
	// was requested would be describing a price nobody was charged.
	Model string
	// Usage is what the turn consumed.
	Usage Usage
	// Turns is how many turns the agent took, counted in the provider's own
	// unit.
	//
	// The unit is NOT comparable across providers, and nothing in the library
	// derives behaviour from it. Claude Code counts one turn per iteration of
	// the agent loop, so a run that called three tools reports several. Codex
	// counts one turn for the entire loop, so a single exec reports one
	// however much work it did. Reading the two as the same quantity makes an
	// exhaustive codex run look cheaper than a trivial Claude Code one.
	Turns int
	// Structured is the schema-conforming answer to a run that carried a
	// Request.Schema, exactly as the provider reported it. It is nil for a run
	// that asked for no schema, and nil alongside IsError for one that asked
	// and did not get it.
	//
	// Separate from Text because the two are not the same statement. Text is
	// what the run said; Structured is what it said in the shape it was
	// required to say it in, and the run where those diverge — an agent
	// explaining in prose that it could not satisfy the schema — is the one
	// worth being able to tell apart.
	Structured json.RawMessage
	// IsError reports that the turn failed. Usually that is the CLI's own
	// declaration, and the Result is still populated with Text carrying the
	// explanation. It is also set for a run that was given a Schema and
	// produced no Structured payload, which is the one verdict the library
	// reaches on its own.
	IsError bool
	// Blocked names why the provider declined to serve the credential, or is
	// nil for a run that was served.
	//
	// It is the field a caller routes on, and the only one that distinguishes
	// "this provider cannot answer for you right now" from "this provider
	// answered and the answer is that the work failed". IsError is true for
	// both, and falling back on it would spend a second credential on a task
	// that was going to fail wherever it ran.
	//
	// Nil is not a claim that the run was not blocked — only that nothing said
	// so in terms this provider can read. A caller that needs to know whether a
	// provider can speak at all asks BlockReporter before it builds a chain.
	Blocked *Block
}

// Usage is what a run consumed. Zero means the provider did not report it.
//
// The tokens and the cost do not cover the same work, so one cannot be derived
// from the other. The token counts are this run's, on its main model.
type Usage struct {
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int
	CacheCreationTokens int
	// CostUSD is the provider's own figure, not a computed one. It covers the
	// whole session, including the runs a resumed one continues, and the models
	// its subagents used. Adding up the CostUSD of successive runs on one
	// session therefore counts the earlier ones again.
	CostUSD float64
}

// EventKind classifies a streamed event across providers.
type EventKind string

const (
	// EventKindUnknown is a line the provider does not model. The driver skips
	// it rather than failing the run.
	EventKindUnknown EventKind = ""
	// EventKindText is agent output.
	EventKindText EventKind = "text"
	// EventKindToolUse is the agent invoking a tool.
	EventKindToolUse EventKind = "tool_use"
	// EventKindToolResult is a tool answering.
	EventKindToolResult EventKind = "tool_result"
	// EventKindUnreadable is a line whose type the provider models but whose
	// shape it could not read. Raw carries the line and Text the reason.
	//
	// Distinct from EventKindUnknown, which the driver skips: a line nobody
	// models is noise, while one the provider should have understood is a
	// signal — usually that the CLI's output has moved. A caller rendering a
	// turn shows that something happened it could not read; one diagnosing a
	// version drift reads Raw. Dropping it makes both indistinguishable from
	// a turn where nothing happened.
	//
	// Not an error, because the run's outcome arrives on the terminal line
	// regardless, and failing a run over a line that only drives display would
	// trade the result for the progress bar.
	EventKindUnreadable EventKind = "unreadable"
	// EventKindResult is the terminal event, built by the driver from the
	// decoder's fold. Its Result is the same value Run returns, because Run is
	// this event and nothing else.
	EventKindResult EventKind = "result"
)

// Event is one item from a streamed run.
type Event struct {
	Kind EventKind
	// Text is the content of a text event, or a tool's name or output.
	Text string
	// Result is set on EventKindResult.
	Result Result
	// Raw is the undecoded line, for a caller that wants the provider's own
	// detail without the library having to model it.
	Raw []byte
}

// InstallResult reports what an Install did.
type InstallResult struct {
	Version string
	Path    string
	// AlreadyPresent means the version was already installed and verified, so
	// nothing was downloaded.
	AlreadyPresent bool
}
