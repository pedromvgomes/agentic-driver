//go:build unix

package agentictest

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
)

// Reply is one scripted answer of a StandIn.
type Reply struct {
	// Text is the answer in prose.
	Text string
	// Structured is the answer to a run that carries a Schema. A run with a
	// Schema whose reply has none comes back with IsError set.
	Structured json.RawMessage
}

// StandIn is a scripted agentic.Provider that keeps its sessions on disk, so
// code that drives claudecode through an agentic.Driver can be tested without
// it. It accepts every Request field claudecode accepts; apart from SessionID
// and Schema, none of them changes the answer.
//
// A session is the file <store>/<id>.jsonl, holding each run's prompt and reply
// as one JSON line each.
type StandIn struct {
	store string
	path  string

	mu      sync.Mutex
	replies []Reply
}

// NewStandIn returns a StandIn that answers runs with replies, in order, and
// keeps its sessions under store.
func NewStandIn(t testing.TB, store string, replies ...Reply) *StandIn {
	t.Helper()

	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatalf("create the session store: %v", err)
	}
	path := filepath.Join(t.TempDir(), "stand-in-agent")
	// The child records its stdin in the session file and echoes it as the
	// event stream.
	// #nosec G306 -- a script that must be executable; owner-only, in a test temp dir
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec tee -a \"$1\"\n"), 0o700); err != nil {
		t.Fatalf("write the stand-in agent: %v", err)
	}
	return &StandIn{store: store, path: path, replies: replies}
}

// standInLine is one line of a session file and of the event stream. A prompt
// line has no SessionID; a reply line has one.
type standInLine struct {
	Prompt     string          `json:"prompt,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	Text       string          `json:"text,omitempty"`
	Structured json.RawMessage `json:"structured,omitempty"`
}

// Descriptor names the generated executable as the binary.
func (s *StandIn) Descriptor() agentic.Descriptor {
	return agentic.Descriptor{ID: "stand-in", DisplayName: "Stand-in", Binary: s.path}
}

// StreamCommand takes the next reply. It returns ErrProviderUnavailable when
// req resumes a session the store does not hold, or when no reply is left.
func (s *StandIn) StreamCommand(req agentic.Request) (agentic.Invocation, error) {
	id := req.SessionID
	if id == "" {
		id = rand.Text()
	}
	session := filepath.Join(s.store, id+".jsonl")
	if req.SessionID != "" {
		if _, err := os.Stat(session); err != nil {
			return agentic.Invocation{}, fmt.Errorf("%w: resume %s: %w", agentic.ErrProviderUnavailable, id, err)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.replies) == 0 {
		return agentic.Invocation{}, fmt.Errorf("%w: the stand-in has no reply left", agentic.ErrProviderUnavailable)
	}

	var stdin []byte
	for _, line := range []standInLine{
		{Prompt: req.Prompt},
		{SessionID: id, Text: s.replies[0].Text, Structured: s.replies[0].Structured},
	} {
		encoded, err := json.Marshal(line)
		if err != nil {
			return agentic.Invocation{}, fmt.Errorf("%w: encode the reply: %w", agentic.ErrProviderUnavailable, err)
		}
		stdin = append(append(stdin, encoded...), '\n')
	}
	s.replies = s.replies[1:]
	return agentic.Invocation{Args: []string{session}, Stdin: stdin}, nil
}

// NewDecoder reads the reply line of one run.
func (s *StandIn) NewDecoder(req agentic.Request) agentic.Decoder {
	return &standInDecoder{constrained: req.Schema != nil}
}

type standInDecoder struct {
	constrained bool
	result      agentic.Result
}

func (d *standInDecoder) Decode(line []byte) (agentic.Event, error) {
	var l standInLine
	if err := json.Unmarshal(line, &l); err != nil {
		return agentic.Event{}, err
	}
	if l.SessionID == "" {
		return agentic.Event{}, nil
	}
	d.result = agentic.Result{
		SessionID:  l.SessionID,
		Text:       l.Text,
		Structured: l.Structured,
		IsError:    d.constrained && l.Structured == nil,
	}
	return agentic.Event{Kind: agentic.EventKindText, Text: l.Text, Raw: line}, nil
}

func (d *standInDecoder) Result() (agentic.Result, bool) {
	return d.result, d.result.SessionID != ""
}

// DenyEnv names nothing: no variable redirects the stand-in.
func (s *StandIn) DenyEnv() []string { return nil }

// AuthEnv carries nothing: the stand-in needs no credential.
func (s *StandIn) AuthEnv(string) map[string]string { return nil }

// ResumeArgs adds nothing: StreamCommand reads the session id itself.
func (s *StandIn) ResumeArgs(string) []string { return nil }

// AgentArgs accepts any roster and adds nothing.
func (s *StandIn) AgentArgs(map[string]agentic.Agent) ([]string, error) { return nil, nil }

// PermissionArgs accepts any permissions and adds nothing.
func (s *StandIn) PermissionArgs(string, []string) ([]string, error) { return nil, nil }

// DisallowArgs accepts any deny-list and adds nothing.
func (s *StandIn) DisallowArgs([]string) ([]string, error) { return nil, nil }

// SystemPromptArgs adds nothing.
func (s *StandIn) SystemPromptArgs(string) []string { return nil }

// MCPArgs accepts any servers and adds nothing.
func (s *StandIn) MCPArgs(map[string]agentic.MCPServer) ([]string, map[string]string, error) {
	return nil, nil, nil
}

// TurnLimitArgs accepts any bound and adds nothing.
func (s *StandIn) TurnLimitArgs(int) ([]string, error) { return nil, nil }

// SchemaArgs accepts any schema and adds nothing.
func (s *StandIn) SchemaArgs(json.RawMessage) ([]string, error) { return nil, nil }

var (
	_ agentic.Provider          = (*StandIn)(nil)
	_ agentic.Isolator          = (*StandIn)(nil)
	_ agentic.Resumer           = (*StandIn)(nil)
	_ agentic.AgentDefiner      = (*StandIn)(nil)
	_ agentic.Permitter         = (*StandIn)(nil)
	_ agentic.Disallower        = (*StandIn)(nil)
	_ agentic.SystemPrompter    = (*StandIn)(nil)
	_ agentic.MCPConfigurer     = (*StandIn)(nil)
	_ agentic.TurnLimiter       = (*StandIn)(nil)
	_ agentic.SchemaConstrainer = (*StandIn)(nil)
)
