//go:build unix

package agentictest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
)

func standInDriver(t *testing.T, s *StandIn) *agentic.Driver {
	t.Helper()
	d, err := agentic.New(s, agentic.WithCredentials(agentic.Isolated("token")))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d
}

func TestStandInRepliesInOrderAndKeepsTheSession(t *testing.T) {
	store := t.TempDir()
	d := standInDriver(t, NewStandIn(t, store,
		Reply{Structured: json.RawMessage("{\n  \"ok\": true\n}")},
		Reply{Text: "second"},
	))

	first, err := d.Run(context.Background(), agentic.Request{
		Prompt:          "one",
		SystemPrompt:    "system",
		MaxTurns:        1,
		Agents:          map[string]agentic.Agent{"a": {Description: "d", Prompt: "p"}},
		AllowedTools:    []string{"Read"},
		PermissionMode:  "plan",
		DisallowedTools: []string{"Bash"},
		MCPServers:      map[string]agentic.MCPServer{"m": {Command: "true"}},
		Schema:          json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if string(first.Structured) != `{"ok":true}` || first.IsError {
		t.Errorf("first run = %+v, want the structured reply", first)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(first.SessionID) {
		t.Errorf("SessionID = %q, want a plain name", first.SessionID)
	}

	second, err := d.Run(context.Background(), agentic.Request{Prompt: "two", SessionID: first.SessionID})
	if err != nil {
		t.Fatalf("resumed run: %v", err)
	}
	if second.Text != "second" || second.SessionID != first.SessionID {
		t.Errorf("resumed run = %+v, want the second reply on session %s", second, first.SessionID)
	}

	raw, err := os.ReadFile(filepath.Join(store, first.SessionID+".jsonl"))
	if err != nil {
		t.Fatalf("read the session: %v", err)
	}
	if got := strings.Count(string(raw), "\n"); got != 4 || !strings.Contains(string(raw), `"prompt":"two"`) {
		t.Errorf("session = %q, want both runs' prompts and replies", raw)
	}

	if _, err := d.Run(context.Background(), agentic.Request{Prompt: "three"}); !errors.Is(err, agentic.ErrProviderUnavailable) {
		t.Errorf("run past the last reply: %v, want ErrProviderUnavailable", err)
	}
}

func TestStandInTextReplyToASchemaIsAnError(t *testing.T) {
	d := standInDriver(t, NewStandIn(t, t.TempDir(), Reply{Text: "cannot"}))

	got, err := d.Run(context.Background(), agentic.Request{Prompt: "one", Schema: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !got.IsError || got.Text != "cannot" {
		t.Errorf("Run = %+v, want IsError with the text", got)
	}
}

func TestStandInRefusesAnUnknownSession(t *testing.T) {
	store := t.TempDir()
	d := standInDriver(t, NewStandIn(t, store, Reply{Text: "kept"}))

	_, err := d.Run(context.Background(), agentic.Request{Prompt: "one", SessionID: "absent"})
	if !errors.Is(err, agentic.ErrProviderUnavailable) {
		t.Fatalf("resume of an absent session: %v, want ErrProviderUnavailable", err)
	}
	if entries, err := os.ReadDir(store); err != nil || len(entries) != 0 {
		t.Errorf("store holds %v (%v), want no session", entries, err)
	}
	if got, err := d.Run(context.Background(), agentic.Request{Prompt: "one"}); err != nil || got.Text != "kept" {
		t.Errorf("next run = %+v, %v, want the reply the refusal left unused", got, err)
	}
}
