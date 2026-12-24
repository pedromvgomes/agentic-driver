//go:build unix

package agentictest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
// as one JSON line each. StandIns with separate stores share no session, so a
// session moves between them only through a saved copy.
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

// StreamCommand takes the next reply. It returns ErrSessionNotFound when req
// resumes a session the store does not hold, and ErrProviderUnavailable when no
// reply is left.
func (s *StandIn) StreamCommand(req agentic.Request) (agentic.Invocation, error) {
	id := req.SessionID
	if id == "" {
		id = rand.Text()
	}
	session := filepath.Join(s.store, id+".jsonl")
	if req.SessionID != "" {
		_, err := os.Stat(session)
		if errors.Is(err, fs.ErrNotExist) {
			return agentic.Invocation{}, fmt.Errorf("%w: %s", agentic.ErrSessionNotFound, id)
		}
		if err != nil {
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

// standInVersion is the CLI version a saved copy reports.
const standInVersion = "1.0.0"

// standInRecordName is the first entry of a saved copy. The session file,
// named <id>.jsonl, is the second and last.
const standInRecordName = "record.json"

// standInRecordLimit bounds what reading a record holds in memory.
const standInRecordLimit = 64 << 10

// standInSessionLimit is the largest session file a copy holds. Saving and
// restoring both refuse a larger one.
const standInSessionLimit = 64 << 20

// standInPaddingLimit bounds what may follow the end of the tar in a copy.
const standInPaddingLimit = 64 << 10

// standInSessionID matches an id that names no path.
var standInSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type standInRecord struct {
	Provider  string `json:"provider"`
	SessionID string `json:"session_id"`
	WorkDir   string `json:"work_dir"`
	Version   string `json:"version"`
}

func (r standInRecord) saved() agentic.SavedSession {
	return agentic.SavedSession{SessionID: r.SessionID, WorkDir: r.WorkDir, CLIVersion: r.Version}
}

// SaveSession writes a gzipped tar of the record and the session file.
func (s *StandIn) SaveSession(_ context.Context, at agentic.SessionLocation, w io.Writer) (agentic.SavedSession, error) {
	var none agentic.SavedSession
	if !standInSessionID.MatchString(at.SessionID) {
		return none, fmt.Errorf("%w: the session id is not a plain name", agentic.ErrSessionCopy)
	}
	name := at.SessionID + ".jsonl"
	session, err := os.OpenInRoot(s.store, name)
	if errors.Is(err, fs.ErrNotExist) {
		return none, fmt.Errorf("%w: %s", agentic.ErrSessionNotFound, at.SessionID)
	}
	if err != nil {
		return none, err
	}
	defer func() { _ = session.Close() }()
	info, err := session.Stat()
	if err != nil {
		return none, err
	}
	if info.Size() > standInSessionLimit {
		return none, fmt.Errorf("%w: the session is larger than %d bytes", agentic.ErrSessionCopy, standInSessionLimit)
	}

	record := standInRecord{Provider: s.Descriptor().ID, SessionID: at.SessionID, WorkDir: at.WorkDir, Version: standInVersion}
	encoded, err := json.Marshal(record)
	if err != nil {
		return none, err
	}

	// The writers are closed only on success, so a failed save leaves a stream
	// without a gzip trailer.
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	for _, entry := range []struct {
		name string
		size int64
		body io.Reader
	}{
		{standInRecordName, int64(len(encoded)), bytes.NewReader(encoded)},
		{name, info.Size(), session},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0o600, Size: entry.size}); err != nil {
			return none, err
		}
		if _, err := io.Copy(tw, entry.body); err != nil {
			return none, err
		}
	}
	err = tw.Close()
	if err == nil {
		err = zw.Close()
	}
	if err != nil {
		return none, err
	}
	return record.saved(), nil
}

// RestoreSession puts the session file of a copy into the store, replacing any
// held under the same id.
func (s *StandIn) RestoreSession(_ context.Context, at agentic.SessionLocation, r io.Reader) (agentic.SavedSession, error) {
	var none agentic.SavedSession
	// The session is buffered beside its destination, so the rename that
	// installs it is atomic.
	buffer, err := os.CreateTemp(s.store, ".restore-*")
	if err != nil {
		return none, err
	}
	defer func() {
		_ = buffer.Close()
		_ = os.Remove(buffer.Name()) // Already renamed after a success.
	}()

	record, err := s.readCopy(r, buffer)
	if err != nil {
		// A failure to write the buffer says nothing about the copy.
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) && pathErr.Path == buffer.Name() {
			return none, err
		}
		return none, fmt.Errorf("%w: %w", agentic.ErrSessionCopy, err)
	}
	if record.WorkDir != at.WorkDir {
		return none, fmt.Errorf("%w: saved at %s, restored at %s", agentic.ErrWorkDirMismatch, record.WorkDir, at.WorkDir)
	}
	if err := buffer.Close(); err != nil {
		return none, err
	}
	if err := os.Rename(buffer.Name(), filepath.Join(s.store, record.SessionID+".jsonl")); err != nil {
		return none, err
	}
	return record.saved(), nil
}

// readCopy checks the whole copy in r and writes its session file to session.
func (s *StandIn) readCopy(r io.Reader, session io.Writer) (standInRecord, error) {
	var record standInRecord
	zr, err := gzip.NewReader(r)
	if err != nil {
		return record, err
	}
	tr := tar.NewReader(zr)
	next := func(name string) (*tar.Header, error) {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("no entry %q: %w", name, io.ErrUnexpectedEOF)
		}
		if err != nil {
			return nil, err
		}
		if header.Name != name || header.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("unexpected entry %q", header.Name)
		}
		return header, nil
	}

	if _, err := next(standInRecordName); err != nil {
		return record, err
	}
	encoded, err := io.ReadAll(io.LimitReader(tr, standInRecordLimit))
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(encoded, &record); err != nil {
		return record, err
	}
	if record.Provider != s.Descriptor().ID {
		return record, fmt.Errorf("saved by provider %q", record.Provider)
	}
	if !standInSessionID.MatchString(record.SessionID) {
		return record, errors.New("the session id is not a plain name")
	}

	header, err := next(record.SessionID + ".jsonl")
	if err != nil {
		return record, err
	}
	if header.Size > standInSessionLimit {
		return record, fmt.Errorf("the session is larger than %d bytes", standInSessionLimit)
	}
	if _, err := io.CopyN(session, tr, header.Size); err != nil {
		return record, err
	}
	switch header, err := tr.Next(); {
	case err == nil:
		return record, fmt.Errorf("unexpected entry %q", header.Name)
	case !errors.Is(err, io.EOF):
		return record, err
	}
	// The gzip checksum is at the end of the stream, past the end of the tar.
	switch _, err := io.CopyN(io.Discard, zr, standInPaddingLimit); {
	case err == nil:
		return record, errors.New("too much data after the last entry")
	case !errors.Is(err, io.EOF):
		return record, err
	}
	return record, nil
}

// DenyEnv names nothing: no variable redirects the stand-in.
func (s *StandIn) DenyEnv() []string { return nil }

// AuthEnv carries nothing: the stand-in needs no credential.
func (s *StandIn) AuthEnv(string) map[string]string { return nil }

// IsolationArgs adds nothing: the stand-in loads no configuration.
func (s *StandIn) IsolationArgs() []string { return nil }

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
	_ agentic.SessionSaver      = (*StandIn)(nil)
)
