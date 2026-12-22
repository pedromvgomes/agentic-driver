//go:build unix

package agentictest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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

// savedCopy runs a session in workDir and saves it.
func savedCopy(t *testing.T, workDir string) (string, []byte) {
	t.Helper()
	d := standInDriver(t, NewStandIn(t, t.TempDir(), Reply{Text: "first"}))
	run, err := d.Run(context.Background(), agentic.Request{Prompt: "one", WorkDir: workDir})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var saved bytes.Buffer
	if _, err := d.SaveSession(context.Background(), run.SessionID, workDir, &saved); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	return run.SessionID, saved.Bytes()
}

func TestStandInResumesARestoredSession(t *testing.T) {
	ctx := context.Background()
	workDir := t.TempDir()
	id, saved := savedCopy(t, workDir)
	store := t.TempDir()
	session := filepath.Join(store, id+".jsonl")
	if err := os.WriteFile(session, []byte("stale\n"), 0o600); err != nil {
		t.Fatalf("write the stale session: %v", err)
	}
	d := standInDriver(t, NewStandIn(t, store, Reply{Text: "second"}))

	got, err := d.RestoreSession(ctx, workDir, bytes.NewReader(saved))
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		t.Fatalf("resolve the working directory: %v", err)
	}
	if want := (agentic.SavedSession{SessionID: id, WorkDir: resolved, CLIVersion: standInVersion}); got != want {
		t.Errorf("RestoreSession = %+v, want %+v", got, want)
	}
	run, err := d.Run(ctx, agentic.Request{Prompt: "two", SessionID: id, WorkDir: workDir})
	if err != nil || run.Text != "second" {
		t.Fatalf("resumed run = %+v, %v", run, err)
	}
	raw, err := os.ReadFile(session)
	if err != nil {
		t.Fatalf("read the session: %v", err)
	}
	if strings.Contains(string(raw), "stale") || strings.Count(string(raw), "\n") != 4 {
		t.Errorf("session = %q, want the saved run and the resumed one", raw)
	}
}

func TestStandInSavesNothingForAnUnknownSession(t *testing.T) {
	d := standInDriver(t, NewStandIn(t, t.TempDir()))

	var saved bytes.Buffer
	_, err := d.SaveSession(context.Background(), "absent", t.TempDir(), &saved)
	if !errors.Is(err, agentic.ErrSessionNotFound) || saved.Len() != 0 {
		t.Errorf("SaveSession = %v with %d bytes, want ErrSessionNotFound and none", err, saved.Len())
	}
}

// tarCopy builds a copy holding record and then an empty file per name.
func tarCopy(t *testing.T, record standInRecord, names ...string) []byte {
	t.Helper()
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("encode the record: %v", err)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	for i, name := range append([]string{standInRecordName}, names...) {
		var body []byte
		if i == 0 {
			body = encoded
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatalf("write the header: %v", err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatalf("write the entry: %v", err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		t.Fatalf("close the copy: %v", err)
	}
	return out.Bytes()
}

func TestStandInRefusesAnUnusableCopy(t *testing.T) {
	workDir := t.TempDir()
	_, saved := savedCopy(t, workDir)
	ours := standInRecord{Provider: "stand-in", SessionID: "kept", WorkDir: workDir}
	theirs, escaping := ours, ours
	theirs.Provider = "claudecode"
	escaping.SessionID = "../kept"

	for name, stream := range map[string][]byte{
		"empty":              nil,
		"not gzip":           []byte("not a copy"),
		"half a stream":      saved[:len(saved)/2],
		"a clipped trailer":  saved[:len(saved)-1],
		"another provider":   tarCopy(t, theirs, "kept.jsonl"),
		"no session file":    tarCopy(t, ours),
		"an unexpected file": tarCopy(t, ours, "other.jsonl"),
		"an extra entry":     tarCopy(t, ours, "kept.jsonl", "extra"),
		"a duplicate entry":  tarCopy(t, ours, "kept.jsonl", "kept.jsonl"),
		"a leaving path":     tarCopy(t, ours, "../kept.jsonl"),
		"a leaving id":       tarCopy(t, escaping, "../kept.jsonl"),
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			store := filepath.Join(parent, "store")
			d := standInDriver(t, NewStandIn(t, store))

			_, err := d.RestoreSession(context.Background(), workDir, bytes.NewReader(stream))
			if !errors.Is(err, agentic.ErrSessionCopy) {
				t.Errorf("RestoreSession = %v, want ErrSessionCopy", err)
			}
			held, err := os.ReadDir(store)
			if err != nil || len(held) != 0 {
				t.Errorf("store holds %v (%v), want nothing", held, err)
			}
			if beside, err := os.ReadDir(parent); err != nil || len(beside) != 1 {
				t.Errorf("beside the store: %v (%v), want only the store", beside, err)
			}
		})
	}
}

func TestStandInRestoresOnlyAtTheSavedWorkingDirectory(t *testing.T) {
	_, saved := savedCopy(t, t.TempDir())

	for name, workDir := range map[string]string{
		"another": t.TempDir(),
		"missing": filepath.Join(t.TempDir(), "absent"),
	} {
		t.Run(name, func(t *testing.T) {
			store := t.TempDir()
			d := standInDriver(t, NewStandIn(t, store))

			_, err := d.RestoreSession(context.Background(), workDir, bytes.NewReader(saved))
			if !errors.Is(err, agentic.ErrWorkDirMismatch) {
				t.Errorf("RestoreSession = %v, want ErrWorkDirMismatch", err)
			}
			if held, err := os.ReadDir(store); err != nil || len(held) != 0 {
				t.Errorf("store holds %v (%v), want nothing", held, err)
			}
		})
	}
}
