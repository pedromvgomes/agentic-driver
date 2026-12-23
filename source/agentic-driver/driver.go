package agentic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"time"
)

// defaultTimeout bounds an invocation the caller has not bounded itself.
const defaultTimeout = 5 * time.Minute

// killGrace bounds the wait for a child that ignores the kill signal, or holds
// stdout open after exiting. Without it, waiting on the process can block past
// the deadline that was supposed to end it.
const killGrace = 5 * time.Second

// Driver runs one provider's CLI.
//
// It owns everything about the process and nothing about the dialect: a change
// to how timeouts, cancellation, environments or stderr are handled is a change
// to this file, and reaches every provider at once.
type Driver struct {
	provider   Provider
	descriptor Descriptor

	binary  string
	creds   Credentials
	timeout time.Duration
	model   string
	path    string
	home    string
	workDir string

	sshAgent bool
}

// Option configures a Driver.
type Option func(*Driver)

// WithBinary pins the executable to an absolute path, so no PATH lookup can be
// won by something else and no launcher symlink can be repointed. Without it
// the driver resolves the descriptor's binary name on PATH.
func WithBinary(path string) Option {
	return func(d *Driver) { d.binary = path }
}

// WithCredentials selects the credential mode. The default is Ambient.
func WithCredentials(c Credentials) Option {
	return func(d *Driver) { d.creds = c }
}

// WithModel sets the model every invocation uses unless Request.Model names
// another. It accepts whatever the provider's own CLI accepts, including a
// family alias such as "opus" where the provider implements ModelResolver.
func WithModel(name string) Option {
	return func(d *Driver) { d.model = name }
}

// WithTimeout bounds every invocation that does not set Request.Timeout.
func WithTimeout(t time.Duration) Option {
	return func(d *Driver) { d.timeout = t }
}

// WithChildPath sets the PATH given to an isolated child.
func WithChildPath(p string) Option {
	return func(d *Driver) { d.path = p }
}

// WithHome sets the HOME given to an isolated child. It defaults to the
// parent's, which means an isolated run still reads the caller's own agent
// configuration — nominate a directory to prevent that.
func WithHome(dir string) Option {
	return func(d *Driver) { d.home = dir }
}

// WithSSHAgent passes the parent's SSH_AUTH_SOCK to an isolated child, when the
// parent has one. An ambient child inherits it regardless. See Isolated for what
// the socket grants.
func WithSSHAgent() Option {
	return func(d *Driver) { d.sshAgent = true }
}

// WithWorkDir sets the working directory for invocations that do not set
// Request.WorkDir.
func WithWorkDir(dir string) Option {
	return func(d *Driver) { d.workDir = dir }
}

// New builds a driver for a provider.
//
// It resolves the binary now rather than at the first Run, so a missing CLI is
// reported where the caller is configuring things instead of in the middle of
// a request.
func New(p Provider, opts ...Option) (*Driver, error) {
	if p == nil {
		return nil, errors.New("agentic: no provider")
	}

	d := &Driver{
		provider:   p,
		descriptor: p.Descriptor(),
		creds:      Ambient(),
		timeout:    defaultTimeout,
		path:       minimalPath,
		home:       os.Getenv("HOME"),
	}
	for _, opt := range opts {
		opt(d)
	}

	if d.descriptor.ID == "" {
		return nil, errors.New("agentic: provider has no ID")
	}
	if d.creds.isolated {
		if _, ok := p.(Isolator); !ok {
			return nil, fmt.Errorf("%w: %s", ErrIsolationUnsupported, d.descriptor.ID)
		}
	}

	if err := d.resolveBinary(); err != nil {
		return nil, err
	}

	return d, nil
}

// resolveBinary settles which executable the driver runs.
//
// A vendored provider names its own absolute path, and its existence is NOT
// checked here: on a fresh machine nothing is installed yet, and refusing to
// construct the driver would make Install unreachable through the very object
// that offers it. A missing binary surfaces at Run, as ErrProviderUnavailable.
//
// Everything else is looked up on PATH once, at construction, so a missing CLI
// is reported where the caller is configuring things rather than in the middle
// of a request.
func (d *Driver) resolveBinary() error {
	if d.binary != "" {
		return nil
	}
	if pin, ok := d.provider.(Pinner); ok {
		d.binary = pin.BinaryPath()
		if d.binary == "" {
			return fmt.Errorf("agentic: provider %s vendors a binary but names no path", d.descriptor.ID)
		}
		return nil
	}
	if d.descriptor.Binary == "" {
		return fmt.Errorf("agentic: provider %s names no binary", d.descriptor.ID)
	}
	found, err := exec.LookPath(d.descriptor.Binary)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", ErrProviderUnavailable, d.descriptor.ID, err)
	}
	d.binary = found
	return nil
}

// Ready reports whether a run could actually start: the binary the driver
// would execute exists and can be executed.
//
// A driver constructs successfully without one, because a provider that vendors
// its binary needs Install to be reachable before that binary exists — so
// "configured" and "runnable" are genuinely different states and a caller needs
// to be able to tell them apart. Without this the difference only surfaces as a
// fork/exec failure in the middle of a request.
//
// Mere existence is not enough: a directory with the right name, a zero-byte
// file, or one whose execute bit is stripped all satisfy a stat and none can be
// run.
func (d *Driver) Ready() error {
	info, err := os.Stat(d.binary)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%w: %s is not installed at %s%s",
			ErrProviderUnavailable, d.descriptor.ID, d.binary, d.installHint())
	case err != nil:
		return fmt.Errorf("%w: %s: %w", ErrProviderUnavailable, d.descriptor.ID, err)
	case info.IsDir():
		return fmt.Errorf("%w: %s is a directory, not a binary", ErrProviderUnavailable, d.binary)
	case info.Size() == 0:
		return fmt.Errorf("%w: %s is empty%s", ErrProviderUnavailable, d.binary, d.installHint())
	case !Executable(info):
		return fmt.Errorf("%w: %s is not executable", ErrProviderUnavailable, d.binary)
	}
	return nil
}

// Executable reports whether a stat result describes something that could be
// run: a regular file, not empty, with an execute bit.
//
// Exported so a provider deciding whether its own binary is installed uses the
// same predicate the driver uses to decide whether it is runnable. Two
// definitions differing by a permission bit would let one call a version
// runnable while the other treats it as absent — reinstalling it and failing to
// publish over the directory already there, on every retry.
//
// Any execute bit counts. Which one applies depends on the process's uid and
// groups, which a stat does not answer, so checking only the owner bit would
// reject a binary installed by a package manager and executed by everyone.
func Executable(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() > 0 && info.Mode().Perm()&0o111 != 0
}

// installHint names the way out, when there is one. A provider that vendors its
// binary can fetch it; one that found it on PATH cannot, and saying "install it"
// there would send the caller to a method that does not exist.
func (d *Driver) installHint() string {
	if _, ok := d.provider.(Pinner); ok {
		return "; call Install"
	}
	return ""
}

// Descriptor reports which provider this driver runs.
func (d *Driver) Descriptor() Descriptor { return d.descriptor }

// Binary reports the executable the driver will run.
func (d *Driver) Binary() string { return d.binary }

// Provider returns the underlying Provider, for a caller that needs to
// type-assert a capability this driver has no accessor for — Permitter,
// AgentDefiner, Resumer, TurnLimiter, or one not yet invented.
//
// It is the escape hatch, not a growing list of convenience wrappers: a
// capability worth calling often earns its own accessor, the way Model and
// MaxConcurrentRuns already have. Adding one here per capability would just
// move the type assertion from the caller into this file without removing
// it.
func (d *Driver) Provider() Provider { return d.provider }

// Model reports the model this driver currently runs: the concrete name a
// request that names none would be answered by.
//
// It is the resolved form, so a driver configured with "opus" answers with the
// build that alias currently means. An empty answer means no model has been
// chosen and the CLI's own default applies — which is a real state, and one a
// caller displaying "active model" needs to be able to tell apart from a
// choice.
func (d *Driver) Model() string { return d.ResolveModel(d.model) }

// ResolveModel reports which model a name currently means to this provider.
//
// A provider that does not resolve aliases returns the name unchanged, so a
// caller can display the answer without first asking whether resolution is
// supported — there is nothing here for an absent capability to fail at.
func (d *Driver) ResolveModel(name string) string {
	resolver, ok := d.provider.(ModelResolver)
	if !ok {
		return name
	}
	return resolver.ResolveModel(name)
}

// MaxConcurrentRuns reports how many runs may share this provider's credential
// at a time, or 0 for a provider that names no limit.
//
// Zero means unconstrained rather than "cannot run", so a caller sizing a pool
// can read the answer without first asking whether the capability exists. There
// is nothing here for an absent one to fail at.
//
// The answer is the provider's and does not vary with the credential mode this
// driver was built with. Isolated hands the CLI a token, but a token does not
// always outrank what the CLI finds on disk — a codex profile holding a session
// wins over the injected OPENAI_API_KEY — so a driver reporting "isolated,
// therefore unbounded" would be answering for a configuration it cannot see.
// The limit is what the credential the CLI actually resolves can bear.
func (d *Driver) MaxConcurrentRuns() int {
	limiter, ok := d.provider.(ConcurrencyLimiter)
	if !ok {
		return 0
	}
	return limiter.MaxConcurrentRuns()
}

// DetectableBlocks names the block reasons this provider's dialect can
// recognise, or nil for a provider that recognises none.
//
// Nil means nothing is claimed rather than "never blocked", and a caller reads
// the answer without first asking whether the capability exists — there is
// nothing here for an absent one to fail at, the way there is nothing for
// MaxConcurrentRuns.
//
// A caller building a fallback chain asks this BEFORE it builds one. A provider
// that cannot read a spent allowance will report an exhausted run as an ordinary
// failed turn, and a chain keyed on Result.Blocked will sit there never firing —
// which is discovered, without this, on the night the window runs out.
func (d *Driver) DetectableBlocks() []BlockReason {
	reporter, ok := d.provider.(BlockReporter)
	if !ok {
		return nil
	}
	return reporter.DetectableBlocks()
}

// Run executes one request and returns what the provider made of it.
//
// A non-nil error means the invocation could not be carried out or could not be
// understood. A CLI that ran and reported a failure of its own comes back as a
// Result with IsError set and a nil error: that is a verdict, and discarding it
// as an outage is exactly the confusion this split exists to prevent.
func (d *Driver) Run(ctx context.Context, req Request) (Result, error) {
	events, err := d.Stream(ctx, req)
	if err != nil {
		return Result{}, err
	}

	// The intermediate events are discarded rather than never produced: the
	// same decoder folds them either way, so a caller that wants only the
	// answer and a caller watching the work cannot be told different things
	// about the same run.
	var result Result
	var complete bool
	for event, err := range events {
		if err != nil {
			return Result{}, err
		}
		if event.Kind == EventKindResult {
			result, complete = event.Result, true
		}
	}
	if !complete {
		// Unreachable while Stream keeps its contract of ending in either an
		// error or a terminal event. It is here because the alternative to
		// checking is returning a zero Result as though the run had succeeded
		// silently.
		return Result{}, fmt.Errorf("%w: %s ended without a result", ErrProviderUnavailable, d.descriptor.ID)
	}
	return result, nil
}

// prepare settles the request against the driver's own configuration and
// refuses what the provider cannot honour, before any process is started.
//
// Both Run and Stream go through it, so the two dialects cannot drift on which
// requests are acceptable or on what a model name means.
func (d *Driver) prepare(req Request) (Request, error) {
	// Checked here rather than left to the provider, because the failure of
	// dropping the field is silent: a fresh session answers perfectly well, and
	// nothing in the reply says the history was never read.
	if req.SessionID != "" {
		if _, ok := d.provider.(Resumer); !ok {
			return req, fmt.Errorf("%w: %s", ErrResumeUnsupported, d.descriptor.ID)
		}
	}

	// Same reasoning, one step worse: a run whose roster was dropped answers
	// the prompt itself, competently, with none of the context the delegation
	// existed to supply.
	if len(req.Agents) > 0 {
		if _, ok := d.provider.(AgentDefiner); !ok {
			return req, fmt.Errorf("%w: %s", ErrAgentsUnsupported, d.descriptor.ID)
		}
	}

	// A dropped restriction fails in the dangerous direction: the run proceeds
	// with the CLI's own defaults, which are wider than what was asked for.
	if len(req.AllowedTools) > 0 || req.PermissionMode != "" {
		if _, ok := d.provider.(Permitter); !ok {
			return req, fmt.Errorf("%w: %s", ErrPermissionsUnsupported, d.descriptor.ID)
		}
	}

	// Same direction of failure as AllowedTools: a dropped exclusion list
	// widens what the run may do rather than narrowing it.
	if len(req.DisallowedTools) > 0 {
		if _, ok := d.provider.(Disallower); !ok {
			return req, fmt.Errorf("%w: %s", ErrDisallowUnsupported, d.descriptor.ID)
		}
	}

	// A dropped system prompt leaves a run that answers without the
	// instructions it was given.
	if req.SystemPrompt != "" {
		if _, ok := d.provider.(SystemPrompter); !ok {
			return req, fmt.Errorf("%w: %s", ErrSystemPromptUnsupported, d.descriptor.ID)
		}
	}

	// A dropped server leaves a run that answers without the tools it was given.
	if len(req.MCPServers) > 0 {
		if _, ok := d.provider.(MCPConfigurer); !ok {
			return req, fmt.Errorf("%w: %s", ErrMCPUnsupported, d.descriptor.ID)
		}
	}

	// Same direction of failure, in cost rather than authority: a CLI with no
	// bound runs the loop as long as it likes while the caller believes it
	// capped one.
	if req.MaxTurns > 0 {
		if _, ok := d.provider.(TurnLimiter); !ok {
			return req, fmt.Errorf("%w: %s", ErrTurnLimitUnsupported, d.descriptor.ID)
		}
	}

	// A dropped schema fails the way a dropped roster does: the run answers
	// well and in the wrong shape, and the caller finds out where it tries to
	// unmarshal prose.
	//
	// The test is whether a schema was SET, not whether it holds anything. A
	// caller whose schema-building step produced nothing has still asked to be
	// answered in a shape, and measuring the length instead would let the empty
	// case slip past this gate, past the provider and past both decoders, to
	// arrive as a clean unconstrained success — which is the exact silent drop
	// the gate exists to prevent, reached through the gate itself.
	if req.Schema != nil {
		if _, ok := d.provider.(SchemaConstrainer); !ok {
			return req, fmt.Errorf("%w: %s", ErrSchemaUnsupported, d.descriptor.ID)
		}
		if err := checkSchema(req.Schema); err != nil {
			return req, err
		}
	}

	// The model is settled before the provider sees the request, so Command is
	// handed a name the CLI accepts rather than each provider having to
	// remember to resolve one.
	if req.Model == "" {
		req.Model = d.model
	}
	req.Model = d.ResolveModel(req.Model)

	return req, nil
}

// checkSchema refuses a document that cannot be a JSON Schema.
//
// Checked once, here, so the two CLIs answer the same way to the same mistake.
// Left to them it is a usage error on one and a rejected turn on the other, and
// only one of those is an outage.
//
// It stops at the shape a schema has to have, and a JSON Schema is an object.
// The one this rules out that looks harmless is the literal null, which is what
// marshalling a nil value produces — so a caller whose schema came from an
// unset pointer would otherwise constrain a run to nothing and be told the run
// failed to answer in a shape it never described. Whether a well-formed OBJECT
// is a usable schema stays the vendor's judgement, because a second opinion
// here could only disagree with the CLI that has to honour it.
func checkSchema(schema json.RawMessage) error {
	if !json.Valid(schema) {
		return fmt.Errorf("%w: the schema is not valid JSON", ErrInvalidRequest)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(schema, &object); err != nil || object == nil {
		return fmt.Errorf("%w: the schema is not a JSON object", ErrInvalidRequest)
	}
	return nil
}

// invocation asks the provider for the command, and puts the provider's
// isolation arguments ahead of it when the credentials are isolated.
func (d *Driver) invocation(req Request) (Request, Invocation, error) {
	req, err := d.prepare(req)
	if err != nil {
		return req, Invocation{}, err
	}

	inv, err := d.provider.StreamCommand(req)
	if err != nil {
		return req, Invocation{}, err
	}
	if d.creds.isolated {
		// New refuses isolated credentials for a provider that is no Isolator.
		inv.Args = slices.Concat(d.provider.(Isolator).IsolationArgs(), inv.Args)
	}
	return req, inv, nil
}

// command builds the child process. This is the only place in the library an
// *exec.Cmd is constructed.
func (d *Driver) command(ctx context.Context, inv Invocation, env []string, workDir string) *exec.Cmd {
	// The binary is an absolute path, resolved once at New. No PATH lookup is
	// left to win.
	//
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.CommandContext(ctx, d.binary, inv.Args...) // #nosec G204 -- d.binary is resolved at construction and args come from the provider's own Command
	cmd.Env = env

	// A reader rather than a file, so exec copies it through a pipe on a
	// goroutine of its own. A child that exits or is killed without reading
	// it closes the pipe, and the failed write is not reported. A descendant
	// that inherited stdin and outlives the child keeps the copy blocked on a
	// full pipe; WaitDelay below is what bounds that, the same way it bounds
	// stdout.
	if inv.Stdin != nil {
		cmd.Stdin = bytes.NewReader(inv.Stdin)
	}

	cmd.Dir = workDir
	if cmd.Dir == "" {
		cmd.Dir = d.workDir
	}

	// These CLIs are Node programs that spawn children, and exec.CommandContext
	// signals only the process it started — so a timeout would leave the
	// children running, and in a long-lived caller they accumulate for as long
	// as it is up.
	killWholeGroup(cmd)
	cmd.WaitDelay = killGrace

	return cmd
}

// suffix renders captured stderr for an error message, redacted and bounded.
func (d *Driver) suffix(stderr []byte, req Request) string {
	// The driver's own token and the request's MCP secrets are passed as known
	// material, removed by exact match even in a format no pattern in redact.go
	// anticipates. One shorter than minRedactableSecret bytes is removed only
	// where it stands as a whole word.
	s := detail(stderr, append(mcpSecrets(req.MCPServers), d.creds.token)...)
	if s == "" {
		return ""
	}
	return ": " + s
}

// mcpSecrets lists every Env and Headers value of servers.
func mcpSecrets(servers map[string]MCPServer) []string {
	var secrets []string
	for _, s := range servers {
		secrets = slices.AppendSeq(secrets, maps.Values(s.Env))
		secrets = slices.AppendSeq(secrets, maps.Values(s.Headers))
	}
	return secrets
}
