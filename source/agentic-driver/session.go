package agentic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// plainSessionID matches an id that names no path.
var plainSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// SavedSession describes a copy of a session.
type SavedSession struct {
	// SessionID is the session the copy holds.
	SessionID string
	// WorkDir is the working copy's path, which a restore has to match.
	WorkDir string
	// CLIVersion is the CLI version that saved, or empty when unknown.
	CLIVersion string
}

// SessionLocation is where a session lives, as a run of this Driver would see
// it.
type SessionLocation struct {
	// SessionID is the session to save, and empty on restore.
	SessionID string
	// WorkDir is the working copy, absolute and with symlinks resolved.
	WorkDir string
	// Env is the child's environment, without the credential. It carries no
	// dialect variable: a provider lays its own settings on top, as for a run.
	Env []string
	// Binary is the executable a run of this Driver starts.
	Binary string
}

// SaveSession writes a copy of a session that has ended its turn to w. workDir
// is the session's working copy, resolved as Request.WorkDir is.
//
// The copy is as sensitive as the session, whose record holds whatever it read.
// After an error, whatever reached w is to be discarded.
func (d *Driver) SaveSession(ctx context.Context, sessionID, workDir string, w io.Writer) (SavedSession, error) {
	saver, err := d.sessionSaver()
	if err != nil {
		return SavedSession{}, err
	}
	if !plainSessionID.MatchString(sessionID) {
		return SavedSession{}, fmt.Errorf("%w: the session id is not a plain name", ErrInvalidRequest)
	}
	at, err := d.sessionLocation(workDir)
	if err != nil {
		return SavedSession{}, err
	}
	at.SessionID = sessionID
	return saver.SaveSession(ctx, at, w)
}

// RestoreSession puts back the session copied in r, so that a run in workDir
// can continue it. workDir is resolved as Request.WorkDir is, and has to hold
// the working copy at the path it was saved at.
func (d *Driver) RestoreSession(ctx context.Context, workDir string, r io.Reader) (SavedSession, error) {
	saver, err := d.sessionSaver()
	if err != nil {
		return SavedSession{}, err
	}
	at, err := d.sessionLocation(workDir)
	if err != nil {
		return SavedSession{}, err
	}
	return saver.RestoreSession(ctx, at, r)
}

func (d *Driver) sessionSaver() (SessionSaver, error) {
	saver, ok := d.provider.(SessionSaver)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrSaveUnsupported, d.descriptor.ID)
	}
	return saver, nil
}

func (d *Driver) sessionLocation(workDir string) (SessionLocation, error) {
	if workDir == "" {
		workDir = d.workDir
	}
	// An empty path is made absolute as the process's working directory.
	dir, err := filepath.Abs(workDir)
	if err == nil {
		dir, err = filepath.EvalSymlinks(dir)
	}
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(dir)
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return SessionLocation{}, fmt.Errorf("%w: %w", ErrWorkDirMismatch, err)
	case err != nil:
		return SessionLocation{}, fmt.Errorf("agentic: working directory: %w", err)
	case !info.IsDir():
		return SessionLocation{}, fmt.Errorf("%w: %s is not a directory", ErrWorkDirMismatch, dir)
	}

	env, err := d.baseEnv(Invocation{})
	if err != nil {
		return SessionLocation{}, err
	}
	return SessionLocation{WorkDir: dir, Env: env, Binary: d.binary}, nil
}
