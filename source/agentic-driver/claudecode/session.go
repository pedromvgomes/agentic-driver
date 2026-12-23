package claudecode

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	agentic "go.pedromvgomes.dev/agentic-driver"
)

const (
	// sessionRecordName is the first entry of a copy. The session's files
	// follow it in the order the record lists them, the transcript first.
	sessionRecordName = "record.json"

	// sessionRecordLimit bounds what reading a record holds in memory.
	sessionRecordLimit = 8 << 20

	// sessionLimit bounds the total size of the files in a copy. Saving and
	// restoring both refuse a larger session.
	sessionLimit = 1 << 30

	// sessionPaddingLimit bounds what may follow the end of the tar in a copy.
	sessionPaddingLimit = 64 << 10

	// projectFolderLimit is the length past which the CLI cuts a project
	// folder's name and appends a hash.
	projectFolderLimit = 200

	// versionTimeout bounds asking a CLI for its version.
	versionTimeout = 10 * time.Second
)

var (
	plainSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	folderHash     = regexp.MustCompile(`^-[A-Za-z0-9]+$`)
)

// sessionRecord describes a copy. Everything in it is untrusted on restore.
type sessionRecord struct {
	Provider  string `json:"provider"`
	SessionID string `json:"session_id"`
	WorkDir   string `json:"work_dir"`
	Version   string `json:"version,omitempty"`
	// Folder is the project folder's name. It is recorded because the hash in a
	// long one cannot be derived from the working directory here.
	Folder string `json:"folder"`
	// Entries names every file of the copy, relative to the configuration
	// folder.
	Entries []string `json:"entries"`
}

func (r sessionRecord) saved() agentic.SavedSession {
	return agentic.SavedSession{SessionID: r.SessionID, WorkDir: r.WorkDir, CLIVersion: r.Version}
}

func (r sessionRecord) transcript() string { return r.filesDir() + ".jsonl" }

func (r sessionRecord) filesDir() string { return path.Join("projects", r.Folder, r.SessionID) }

// check refuses a record that names anything but the files of one session of
// workDir. The configuration folder also holds sign-in and settings, so this
// allow-list is what a copy may read from it and write to it.
func (r sessionRecord) check(workDir string) error {
	switch {
	case r.Provider != ID:
		return fmt.Errorf("%w: saved by provider %q", agentic.ErrSessionCopy, r.Provider)
	case !validSessionID(r.SessionID):
		return fmt.Errorf("%w: the session id is not a plain name", agentic.ErrSessionCopy)
	case r.WorkDir != workDir:
		return fmt.Errorf("%w: saved at %s, restored at %s", agentic.ErrWorkDirMismatch, r.WorkDir, workDir)
	case !isProjectFolder(r.Folder, workDir):
		return fmt.Errorf("%w: project folder %q is not the working directory's", agentic.ErrSessionCopy, r.Folder)
	case len(r.Entries) == 0 || r.Entries[0] != r.transcript():
		return fmt.Errorf("%w: it does not start with the transcript", agentic.ErrSessionCopy)
	}

	listed := map[string]bool{r.transcript(): true}
	for _, name := range r.Entries[1:] {
		inFiles := strings.HasPrefix(name, r.filesDir()+"/")
		isPlan := path.Dir(name) == "plans" && isPlanOf(path.Base(name), r.SessionID)
		if !fs.ValidPath(name) || !inFiles && !isPlan || listed[name] {
			return fmt.Errorf("%w: unexpected entry %q", agentic.ErrSessionCopy, name)
		}
		listed[name] = true
	}
	// A file that is also another's folder cannot be written.
	for name := range listed {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if listed[dir] {
				return fmt.Errorf("%w: entry %q is inside another", agentic.ErrSessionCopy, name)
			}
		}
	}
	return nil
}

// validSessionID reports whether id names a session's files and nothing else.
// The CLI keeps a project's memory in a folder beside its sessions, which a
// session of that name would replace. The comparison ignores case because a file
// system may.
func validSessionID(id string) bool {
	return plainSessionID.MatchString(id) && !strings.EqualFold(id, "memory")
}

// isPlanOf reports whether a file in plans belongs to the session.
func isPlanOf(name, id string) bool {
	slug, ok := strings.CutSuffix(name, "-of-"+id+".md")
	return ok && slug != ""
}

// projectFolderPrefix is the working directory as the CLI spells it in a folder
// name, and whether the CLI cuts it there and appends a hash.
//
// The CLI composes the path's Unicode (NFC) first and this does not, so a
// session whose path holds decomposed characters is not found.
func projectFolderPrefix(workDir string) (string, bool) {
	units := utf16.Encode([]rune(workDir))
	name := make([]byte, len(units))
	for i, u := range units {
		switch {
		case u >= 'a' && u <= 'z', u >= 'A' && u <= 'Z', u >= '0' && u <= '9':
			name[i] = byte(u)
		default:
			name[i] = '-'
		}
	}
	if len(name) > projectFolderLimit {
		return string(name[:projectFolderLimit]), true
	}
	return string(name), false
}

func isProjectFolder(name, workDir string) bool {
	prefix, cut := projectFolderPrefix(workDir)
	rest, ok := strings.CutPrefix(name, prefix)
	if cut {
		return ok && folderHash.MatchString(rest)
	}
	return ok && rest == ""
}

// configFolder is the folder a run at the location keeps its sessions in. A
// relative one is resolved as the child does, against its working directory.
func (p *dialect) configFolder(at agentic.SessionLocation) (string, error) {
	var dir, home string
	for _, kv := range at.Env {
		switch name, value, _ := strings.Cut(kv, "="); name {
		case "CLAUDE_CONFIG_DIR":
			dir = value
		case "HOME":
			home = value
		}
	}
	if home != "" {
		home = filepath.Join(home, ".claude")
	}
	dir = cmp.Or(p.configDir, dir, home)
	if dir == "" {
		return "", errors.New("claudecode: no configuration folder: WithConfigDir, CLAUDE_CONFIG_DIR and HOME are all unset")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(at.WorkDir, dir)
	}
	return dir, nil
}

// SaveSession copies the session's transcript, its sub-agents' and tools' files,
// and its plans, and nothing else of the configuration folder. The copy reports
// the version this provider runs.
func (p *Provider) SaveSession(ctx context.Context, at agentic.SessionLocation, w io.Writer) (agentic.SavedSession, error) {
	return p.save(ctx, at, w, func() string { return p.version })
}

// SaveSession copies the session's transcript, its sub-agents' and tools' files,
// and its plans, and nothing else of the configuration folder. The version comes
// from asking the binary the driver runs, and is empty when it does not answer.
func (p *PathProvider) SaveSession(ctx context.Context, at agentic.SessionLocation, w io.Writer) (agentic.SavedSession, error) {
	return p.save(ctx, at, w, func() string { return p.askVersion(ctx, at) })
}

func (p *PathProvider) askVersion(ctx context.Context, at agentic.SessionLocation) string {
	if at.Binary == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.CommandContext(ctx, at.Binary, "--version") // #nosec G204 -- the binary the Driver runs, with a fixed argument
	cmd.Dir = at.WorkDir
	cmd.Env = slices.Clip(at.Env)
	for name, value := range p.dialectEnv() {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	// A descendant holding stdout open would otherwise outlast the timeout.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	words := strings.Fields(string(out))
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

func (p *dialect) save(ctx context.Context, at agentic.SessionLocation, w io.Writer, version func() string) (agentic.SavedSession, error) {
	var none agentic.SavedSession
	if runtime.GOOS == "windows" {
		return none, fmt.Errorf("%w: %s on Windows", agentic.ErrSaveUnsupported, ID)
	}
	if !validSessionID(at.SessionID) {
		return none, fmt.Errorf("%w: the session id is not a plain name", agentic.ErrSessionCopy)
	}
	dir, err := p.configFolder(at)
	if err != nil {
		return none, err
	}
	notFound := fmt.Errorf("%w: %s", agentic.ErrSessionNotFound, at.SessionID)
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return none, notFound
	}
	if err != nil {
		return none, err
	}
	defer func() { _ = root.Close() }()

	record := sessionRecord{Provider: ID, SessionID: at.SessionID, WorkDir: at.WorkDir}
	folders, err := projectFolders(root, at)
	if err != nil {
		return none, err
	}
	switch len(folders) {
	case 0:
		return none, notFound
	case 1:
		record.Folder = folders[0]
	default:
		return none, fmt.Errorf("claudecode: session %s is in several project folders: %q", at.SessionID, folders)
	}

	sizes, err := record.collect(root)
	if err != nil {
		return none, err
	}
	if err := record.check(at.WorkDir); err != nil {
		return none, err
	}
	record.Version = version()
	encoded, err := json.Marshal(record)
	if err != nil {
		return none, err
	}
	if len(encoded) > sessionRecordLimit {
		return none, fmt.Errorf("%w: the session has too many files", agentic.ErrSessionCopy)
	}

	// The writers are closed only on success, so a failed save leaves a stream
	// without a gzip trailer.
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	add := func(name string, size int64, body io.Reader) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size}); err != nil {
			return err
		}
		_, err := io.Copy(tw, contextReader{ctx, body})
		return err
	}
	if err := add(sessionRecordName, int64(len(encoded)), bytes.NewReader(encoded)); err != nil {
		return none, err
	}
	for i, name := range record.Entries {
		file, err := root.Open(name)
		if err != nil {
			return none, err
		}
		err = add(name, sizes[i], file)
		_ = file.Close()
		if err != nil {
			return none, fmt.Errorf("claudecode: copy %s: %w", name, err)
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

// projectFolders lists the working directory's project folders that hold the
// session's transcript. Only a cut name can match more than one.
func projectFolders(root *os.Root, at agentic.SessionLocation) ([]string, error) {
	projects, err := fs.ReadDir(root.FS(), "projects")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var found []string
	for _, project := range projects {
		if !isProjectFolder(project.Name(), at.WorkDir) {
			continue
		}
		_, err := root.Lstat(path.Join("projects", project.Name(), at.SessionID+".jsonl"))
		if err == nil {
			found = append(found, project.Name())
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return found, nil
}

// collect lists the session's files in the record and returns their sizes, in
// the same order. Anything but a regular file is an error: a link could bring in
// a file from outside the allow-list, and leaving it out would lose part of the
// session without a word. The session's project and files folders must be real
// folders too, since a link in their place brings in another folder's files.
func (r *sessionRecord) collect(root *os.Root) ([]int64, error) {
	var sizes []int64
	var total int64
	add := func(name string) error {
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("claudecode: %s is not a regular file, so the session cannot be saved", name)
		}
		if info.Size() > sessionLimit-total {
			return fmt.Errorf("%w: the session is larger than %d bytes", agentic.ErrSessionCopy, sessionLimit)
		}
		total += info.Size()
		r.Entries = append(r.Entries, name)
		sizes = append(sizes, info.Size())
		return nil
	}

	for _, name := range []string{path.Dir(r.filesDir()), r.filesDir()} {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("claudecode: %s is not a folder, so the session cannot be saved", name)
		}
	}
	if err := add(r.transcript()); err != nil {
		return nil, err
	}
	switch _, err := root.Lstat(r.filesDir()); {
	case err == nil:
		err = fs.WalkDir(root.FS(), r.filesDir(), func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			return add(name)
		})
		if err != nil {
			return nil, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	plans, err := plansOf(root, r.SessionID)
	if err != nil {
		return nil, err
	}
	for _, name := range plans {
		if err := add(name); err != nil {
			return nil, err
		}
	}
	return sizes, nil
}

func plansOf(root *os.Root, id string) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), "plans")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var plans []string
	for _, entry := range entries {
		if isPlanOf(entry.Name(), id) {
			plans = append(plans, path.Join("plans", entry.Name()))
		}
	}
	return plans, nil
}

// RestoreSession puts the files of a copy into the configuration folder,
// replacing any session held there under the same id.
func (p *dialect) RestoreSession(ctx context.Context, at agentic.SessionLocation, r io.Reader) (agentic.SavedSession, error) {
	var none agentic.SavedSession
	if runtime.GOOS == "windows" {
		return none, fmt.Errorf("%w: %s on Windows", agentic.ErrSaveUnsupported, ID)
	}
	dir, err := p.configFolder(at)
	if err != nil {
		return none, err
	}
	sc := &sessionCopy{ctx: ctx}
	record, err := sc.open(r, at.WorkDir)
	if err != nil {
		return none, err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return none, err
	}
	// Every write goes through root, which no link in the folder leads out of.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return none, err
	}
	defer func() { _ = root.Close() }()

	// The files are buffered inside the configuration folder, so installing
	// them is a rename each.
	staging := ".restore-" + rand.Text()
	defer func() { _ = root.RemoveAll(staging) }()
	for _, name := range record.Entries {
		if err := sc.extract(root, name, path.Join(staging, name)); err != nil {
			return none, err
		}
	}
	if err := sc.end(); err != nil {
		return none, err
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if err := record.install(root, staging); err != nil {
		return none, err
	}
	return record.saved(), nil
}

// install replaces the session's files with the staged ones. The transcript goes
// first and comes back last: the CLI resumes nothing without it, so a failure in
// between leaves no session rather than a partial one.
func (r sessionRecord) install(root *os.Root, staging string) error {
	if err := root.RemoveAll(r.transcript()); err != nil {
		return err
	}
	if err := root.RemoveAll(r.filesDir()); err != nil {
		return err
	}
	plans, err := plansOf(root, r.SessionID)
	if err != nil {
		return err
	}
	for _, name := range plans {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	for i := len(r.Entries) - 1; i >= 0; i-- {
		name := r.Entries[i]
		if err := root.MkdirAll(path.Dir(name), 0o700); err != nil {
			return err
		}
		if err := root.Rename(path.Join(staging, name), name); err != nil {
			return err
		}
	}
	return nil
}

// sessionCopy reads a copy's stream. An error in the stream is ErrSessionCopy;
// one in writing its files, or in the context, is not.
type sessionCopy struct {
	ctx  context.Context
	zr   *gzip.Reader
	tr   *tar.Reader
	size int64
}

func (c *sessionCopy) blame(err error) error {
	if ctxErr := c.ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return fmt.Errorf("%w: %w", agentic.ErrSessionCopy, err)
}

// open reads and checks the record.
func (c *sessionCopy) open(r io.Reader, workDir string) (sessionRecord, error) {
	var record sessionRecord
	zr, err := gzip.NewReader(contextReader{c.ctx, r})
	if err != nil {
		return record, c.blame(err)
	}
	c.zr, c.tr = zr, tar.NewReader(zr)

	header, err := c.next(sessionRecordName)
	if err != nil {
		return record, err
	}
	if header.Size > sessionRecordLimit {
		return record, c.blame(errors.New("the record is too large"))
	}
	encoded, err := io.ReadAll(c.tr)
	if err != nil {
		return record, c.blame(err)
	}
	if err := json.Unmarshal(encoded, &record); err != nil {
		return record, c.blame(err)
	}
	return record, record.check(workDir)
}

// next moves to the entry called name, and refuses any other.
func (c *sessionCopy) next(name string) (*tar.Header, error) {
	header, err := c.tr.Next()
	if errors.Is(err, io.EOF) {
		return nil, c.blame(fmt.Errorf("no entry %q: %w", name, io.ErrUnexpectedEOF))
	}
	if err != nil {
		return nil, c.blame(err)
	}
	if header.Name != name || header.Typeflag != tar.TypeReg {
		return nil, c.blame(fmt.Errorf("unexpected entry %q", header.Name))
	}
	return header, nil
}

// extract writes the entry called name to the file dest.
func (c *sessionCopy) extract(root *os.Root, name, dest string) error {
	header, err := c.next(name)
	if err != nil {
		return err
	}
	if header.Size > sessionLimit-c.size {
		return c.blame(fmt.Errorf("the session is larger than %d bytes", sessionLimit))
	}
	c.size += header.Size
	if err := root.MkdirAll(path.Dir(dest), 0o700); err != nil {
		return err
	}
	file, err := root.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, blamingReader{c})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// end checks that nothing follows the last entry. The gzip checksum is at the
// end of the stream, past the end of the tar.
func (c *sessionCopy) end() error {
	header, err := c.tr.Next()
	if err == nil {
		return c.blame(fmt.Errorf("unexpected entry %q", header.Name))
	}
	if !errors.Is(err, io.EOF) {
		return c.blame(err)
	}
	_, err = io.CopyN(io.Discard, c.zr, sessionPaddingLimit)
	if err == nil {
		return c.blame(errors.New("too much data after the last entry"))
	}
	if !errors.Is(err, io.EOF) {
		return c.blame(err)
	}
	return nil
}

// blamingReader reads the current entry. It marks a read error as the copy's, so
// that io.Copy's error tells it from a failure to write.
type blamingReader struct{ c *sessionCopy }

func (r blamingReader) Read(p []byte) (int, error) {
	n, err := r.c.tr.Read(p)
	if err != nil && err != io.EOF {
		err = r.c.blame(err)
	}
	return n, err
}

// contextReader stops reading once the context ends.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
