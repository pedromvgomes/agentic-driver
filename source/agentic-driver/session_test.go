package agentic_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/codex"
)

type savingStub struct {
	stub
	at    agentic.SessionLocation
	calls int
}

func (s *savingStub) SaveSession(_ context.Context, at agentic.SessionLocation, _ io.Writer) (agentic.SavedSession, error) {
	s.at, s.calls = at, s.calls+1
	return agentic.SavedSession{SessionID: at.SessionID}, nil
}

func (s *savingStub) RestoreSession(_ context.Context, at agentic.SessionLocation, _ io.Reader) (agentic.SavedSession, error) {
	s.at, s.calls = at, s.calls+1
	return agentic.SavedSession{}, nil
}

type isolatedSavingStub struct{ savingStub }

func (*isolatedSavingStub) DenyEnv() []string { return []string{"DENIED"} }

func (*isolatedSavingStub) IsolationArgs() []string { return nil }

func (*isolatedSavingStub) AuthEnv(token string) map[string]string {
	return map[string]string{"STUB_TOKEN": token}
}

func newSessionDriver(t *testing.T, p agentic.Provider, opts ...agentic.Option) *agentic.Driver {
	t.Helper()
	d, err := agentic.New(p, append([]agentic.Option{agentic.WithBinary("/nonexistent")}, opts...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d
}

func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// unread fails the test if anything reads from it.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the stream was read")
	return 0, io.EOF
}

func TestAProviderThatCannotSaveRefusesBothCalls(t *testing.T) {
	openai, err := codex.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	openaiOnPath, err := codex.NewOnPath()
	if err != nil {
		t.Fatal(err)
	}

	for name, p := range map[string]agentic.Provider{
		"codex.Provider":     openai,
		"codex.PathProvider": openaiOnPath,
	} {
		t.Run(name, func(t *testing.T) {
			d := newSessionDriver(t, p)
			missing := filepath.Join(t.TempDir(), "missing")

			var w bytes.Buffer
			if _, err := d.SaveSession(t.Context(), "../x", missing, &w); !errors.Is(err, agentic.ErrSaveUnsupported) {
				t.Errorf("SaveSession: %v", err)
			}
			if w.Len() != 0 {
				t.Errorf("wrote %d bytes", w.Len())
			}
			if _, err := d.RestoreSession(t.Context(), missing, unread{t}); !errors.Is(err, agentic.ErrSaveUnsupported) {
				t.Errorf("RestoreSession: %v", err)
			}
		})
	}
}

func TestTheSessionWorkDirResolvesAsARunsDoes(t *testing.T) {
	arg, configured := realDir(t), realDir(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(arg, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	cwd := realDir(t)
	t.Chdir(cwd)

	for _, tc := range []struct {
		name, option, arg, want string
	}{
		{"argument", configured, arg, arg},
		{"symlink", "", link, arg},
		{"option", configured, "", configured},
		{"process", "", "", cwd},
		{"relative", "", ".", cwd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &savingStub{}
			d := newSessionDriver(t, p, agentic.WithWorkDir(tc.option))

			if _, err := d.SaveSession(t.Context(), "abc-1_2", tc.arg, io.Discard); err != nil {
				t.Fatalf("SaveSession: %v", err)
			}
			if p.at.WorkDir != tc.want || p.at.SessionID != "abc-1_2" {
				t.Errorf("save got %q %q, want %q", p.at.WorkDir, p.at.SessionID, tc.want)
			}
			if _, err := d.RestoreSession(t.Context(), tc.arg, strings.NewReader("")); err != nil {
				t.Fatalf("RestoreSession: %v", err)
			}
			if p.at.WorkDir != tc.want || p.at.SessionID != "" {
				t.Errorf("restore got %q %q, want %q", p.at.WorkDir, p.at.SessionID, tc.want)
			}
		})
	}
}

func TestTheSessionBinaryIsTheOneARunStarts(t *testing.T) {
	p := &savingStub{}
	d := newSessionDriver(t, p, agentic.WithBinary("/pinned/agent"))

	if _, err := d.SaveSession(t.Context(), "abc", "", io.Discard); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if p.at.Binary != "/pinned/agent" {
		t.Errorf("save got binary %q", p.at.Binary)
	}
	if _, err := d.RestoreSession(t.Context(), "", strings.NewReader("")); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	if p.at.Binary != "/pinned/agent" {
		t.Errorf("restore got binary %q", p.at.Binary)
	}
}

func TestAMissingWorkingCopyIsAMismatch(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := &savingStub{}
	d := newSessionDriver(t, p)

	for _, dir := range []string{filepath.Join(t.TempDir(), "missing"), file} {
		if _, err := d.SaveSession(t.Context(), "abc", dir, io.Discard); !errors.Is(err, agentic.ErrWorkDirMismatch) {
			t.Errorf("SaveSession(%s): %v", dir, err)
		}
		if _, err := d.RestoreSession(t.Context(), dir, unread{t}); !errors.Is(err, agentic.ErrWorkDirMismatch) {
			t.Errorf("RestoreSession(%s): %v", dir, err)
		}
	}
	if p.calls != 0 {
		t.Errorf("the provider was called %d times", p.calls)
	}
}

func TestAnUnusableWorkDirPathIsNotAMismatch(t *testing.T) {
	p := &savingStub{}
	_, err := newSessionDriver(t, p).SaveSession(t.Context(), "abc", "a\x00b", io.Discard)
	if err == nil || errors.Is(err, agentic.ErrWorkDirMismatch) || p.calls != 0 {
		t.Errorf("SaveSession = %v after %d calls, want an error that is no mismatch and no call", err, p.calls)
	}
}

func TestASessionIDThatIsNotAPlainNameIsRefused(t *testing.T) {
	p := &savingStub{}
	d := newSessionDriver(t, p)

	for _, id := range []string{"", ".", "..", "../x", "a/b", `a\b`, "a b", "abc\n"} {
		if _, err := d.SaveSession(t.Context(), id, "", io.Discard); !errors.Is(err, agentic.ErrInvalidRequest) {
			t.Errorf("SaveSession(%q): %v", id, err)
		}
	}
	if p.calls != 0 {
		t.Errorf("the provider was called %d times", p.calls)
	}
}

func TestTheSessionEnvIsTheChildsWithoutTheCredential(t *testing.T) {
	t.Setenv("PARENT_ONLY", "yes")

	t.Run("ambient", func(t *testing.T) {
		p := &savingStub{}
		d := newSessionDriver(t, p)
		if _, err := d.SaveSession(t.Context(), "abc", "", io.Discard); err != nil {
			t.Fatal(err)
		}
		if want := os.Environ(); !slices.Equal(p.at.Env, want) {
			t.Errorf("Env = %q, want the parent's %q", p.at.Env, want)
		}
	})

	t.Run("isolated", func(t *testing.T) {
		p := &isolatedSavingStub{}
		d := newSessionDriver(t, p,
			agentic.WithCredentials(agentic.Isolated("the-token")),
			agentic.WithHome("/the/home"),
			agentic.WithChildPath("/the/bin"))
		if _, err := d.RestoreSession(t.Context(), "", strings.NewReader("")); err != nil {
			t.Fatal(err)
		}
		if want := []string{"HOME=/the/home", "PATH=/the/bin"}; !slices.Equal(p.at.Env, want) {
			t.Errorf("Env = %q, want %q", p.at.Env, want)
		}
	})
}
