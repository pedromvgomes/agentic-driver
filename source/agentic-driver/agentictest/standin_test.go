//go:build unix

package agentictest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
	if !errors.Is(err, agentic.ErrSessionNotFound) || errors.Is(err, agentic.ErrProviderUnavailable) {
		t.Fatalf("resume of an absent session: %v, want ErrSessionNotFound alone", err)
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
	got, err := d.SaveSession(context.Background(), run.SessionID, workDir, &saved)
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if got.SessionID != run.SessionID || got.CLIVersion != standInVersion {
		t.Errorf("SaveSession = %+v, want session %s at version %s", got, run.SessionID, standInVersion)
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

// tarEntry is one file of a tar, without the end of the archive.
func tarEntry(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	tw := tar.NewWriter(&out)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
		t.Fatalf("write the header: %v", err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatalf("write the entry: %v", err)
	}
	if err := tw.Flush(); err != nil {
		t.Fatalf("pad the entry: %v", err)
	}
	return out.Bytes()
}

func gzipped(t *testing.T, parts ...[]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	for _, part := range parts {
		if _, err := zw.Write(part); err != nil {
			t.Fatalf("compress: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("compress: %v", err)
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

	record, err := json.Marshal(ours)
	if err != nil {
		t.Fatalf("encode the record: %v", err)
	}
	recordEntry := tarEntry(t, standInRecordName, record)
	sessionEntry := tarEntry(t, "kept.jsonl", []byte("a session\n"))
	garbage := bytes.Repeat([]byte("x"), 512)
	end := make([]byte, 1024)

	for name, stream := range map[string][]byte{
		"not a tar":            gzipped(t, garbage),
		"no record":            gzipped(t, end),
		"a clipped record":     gzipped(t, recordEntry[:520]),
		"a record not JSON":    gzipped(t, tarEntry(t, standInRecordName, []byte("{")), sessionEntry, end),
		"a clipped session":    gzipped(t, recordEntry, sessionEntry[:515]),
		"garbage after":        gzipped(t, recordEntry, sessionEntry, garbage),
		"endless padding":      gzipped(t, recordEntry, sessionEntry, end, make([]byte, standInPaddingLimit)),
		"an oversized session": gzipped(t, recordEntry, tarEntry(t, "kept.jsonl", make([]byte, standInSessionLimit+1)), end),
		"empty":                nil,
		"not gzip":             []byte("not a copy"),
		"half a stream":        saved[:len(saved)/2],
		"a clipped trailer":    saved[:len(saved)-1],
		"another provider":     tarCopy(t, theirs, "kept.jsonl"),
		"no session file":      tarCopy(t, ours),
		"an unexpected file":   tarCopy(t, ours, "other.jsonl"),
		"an extra entry":       tarCopy(t, ours, "kept.jsonl", "extra"),
		"a duplicate entry":    tarCopy(t, ours, "kept.jsonl", "kept.jsonl"),
		"a leaving path":       tarCopy(t, ours, "../kept.jsonl"),
		"a leaving id":         tarCopy(t, escaping, "../kept.jsonl"),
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

func TestStandInRestoresTheLargestSessionItSaves(t *testing.T) {
	ctx, workDir := context.Background(), t.TempDir()
	from, to := t.TempDir(), t.TempDir()
	session := filepath.Join(from, "big.jsonl")
	if err := os.WriteFile(session, nil, 0o600); err != nil {
		t.Fatalf("write the session: %v", err)
	}
	if err := os.Truncate(session, standInSessionLimit); err != nil {
		t.Fatalf("grow the session: %v", err)
	}
	d := standInDriver(t, NewStandIn(t, from))

	var saved bytes.Buffer
	if _, err := d.SaveSession(ctx, "big", workDir, &saved); err != nil {
		t.Fatalf("SaveSession at the limit: %v", err)
	}
	if _, err := standInDriver(t, NewStandIn(t, to)).RestoreSession(ctx, workDir, &saved); err != nil {
		t.Fatalf("RestoreSession at the limit: %v", err)
	}
	if info, err := os.Stat(filepath.Join(to, "big.jsonl")); err != nil || info.Size() != standInSessionLimit {
		t.Errorf("restored session = %v (%v), want %d bytes", info, err, standInSessionLimit)
	}

	if err := os.Truncate(session, standInSessionLimit+1); err != nil {
		t.Fatalf("grow the session: %v", err)
	}
	saved.Reset()
	if _, err := d.SaveSession(ctx, "big", workDir, &saved); !errors.Is(err, agentic.ErrSessionCopy) || saved.Len() != 0 {
		t.Errorf("SaveSession past the limit = %v with %d bytes, want ErrSessionCopy and none", err, saved.Len())
	}
}

// fullWriter takes room bytes and then fails.
type fullWriter struct{ room int }

var errFull = errors.New("no room left")

func (w *fullWriter) Write(p []byte) (int, error) {
	if len(p) > w.room {
		return 0, errFull
	}
	w.room -= len(p)
	return len(p), nil
}

func TestStandInReportsAFailedSave(t *testing.T) {
	store := t.TempDir()
	if err := os.WriteFile(filepath.Join(store, "kept.jsonl"), []byte("a session\n"), 0o600); err != nil {
		t.Fatalf("write the session: %v", err)
	}
	if err := os.Mkdir(filepath.Join(store, "directory.jsonl"), 0o700); err != nil {
		t.Fatalf("create the directory: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write the outside file: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(store, "leaving.jsonl")); err != nil {
		t.Fatalf("link the outside file: %v", err)
	}
	s := NewStandIn(t, store)

	for name, tc := range map[string]struct {
		id   string
		w    io.Writer
		want error
	}{
		"no room at all":          {"kept", &fullWriter{}, errFull},
		"no room for the end":     {"kept", &fullWriter{room: 10}, errFull}, // The gzip header is 10 bytes.
		"a path as the id":        {"../kept", io.Discard, agentic.ErrSessionCopy},
		"an unreadable session":   {"directory", io.Discard, nil},
		"a link out of the store": {"leaving", io.Discard, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := s.SaveSession(context.Background(), agentic.SessionLocation{SessionID: tc.id}, tc.w)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("SaveSession error = %v, want %v", err, tc.want)
			}
			if got != (agentic.SavedSession{}) {
				t.Errorf("SaveSession = %+v, want nothing", got)
			}
		})
	}
}

func TestStandInBlamesTheCopyWhenItCannotBeRead(t *testing.T) {
	saved, err := os.Create(filepath.Join(t.TempDir(), "saved"))
	if err != nil {
		t.Fatalf("create the copy: %v", err)
	}
	if err := saved.Close(); err != nil {
		t.Fatalf("close the copy: %v", err)
	}
	d := standInDriver(t, NewStandIn(t, t.TempDir()))

	if _, err := d.RestoreSession(context.Background(), t.TempDir(), saved); !errors.Is(err, agentic.ErrSessionCopy) {
		t.Errorf("RestoreSession = %v, want ErrSessionCopy", err)
	}
}

func TestStandInDoesNotBlameTheCopyForTheStore(t *testing.T) {
	workDir := t.TempDir()
	id, saved := savedCopy(t, workDir)

	for name, spoil := range map[string]func(store string) error{
		"no store":                   os.Remove,
		"a directory as the session": func(store string) error { return os.Mkdir(filepath.Join(store, id+".jsonl"), 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			store := filepath.Join(t.TempDir(), "store")
			d := standInDriver(t, NewStandIn(t, store))
			if err := spoil(store); err != nil {
				t.Fatalf("spoil the store: %v", err)
			}

			_, err := d.RestoreSession(context.Background(), workDir, bytes.NewReader(saved))
			if err == nil || errors.Is(err, agentic.ErrSessionCopy) {
				t.Errorf("RestoreSession = %v, want an error that is not ErrSessionCopy", err)
			}
		})
	}
}

func TestStandInRefusesAReplyThatIsNotJSON(t *testing.T) {
	d := standInDriver(t, NewStandIn(t, t.TempDir(), Reply{Structured: json.RawMessage("{")}))

	if _, err := d.Run(context.Background(), agentic.Request{Prompt: "one"}); !errors.Is(err, agentic.ErrProviderUnavailable) {
		t.Errorf("Run = %v, want ErrProviderUnavailable", err)
	}
}

func TestStandInDecoderRefusesALineThatIsNotJSON(t *testing.T) {
	decoder := NewStandIn(t, t.TempDir()).NewDecoder(agentic.Request{})
	if _, err := decoder.Decode([]byte("not JSON")); err == nil {
		t.Error("Decode accepted a line that is not JSON")
	}
	if got, ok := decoder.Result(); ok {
		t.Errorf("Result = %+v, want none", got)
	}
}

func TestStandInRequestFieldsAddNoArguments(t *testing.T) {
	s := NewStandIn(t, t.TempDir())
	args := append(s.ResumeArgs("id"), s.SystemPromptArgs("system")...)
	var errs []error
	add := func(more []string, err error) {
		args, errs = append(args, more...), append(errs, err)
	}
	add(s.AgentArgs(map[string]agentic.Agent{"a": {}}))
	add(s.PermissionArgs("plan", []string{"Read"}))
	add(s.DisallowArgs([]string{"Bash"}))
	add(s.TurnLimitArgs(1))
	add(s.SchemaArgs(json.RawMessage(`{}`)))
	mcp, env, err := s.MCPArgs(map[string]agentic.MCPServer{"m": {Command: "true"}})
	add(mcp, err)

	if err := errors.Join(errs...); err != nil || len(args) != 0 || len(env) != 0 {
		t.Errorf("args = %q, env = %v, err = %v, want none", args, env, err)
	}
}

// recordingTB records what a helper reports instead of failing the test.
type recordingTB struct {
	testing.TB
	dir     string
	helpers int
	fatal   string
}

func (r *recordingTB) Helper()         { r.helpers++ }
func (r *recordingTB) TempDir() string { return r.dir }

func (r *recordingTB) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func TestNewStandInFailsTheCallersTest(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatalf("write the file: %v", err)
	}

	for name, tc := range map[string]struct{ store, dir, want string }{
		"no store": {filepath.Join(file, "store"), t.TempDir(), "create the session store"},
		"no agent": {t.TempDir(), file, "write the stand-in agent"},
	} {
		t.Run(name, func(t *testing.T) {
			tb := &recordingTB{TB: t, dir: tc.dir}
			done := make(chan struct{})
			go func() {
				defer close(done)
				NewStandIn(tb, tc.store)
			}()
			<-done

			if !strings.Contains(tb.fatal, tc.want) {
				t.Errorf("Fatalf reported %q, want %q", tb.fatal, tc.want)
			}
			if tb.helpers == 0 {
				t.Error("the failure is reported inside NewStandIn, not at its caller")
			}
		})
	}
}
