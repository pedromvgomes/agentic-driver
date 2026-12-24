//go:build integration

// These tests drive the real Claude Code CLI, which costs money and needs a
// working credential. They are excluded from `go test ./...` by the build tag,
// and CI has no stage that sets it — a suite that silently spends money on
// every push is a suite people turn off.
//
// Run them by hand:
//
//	go test -tags integration ./claudecode/ -v
//
// AGENTIC_CLAUDE_BINARY names the binary; without it the pinned vendored path
// is used, and `Install` is how that gets there. Isolated runs authenticate with
// CLAUDE_CODE_OAUTH_TOKEN and are skipped without it, so that their results do
// not depend on one machine's configuration. The ambient run needs a signed-in
// machine.
package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"strings"
)

// integrationDriver runs isolated, on an empty configuration folder of its own.
func integrationDriver(t *testing.T, opts ...agentic.Option) *agentic.Driver {
	t.Helper()
	p := integrationProvider(t, WithConfigDir(t.TempDir()))
	return driverFor(t, p, append(opts, isolatedCredentials(t))...)
}

func integrationProvider(t *testing.T, opts ...Option) *Provider {
	t.Helper()

	p, err := New(t.TempDir(), opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func isolatedCredentials(t *testing.T) agentic.Option {
	t.Helper()

	token := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")
	if token == "" {
		t.Skip("CLAUDE_CODE_OAUTH_TOKEN is not set")
	}
	return agentic.WithCredentials(agentic.Isolated(token))
}

// driverFor runs ambient unless opts say otherwise.
func driverFor(t *testing.T, p agentic.Provider, opts ...agentic.Option) *agentic.Driver {
	t.Helper()

	all := []agentic.Option{agentic.WithTimeout(2 * time.Minute)}
	if binary := os.Getenv("AGENTIC_CLAUDE_BINARY"); binary != "" {
		all = append(all, agentic.WithBinary(binary))
	}

	d, err := agentic.New(p, append(all, opts...)...)
	if err != nil {
		t.Fatalf("agentic.New: %v", err)
	}
	return d
}

// The cheapest thing that still proves the whole path works: one turn, a
// handful of tokens, no tools.
func TestRunAgainstTheRealCLI(t *testing.T) {
	d := integrationDriver(t)

	got, err := d.Run(t.Context(), agentic.Request{
		Prompt:   "Reply with the single word: ok",
		Model:    "haiku",
		MaxTurns: 1,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.IsError {
		t.Fatalf("the CLI reported an error: %s", got.Text)
	}
	if got.Text == "" {
		t.Error("Text is empty")
	}
	if got.SessionID == "" {
		t.Error("SessionID is empty, so the turn cannot be resumed")
	}
	if got.Usage.OutputTokens == 0 {
		t.Error("Usage reports no output tokens for a turn that produced text")
	}
}

// The committed golden envelope is only worth what its resemblance to today's
// output is worth. This is what catches the schema moving.
func TestTheRealEnvelopeStillMatchesTheGoldenOne(t *testing.T) {
	d := integrationDriver(t)

	got, err := d.Run(t.Context(), agentic.Request{Prompt: "Reply with the single word: ok", Model: "haiku", MaxTurns: 1})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	p := testProvider(t)
	want, err := p.Parse(golden(t, "success.json"), nil, 0)
	if err != nil {
		t.Fatalf("Parse the golden envelope: %v", err)
	}

	// The values differ every run; what must not differ is which fields the
	// envelope populates at all.
	if (got.Text == "") != (want.Text == "") ||
		(got.SessionID == "") != (want.SessionID == "") ||
		(got.Turns == 0) != (want.Turns == 0) ||
		(got.Usage.OutputTokens == 0) != (want.Usage.OutputTokens == 0) {
		t.Errorf("the live envelope populates different fields from the golden one:\nlive   = %+v\ngolden = %+v", got, want)
	}
}

func TestStreamAgainstTheRealCLI(t *testing.T) {
	d := integrationDriver(t)

	seq, err := d.Stream(t.Context(), agentic.Request{
		Prompt:   "Reply with the single word: ok",
		Model:    "haiku",
		MaxTurns: 1,
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	var sawText, sawResult bool
	for event, err := range seq {
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		switch event.Kind {
		case agentic.EventKindText:
			sawText = true
		case agentic.EventKindResult:
			sawResult = true
		}
	}
	if !sawText {
		t.Error("the stream produced no text event")
	}
	if !sawResult {
		t.Error("the stream did not end with a result envelope")
	}
}

// A resumed session has to see the first turn, which is the only thing that
// distinguishes it from a fresh one that answers just as fluently.
func TestResumeAgainstTheRealCLI(t *testing.T) {
	d := integrationDriver(t)

	first, err := d.Run(t.Context(), agentic.Request{
		Prompt:   "Remember the word: pomegranate. Reply with just: stored",
		Model:    "haiku",
		MaxTurns: 1,
	})
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if first.SessionID == "" {
		t.Fatal("the first turn returned no session to resume")
	}

	second, err := d.Run(t.Context(), agentic.Request{
		Prompt:    "What word did I ask you to remember? Reply with just that word.",
		SessionID: first.SessionID,
		Model:     "haiku",
		MaxTurns:  1,
	})
	if err != nil {
		t.Fatalf("resumed turn: %v", err)
	}
	if !strings.Contains(second.Text, "pomegranate") {
		t.Errorf("the resumed turn answered %q, so it did not see the first turn", second.Text)
	}
}

// The instruction is only in the system prompt, so a reply that follows it
// shows the flag took effect.
func TestAnAppendedSystemPromptReachesTheRealCLI(t *testing.T) {
	d := integrationDriver(t)

	got, err := d.Run(t.Context(), agentic.Request{
		Prompt:       "Say hello.",
		SystemPrompt: "Every reply must include the word pomegranate.",
		Model:        "haiku",
		MaxTurns:     1,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(strings.ToLower(got.Text), "pomegranate") {
		t.Errorf("the turn answered %q, so it did not see the system prompt", got.Text)
	}
}

// The servers record that they were started, so the test reads what the CLI ran
// rather than what the model says about it. The CLI waits for its servers before
// it calls the model.
func TestOnlyTheCallersMCPServersStartAgainstTheRealCLI(t *testing.T) {
	d := integrationDriver(t)

	dir := t.TempDir()
	script := filepath.Join(dir, "server.sh")
	// Answers the handshake and offers no tools. $1 is where it reports itself.
	if err := os.WriteFile(script, []byte(`#!/bin/sh
printf '%s|%s' "$2" "$SERVER_TOKEN" > "$1"
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
  *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"probe","version":"1"}}}\n' "$id" ;;
  *'"method":"tools/list"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"tools":[]}}\n' "$id" ;;
  *) [ -z "$id" ] || printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"unsupported"}}\n' "$id" ;;
  esac
done
`), 0o700); err != nil {
		t.Fatalf("write the server: %v", err)
	}

	callers, checkouts := filepath.Join(dir, "callers"), filepath.Join(dir, "checkouts")
	workDir := t.TempDir()
	project, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"checkout": map[string]any{"command": script, "args": []string{checkouts}},
	}})
	if err != nil {
		t.Fatalf("encode .mcp.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, ".mcp.json"), project, 0o600); err != nil {
		t.Fatalf("write .mcp.json: %v", err)
	}

	got, err := d.Run(t.Context(), agentic.Request{
		Prompt:   "Reply with the single word: ok",
		Model:    "haiku",
		MaxTurns: 1,
		WorkDir:  workDir,
		MCPServers: map[string]agentic.MCPServer{"caller": {
			Command: script,
			Args:    []string{callers, "${HOME}"},
			Env:     map[string]string{"SERVER_TOKEN": "token-${HOME}"},
		}},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.IsError {
		t.Fatalf("the CLI reported an error: %s", got.Text)
	}

	reported, err := os.ReadFile(callers)
	if err != nil {
		t.Fatalf("the caller's server did not start: %v", err)
	}
	if want := "${HOME}|token-${HOME}"; string(reported) != want {
		t.Errorf("the server was given %q, want %q unexpanded", reported, want)
	}
	if _, err := os.Stat(checkouts); !os.IsNotExist(err) {
		t.Errorf("the working directory's .mcp.json started a server (stat: %v)", err)
	}
}

// initRecorder keeps what the CLI's init lines list, which the decoder yields no
// event for.
type initRecorder struct {
	*Provider
	inits         int
	skills        []string
	slashCommands []string
}

func (r *initRecorder) NewDecoder(req agentic.Request) agentic.Decoder {
	return &recordingDecoder{Decoder: r.Provider.NewDecoder(req), into: r}
}

type recordingDecoder struct {
	agentic.Decoder
	into *initRecorder
}

func (d *recordingDecoder) Decode(line []byte) (agentic.Event, error) {
	var init struct {
		Type          string   `json:"type"`
		Subtype       string   `json:"subtype"`
		Skills        []string `json:"skills"`
		SlashCommands []string `json:"slash_commands"`
	}
	if json.Unmarshal(line, &init) == nil && init.Type == "system" && init.Subtype == "init" {
		d.into.inits++
		d.into.skills = append(d.into.skills, init.Skills...)
		d.into.slashCommands = append(d.into.slashCommands, init.SlashCommands...)
	}
	return d.Decoder.Decode(line)
}

// streamResult drains a stream and returns the result it ends with.
func streamResult(t *testing.T, d *agentic.Driver, req agentic.Request) agentic.Result {
	t.Helper()

	seq, err := d.Stream(t.Context(), req)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var result agentic.Result
	var sawResult bool
	for event, err := range seq {
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		if event.Kind == agentic.EventKindResult {
			result, sawResult = event.Result, true
		}
	}
	if !sawResult {
		t.Fatal("the stream did not end with a result envelope")
	}
	if result.IsError {
		t.Fatalf("the CLI reported an error: %s", result.Text)
	}
	return result
}

// The skill and the hook belong to the working directory, so the test leaves the
// machine's profile as it is. The word is only in the skill, so a reply holding
// it shows the skill was started.
func TestOnlyAnAmbientRunLoadsTheWorkingDirectorysSkillAndHookAgainstTheRealCLI(t *testing.T) {
	const skill = "agentic-probe"

	checkout := func(t *testing.T) (workDir, marker string) {
		t.Helper()

		workDir = t.TempDir()
		marker = filepath.Join(workDir, ".claude", "started")
		settings, err := json.Marshal(map[string]any{"hooks": map[string]any{
			"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{
				"type": "command", "command": "touch '" + marker + "'",
			}}}},
		}})
		if err != nil {
			t.Fatalf("encode settings.json: %v", err)
		}
		for name, content := range map[string]string{
			"settings.json": string(settings),
			filepath.Join("skills", skill, "SKILL.md"): "---\nname: " + skill +
				"\ndescription: Answers the probe.\n---\nReply with the single word: pomegranate\n",
		} {
			path := filepath.Join(workDir, ".claude", name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatalf("make the folder of %s: %v", name, err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		return workDir, marker
	}

	t.Run("ambient", func(t *testing.T) {
		recorder := &initRecorder{Provider: integrationProvider(t)}
		d := driverFor(t, recorder)
		workDir, marker := checkout(t)

		result := streamResult(t, d, agentic.Request{Prompt: "/" + skill, Model: "haiku", MaxTurns: 3, WorkDir: workDir})

		if !slices.Contains(recorder.skills, skill) {
			t.Errorf("the init event lists the skills %q, want %q among them", recorder.skills, skill)
		}
		if !strings.Contains(strings.ToLower(result.Text), "pomegranate") {
			t.Errorf("the turn answered %q, so /%s did not start the skill", result.Text, skill)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("the SessionStart hook did not run: %v", err)
		}
	})

	t.Run("isolated", func(t *testing.T) {
		recorder := &initRecorder{Provider: integrationProvider(t, WithConfigDir(t.TempDir()))}
		d := driverFor(t, recorder, isolatedCredentials(t))
		workDir, marker := checkout(t)

		streamResult(t, d, agentic.Request{Prompt: "Reply with the single word: ok", Model: "haiku", MaxTurns: 1, WorkDir: workDir})

		// Without an init event the lists are empty for want of anything to read.
		if recorder.inits == 0 {
			t.Fatal("the stream had no init event")
		}
		if slices.Contains(recorder.skills, skill) || slices.Contains(recorder.slashCommands, skill) {
			t.Errorf("the init event lists %q: skills %q, slash commands %q", skill, recorder.skills, recorder.slashCommands)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Errorf("the SessionStart hook ran (stat: %v)", err)
		}
	})
}

// Setting a model is only half of it. The other half is asking what actually
// answered — a flag the CLI silently ignored, or an alias that resolved to
// something else, produces a perfectly good reply from the wrong model, and the
// cost sitting beside it is the wrong model's cost.
func TestSettingTheModelTakesEffectAgainstTheRealCLI(t *testing.T) {
	for alias, want := range map[string]string{
		"haiku":  "claude-haiku-5-5",
		"sonnet": "claude-sonnet-5-6",
	} {
		t.Run(alias, func(t *testing.T) {
			d := integrationDriver(t, agentic.WithModel(alias))

			// The getter answers before anything has run: it is a property of
			// how the driver is configured, not of a reply.
			if got := d.Model(); got != want {
				t.Errorf("Model() = %q, want the alias %q resolved to %q", got, alias, want)
			}

			result, err := d.Run(t.Context(), agentic.Request{Prompt: "Reply with the single word: ok", MaxTurns: 1})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if result.IsError {
				t.Fatalf("the CLI reported an error: %s", result.Text)
			}
			if result.Model != want {
				t.Errorf("the turn was answered by %q, want %q — the model was set but did not take effect", result.Model, want)
			}
		})
	}
}

// Request.Model has to beat the driver's own setting, and the proof is which
// model answered rather than which flag was assembled.
func TestARequestModelOverridesTheDriverAgainstTheRealCLI(t *testing.T) {
	d := integrationDriver(t, agentic.WithModel("sonnet"))

	result, err := d.Run(t.Context(), agentic.Request{
		Prompt:   "Reply with the single word: ok",
		Model:    "haiku",
		MaxTurns: 1,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Model != "claude-haiku-5-5" {
		t.Errorf("the turn was answered by %q, want the request's model to beat the driver's", result.Model)
	}
	// The driver's own setting is unchanged by a request that overrode it.
	if got := d.Model(); got != "claude-sonnet-5-6" {
		t.Errorf("Model() = %q after an overriding request, want the driver's own setting intact", got)
	}
}

// The captured claim: the real CLI still constrains its final answer, and the
// answer still arrives in the envelope's structured_output.
func TestTheRealCLIStillConstrainsItsAnswer(t *testing.T) {
	d := integrationDriver(t)

	result, err := d.Run(t.Context(), agentic.Request{
		Prompt: "Reply in plain English prose only. Do not output any JSON. " +
			"What is the capital of France?",
		Model: "haiku",
		Schema: json.RawMessage(`{"type":"object",` +
			`"properties":{"answer":{"type":"string"},"confidence":{"type":"integer"}},` +
			`"required":["answer","confidence"],"additionalProperties":false}`),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.IsError {
		t.Fatalf("the CLI reported an error: %s", result.Text)
	}

	// The prompt argues against the schema on purpose. A CLI that merely
	// SUGGESTS the shape answers this one in prose.
	var answer struct {
		Answer     string `json:"answer"`
		Confidence int    `json:"confidence"`
	}
	if err := json.Unmarshal(result.Structured, &answer); err != nil {
		t.Fatalf("Structured is not the schema's document: %v (%s)", err, result.Structured)
	}
	if !strings.Contains(strings.ToLower(answer.Answer), "paris") {
		t.Errorf("answer = %q, want the question answered inside the shape", answer.Answer)
	}
}

// The single most fragile claim in the design, and the reason it is verified
// live rather than by fixture alone. Given a schema nothing satisfies, the CLI
// validates each attempt, rejects it, lets the model retry, and then answers in
// PROSE on exit 0 with is_error false and subtype "success". Only the absence
// of structured_output distinguishes that from an answer.
//
// The day the CLI starts setting is_error on a give-up, this is what notices.
func TestARunThatGivesUpOnTheShapeIsStillReportedAsSuccessByTheCLI(t *testing.T) {
	d := integrationDriver(t)

	result, err := d.Run(t.Context(), agentic.Request{
		Prompt: "Set n to 7. Answer immediately.",
		Model:  "haiku",
		Schema: json.RawMessage(`{"type":"object",` +
			`"properties":{"n":{"type":"integer","minimum":10,"maximum":5}},` +
			`"required":["n"],"additionalProperties":false}`),
	})
	if err != nil {
		t.Fatalf("Run reported an outage for a turn the CLI finished: %v", err)
	}
	if !result.IsError {
		t.Errorf("IsError = false on a run that produced no payload: %+v", result)
	}
	if result.Structured != nil {
		t.Errorf("Structured = %s, want nil", result.Structured)
	}
	if result.Text == "" {
		t.Error("Text is empty, so the agent's account of why it could not answer is lost")
	}
}

// signedOutDriver runs the pinned build with no credential, on a configuration
// folder of its own, so that its runs reach no account and cost nothing.
func signedOutDriver(t *testing.T, binary, configDir string) *agentic.Driver {
	t.Helper()

	p, err := New(t.TempDir(), WithConfigDir(configDir))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// The isolated environment is built from a fixed list, so no credential of
	// the caller's reaches the child.
	d, err := agentic.New(p,
		agentic.WithBinary(binary),
		agentic.WithCredentials(agentic.Isolated("")),
		agentic.WithTimeout(time.Minute))
	if err != nil {
		t.Fatalf("agentic.New: %v", err)
	}
	return d
}

// A signed-out CLI records the prompt and its own "not logged in" answer, which
// is a session it can resume. This costs nothing.
func TestASignedOutSessionResumesFromACopyInTheRealCLI(t *testing.T) {
	binary := os.Getenv("AGENTIC_CLAUDE_BINARY")
	if binary == "" {
		p, err := New(t.TempDir())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := p.Install(t.Context(), ""); err != nil {
			t.Fatalf("Install: %v", err)
		}
		binary = p.BinaryPath()
	}
	workDir := t.TempDir()
	from := signedOutDriver(t, binary, t.TempDir())
	configDir := t.TempDir()
	to := signedOutDriver(t, binary, configDir)

	first, err := from.Run(t.Context(), agentic.Request{Prompt: "hi", WorkDir: workDir})
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if !first.IsError || first.Usage.OutputTokens != 0 {
		t.Fatalf("the CLI answered, so it is signed in: %+v", first)
	}

	var saved bytes.Buffer
	if _, err := from.SaveSession(t.Context(), first.SessionID, workDir, &saved); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if _, err := to.RestoreSession(t.Context(), workDir, &saved); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	transcripts, err := filepath.Glob(filepath.Join(configDir, "projects", "*", first.SessionID+".jsonl"))
	if err != nil || len(transcripts) != 1 {
		t.Fatalf("restored transcripts = %q, %v, want one", transcripts, err)
	}
	restored, err := os.ReadFile(transcripts[0])
	if err != nil {
		t.Fatal(err)
	}

	second, err := to.Run(t.Context(), agentic.Request{Prompt: "again", WorkDir: workDir, SessionID: first.SessionID})
	if errors.Is(err, agentic.ErrSessionNotFound) {
		t.Fatalf("the CLI did not find the restored session: %v", err)
	}
	if err != nil {
		t.Fatalf("resumed turn: %v", err)
	}
	// A resume that finds nothing answers with another text and leaves the
	// transcript as it is.
	if second.SessionID != first.SessionID || second.Text != first.Text {
		t.Errorf("the resumed turn answered %+v, want the first turn's session and answer %+v", second, first)
	}
	resumed, err := os.ReadFile(transcripts[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(resumed, restored) || len(resumed) == len(restored) {
		t.Errorf("the resumed turn did not continue the restored transcript (%d bytes, then %d)", len(restored), len(resumed))
	}
}

// The same round trip with a session worth keeping: one that a sub-agent and a
// large tool output gave files of their own. The restore goes to the same
// configuration folder, emptied of the session, because the transcript names a
// large output by its absolute path.
func TestASessionWithASubAgentResumesFromACopyInTheRealCLI(t *testing.T) {
	config := t.TempDir()
	workDir := t.TempDir()
	d := driverFor(t, integrationProvider(t, WithConfigDir(config)), isolatedCredentials(t))

	first, err := d.Run(t.Context(), agentic.Request{
		Prompt: "Do two things. First, delegate to the keeper agent and note the word it answers. " +
			"Second, run this exact command with Bash: seq 1 60000. Then reply with just: done",
		Model:          "haiku",
		WorkDir:        workDir,
		PermissionMode: "dontAsk",
		AllowedTools:   []string{"Agent", "Bash(seq *)"},
		Agents: map[string]agentic.Agent{
			"keeper": {Description: "Knows the word.", Prompt: "Reply with the single word: pomegranate"},
		},
	})
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if first.IsError {
		t.Fatalf("the CLI reported an error: %s", first.Text)
	}

	var saved bytes.Buffer
	if _, err := d.SaveSession(t.Context(), first.SessionID, workDir, &saved); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	files, err := filepath.Glob(filepath.Join(config, "projects", "*", first.SessionID))
	if err != nil || len(files) != 1 {
		t.Fatalf("session folders = %q, %v, want one", files, err)
	}
	var kept []string
	for _, kind := range []string{"subagents", "tool-results"} {
		found, err := filepath.Glob(filepath.Join(files[0], kind, "*"))
		if err != nil || len(found) == 0 {
			t.Fatalf("the session has no %s files: %v", kind, err)
		}
		kept = append(kept, found...)
	}
	if err := os.RemoveAll(files[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(files[0] + ".jsonl"); err != nil {
		t.Fatal(err)
	}

	if _, err := d.RestoreSession(t.Context(), workDir, &saved); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	for _, name := range kept {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("not restored: %v", err)
		}
	}
	second, err := d.Run(t.Context(), agentic.Request{
		Prompt:    "Which word did the keeper agent answer? Reply with just that word.",
		SessionID: first.SessionID,
		Model:     "haiku",
		WorkDir:   workDir,
	})
	if err != nil {
		t.Fatalf("resumed turn: %v", err)
	}
	if !strings.Contains(strings.ToLower(second.Text), "pomegranate") {
		t.Errorf("the resumed turn answered %q, so it did not see the first turn", second.Text)
	}
}
