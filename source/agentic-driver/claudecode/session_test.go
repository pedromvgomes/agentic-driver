//go:build unix

package claudecode

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
)

const (
	testSession = "0f8c2a4e-1111-4222-8333-444455556666"
	testWorkDir = "/work/my_repo.v2"
	testFolder  = "-work-my-repo-v2"

	testTranscript = "projects/" + testFolder + "/" + testSession + ".jsonl"
	testFiles      = "projects/" + testFolder + "/" + testSession + "/"
	testPlan       = "plans/calm-river-of-" + testSession + ".md"
)

// sessionFiles is every kind of file a copy holds.
func sessionFiles() map[string]string {
	return map[string]string{
		testTranscript:                            "{\"type\":\"user\"}\n",
		testFiles + "subagents/agent-1.jsonl":     "sub-agent",
		testFiles + "subagents/agent-1.meta.json": "{}",
		testFiles + "tool-results/out.txt":        "large output",
		testFiles + "workflows/a/b.json":          "",
		testPlan:                                  "# Plan",
	}
}

// otherFiles is what the configuration folder holds that no copy may.
func otherFiles() map[string]string {
	return map[string]string{
		".credentials.json":                             "secret",
		".claude.json":                                  "{}",
		"settings.json":                                 "{}",
		"history.jsonl":                                 "history",
		"plans/other.md":                                "plan",
		"plans/x-of-other.md":                           "plan",
		"file-history/" + testSession + "/a@v1":         "content",
		"session-env/" + testSession + "/hook.sh":       "env",
		"projects/" + testFolder + "/memory/MEMORY.md":  "memory",
		"projects/" + testFolder + "/other.jsonl":       "other session",
		"projects/" + testFolder + "/other/x":           "other session",
		"projects/-elsewhere/" + testSession + ".jsonl": "same id, other folder",
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// readFiles returns every file under dir, and fails on anything but a file or a
// folder.
func readFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			t.Errorf("%s is not a regular file", name)
			return nil
		}
		body, err := os.ReadFile(name)
		rel, _ := filepath.Rel(dir, name)
		files[rel] = string(body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func union(a, b map[string]string) map[string]string {
	all := maps.Clone(a)
	maps.Copy(all, b)
	return all
}

func providerAt(t *testing.T, configDir string) *Provider {
	t.Helper()
	p, err := New(t.TempDir(), WithConfigDir(configDir))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func at(id string) agentic.SessionLocation {
	return agentic.SessionLocation{SessionID: id, WorkDir: testWorkDir}
}

type tarEntry struct {
	tar.Header
	body string
}

func file(name, body string) tarEntry {
	return tarEntry{tar.Header{Name: name, Mode: 0o600, Size: int64(len(body))}, body}
}

func testRecord(entries ...string) sessionRecord {
	return sessionRecord{Provider: ID, SessionID: testSession, WorkDir: testWorkDir, Folder: testFolder, Entries: entries}
}

// copyOf builds a copy that holds the record and then the entries as given.
func copyOf(t *testing.T, record sessionRecord, entries ...tarEntry) []byte {
	t.Helper()
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	return archive(t, append([]tarEntry{file(sessionRecordName, string(encoded))}, entries...)...)
}

func archive(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tw := tar.NewWriter(zw)
	complete := true
	for _, entry := range entries {
		if err := tw.WriteHeader(&entry.Header); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, entry.body); err != nil {
			t.Fatal(err)
		}
		complete = complete && int64(len(entry.body)) == entry.Size
	}
	// A header that announces more than its body cannot be closed.
	if err := tw.Close(); err != nil && complete {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestASavedSessionIsRestoredIntoAnotherFolder(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "not", "there")
	writeFiles(t, from, union(sessionFiles(), otherFiles()))

	var stream bytes.Buffer
	saved, err := providerAt(t, from).SaveSession(t.Context(), at(testSession), &stream)
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	want := agentic.SavedSession{SessionID: testSession, WorkDir: testWorkDir, CLIVersion: PinnedVersion}
	if saved != want {
		t.Errorf("SaveSession = %+v, want %+v", saved, want)
	}

	restored, err := providerAt(t, to).RestoreSession(t.Context(), at(""), &stream)
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	if restored != want {
		t.Errorf("RestoreSession = %+v, want %+v", restored, want)
	}
	if got := readFiles(t, to); !maps.Equal(got, sessionFiles()) {
		t.Errorf("restored %q, want %q", got, sessionFiles())
	}
	err = filepath.WalkDir(to, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		perm := fs.FileMode(0o600)
		if entry.IsDir() {
			perm = 0o700
		}
		if info.Mode().Perm() != perm {
			t.Errorf("%s has mode %v, want %v", name, info.Mode().Perm(), perm)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestARestoreReplacesTheSessionAndNothingElse(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	writeFiles(t, from, sessionFiles())
	writeFiles(t, to, otherFiles())
	writeFiles(t, to, map[string]string{
		testTranscript:                            "older",
		testFiles + "subagents/stale.jsonl":       "stale",
		"plans/stale-of-" + testSession + ".md":   "stale",
		testFiles + "subagents/agent-1.meta.json": "older",
	})

	var stream bytes.Buffer
	if _, err := providerAt(t, from).SaveSession(t.Context(), at(testSession), &stream); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if _, err := providerAt(t, to).RestoreSession(t.Context(), at(""), &stream); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	if got, want := readFiles(t, to), union(sessionFiles(), otherFiles()); !maps.Equal(got, want) {
		t.Errorf("the folder holds %q, want %q", got, want)
	}
}

// A link in the session's place points at a file the restore must not touch.
func TestARestoreReplacesALinkRatherThanFollowingIt(t *testing.T) {
	to, outside := t.TempDir(), t.TempDir()
	writeFiles(t, outside, map[string]string{"kept": "kept", "x": "kept"})
	writeFiles(t, to, map[string]string{"projects/" + testFolder + "/other.jsonl": "other"})
	for name, target := range map[string]string{
		testTranscript:                     filepath.Join(outside, "kept"),
		strings.TrimSuffix(testFiles, "/"): outside,
	} {
		if err := os.Symlink(target, filepath.Join(to, name)); err != nil {
			t.Fatal(err)
		}
	}

	stream := copyOf(t, testRecord(testTranscript, testFiles+"x"), file(testTranscript, "new"), file(testFiles+"x", "new"))
	if _, err := providerAt(t, to).RestoreSession(t.Context(), at(""), bytes.NewReader(stream)); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	if got := readFiles(t, outside); got["kept"] != "kept" || got["x"] != "kept" {
		t.Errorf("the restore wrote through a link: %q", got)
	}
	if got := readFiles(t, to); got[testTranscript] != "new" || got[testFiles+"x"] != "new" {
		t.Errorf("restored %q", got)
	}
}

func TestAnUnusableSessionCopyChangesNothing(t *testing.T) {
	const evil = "evil"
	transcript := file(testTranscript, "new")
	// listed is a copy whose record lists an extra entry and which holds it.
	listed := func(name string) []byte {
		return copyOf(t, testRecord(testTranscript, name), transcript, file(name, evil))
	}
	typed := func(kind byte, link string) []byte {
		name := testFiles + "x"
		return copyOf(t, testRecord(testTranscript, name), transcript,
			tarEntry{Header: tar.Header{Name: name, Typeflag: kind, Linkname: link}})
	}
	edited := func(edit func(*sessionRecord)) []byte {
		r := testRecord(testTranscript)
		edit(&r)
		if r.Entries[0] == testTranscript {
			r.Entries[0] = r.transcript()
		}
		return copyOf(t, r, file(r.Entries[0], evil))
	}
	good := copyOf(t, testRecord(testTranscript), transcript)
	flipped := bytes.Clone(good)
	flipped[len(flipped)-5] ^= 0xff // in the gzip checksum
	huge := func(size int64) tarEntry {
		return tarEntry{Header: tar.Header{Name: testFiles + "x", Size: size}}
	}

	for name, tc := range map[string]struct {
		stream []byte
		want   error
	}{
		"empty":                     {nil, agentic.ErrSessionCopy},
		"not gzip":                  {[]byte("not a copy at all"), agentic.ErrSessionCopy},
		"truncated":                 {good[:len(good)/2], agentic.ErrSessionCopy},
		"no trailer":                {good[:len(good)-8], agentic.ErrSessionCopy},
		"bad checksum":              {flipped, agentic.ErrSessionCopy},
		"no record":                 {archive(t, transcript), agentic.ErrSessionCopy},
		"record not json":           {archive(t, file(sessionRecordName, "{")), agentic.ErrSessionCopy},
		"record too large":          {archive(t, tarEntry{Header: tar.Header{Name: sessionRecordName, Size: sessionRecordLimit + 1}}), agentic.ErrSessionCopy},
		"no entries":                {copyOf(t, testRecord()), agentic.ErrSessionCopy},
		"missing entry":             {copyOf(t, testRecord(testTranscript, testPlan), transcript), agentic.ErrSessionCopy},
		"unlisted entry":            {copyOf(t, testRecord(testTranscript), transcript, file(testPlan, evil)), agentic.ErrSessionCopy},
		"entry listed twice":        {copyOf(t, testRecord(testTranscript, testPlan, testPlan), transcript, file(testPlan, evil), file(testPlan, evil)), agentic.ErrSessionCopy},
		"entry inside another":      {copyOf(t, testRecord(testTranscript, testFiles+"a/b", testFiles+"a"), transcript, file(testFiles+"a/b", evil), file(testFiles+"a", evil)), agentic.ErrSessionCopy},
		"trailing data":             {copyOf(t, testRecord(testTranscript), transcript, file("x", strings.Repeat("x", 1<<20))), agentic.ErrSessionCopy},
		"absolute path":             {listed("/etc/evil"), agentic.ErrSessionCopy},
		"parent path":               {listed("../evil"), agentic.ErrSessionCopy},
		"path out of the files":     {listed(testFiles + "../../../settings.json"), agentic.ErrSessionCopy},
		"path out of plans":         {listed("plans/../x-of-" + testSession + ".md"), agentic.ErrSessionCopy},
		"folder under plans":        {listed("plans/a/x-of-" + testSession + ".md"), agentic.ErrSessionCopy},
		"settings":                  {listed("settings.json"), agentic.ErrSessionCopy},
		"credentials":               {listed(".credentials.json"), agentic.ErrSessionCopy},
		"project memory":            {listed("projects/" + testFolder + "/memory/MEMORY.md"), agentic.ErrSessionCopy},
		"another session":           {listed("projects/" + testFolder + "/other.jsonl"), agentic.ErrSessionCopy},
		"another session's files":   {listed("projects/" + testFolder + "/other/x"), agentic.ErrSessionCopy},
		"another session's plan":    {listed("plans/x-of-other.md"), agentic.ErrSessionCopy},
		"another project":           {listed("projects/-elsewhere/" + testSession + ".jsonl"), agentic.ErrSessionCopy},
		"symlink":                   {typed(tar.TypeSymlink, "/etc/passwd"), agentic.ErrSessionCopy},
		"hard link":                 {typed(tar.TypeLink, "settings.json"), agentic.ErrSessionCopy},
		"folder":                    {typed(tar.TypeDir, ""), agentic.ErrSessionCopy},
		"fifo":                      {typed(tar.TypeFifo, ""), agentic.ErrSessionCopy},
		"over the limit":            {copyOf(t, testRecord(testTranscript, testFiles+"x"), transcript, huge(sessionLimit)), agentic.ErrSessionCopy},
		"far over the limit":        {copyOf(t, testRecord(testTranscript, testFiles+"x"), transcript, huge(math.MaxInt64)), agentic.ErrSessionCopy},
		"another provider":          {edited(func(r *sessionRecord) { r.Provider = "codex" }), agentic.ErrSessionCopy},
		"id with a path":            {edited(func(r *sessionRecord) { r.SessionID = "../../x" }), agentic.ErrSessionCopy},
		"empty id":                  {edited(func(r *sessionRecord) { r.SessionID = "" }), agentic.ErrSessionCopy},
		"id of the memory folder":   {edited(func(r *sessionRecord) { r.SessionID = "Memory" }), agentic.ErrSessionCopy},
		"folder with a path":        {edited(func(r *sessionRecord) { r.Folder = "../projects/" + testFolder }), agentic.ErrSessionCopy},
		"folder of another place":   {edited(func(r *sessionRecord) { r.Folder = "-elsewhere" }), agentic.ErrSessionCopy},
		"another working directory": {edited(func(r *sessionRecord) { r.WorkDir = "/work/my-repo-v2" }), agentic.ErrWorkDirMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			before := union(sessionFiles(), otherFiles())
			writeFiles(t, dir, before)

			_, err := providerAt(t, dir).RestoreSession(t.Context(), at(""), bytes.NewReader(tc.stream))
			if !errors.Is(err, tc.want) {
				t.Errorf("RestoreSession = %v, want %v", err, tc.want)
			}
			if got := readFiles(t, dir); !maps.Equal(got, before) {
				t.Errorf("the folder holds %q, want it unchanged", got)
			}
		})
	}
}

// The control for the refusals: the same builder makes a copy that restores.
func TestAnEditedCopyIsOtherwiseUsable(t *testing.T) {
	dir := t.TempDir()
	stream := copyOf(t, testRecord(testTranscript, testPlan), file(testTranscript, "new"), file(testPlan, "plan"))
	if _, err := providerAt(t, dir).RestoreSession(t.Context(), at(""), bytes.NewReader(stream)); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
}

func TestACancelledRestoreDoesNotBlameTheCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stream := copyOf(t, testRecord(testTranscript), file(testTranscript, "new"))
	_, err := providerAt(t, t.TempDir()).RestoreSession(ctx, at(""), bytes.NewReader(stream))
	if !errors.Is(err, context.Canceled) || errors.Is(err, agentic.ErrSessionCopy) {
		t.Errorf("RestoreSession = %v, want only context.Canceled", err)
	}
}

func TestASessionThatIsNotThereIsNotFound(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, otherFiles())
	for name, config := range map[string]string{
		"no session": dir,
		"no folder":  filepath.Join(dir, "missing"),
		"empty":      t.TempDir(),
	} {
		t.Run(name, func(t *testing.T) {
			var w bytes.Buffer
			_, err := providerAt(t, config).SaveSession(t.Context(), at(testSession), &w)
			if !errors.Is(err, agentic.ErrSessionNotFound) || w.Len() != 0 {
				t.Errorf("SaveSession = %v after %d bytes, want ErrSessionNotFound and none", err, w.Len())
			}
		})
	}
}

func TestSavingRefusesAnIDThatNamesNoSession(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, union(otherFiles(), map[string]string{"projects/" + testFolder + "/memory.jsonl": ""}))
	for _, id := range []string{"", ".", "../x", "a/b", "a\n", "memory", "MEMORY"} {
		if _, err := providerAt(t, dir).SaveSession(t.Context(), at(id), io.Discard); !errors.Is(err, agentic.ErrSessionCopy) {
			t.Errorf("SaveSession(%q) = %v, want ErrSessionCopy", id, err)
		}
	}
}

func TestSavingFailsOnAFileItCannotCopy(t *testing.T) {
	link := func(name string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(dir, ".credentials.json"), filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The target is relative and stays inside the configuration folder, so
	// os.Root follows it.
	moved := func(name, to string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) {
			from, dest := filepath.Join(dir, name), filepath.Join(dir, to)
			if err := os.Rename(from, dest); err != nil {
				t.Fatal(err)
			}
			target, err := filepath.Rel(filepath.Dir(from), dest)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, from); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, spoil := range map[string]func(t *testing.T, dir string){
		"linked transcript": link(testTranscript),
		"linked file":       link(testFiles + "tool-results/linked.txt"),
		"linked folder":     link(strings.TrimSuffix(testFiles, "/")),
		"linked plan":       link(testPlan),
		"files folder linked within the config folder": moved(strings.TrimSuffix(testFiles, "/"), "elsewhere"),
		"project folder linked to a sibling":           moved("projects/"+testFolder, "projects/sibling"),
		"over the limit": func(t *testing.T, dir string) {
			if err := os.Truncate(filepath.Join(dir, testFiles+"tool-results/out.txt"), sessionLimit); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, union(sessionFiles(), otherFiles()))
			spoil(t, dir)
			var w bytes.Buffer
			if _, err := providerAt(t, dir).SaveSession(t.Context(), at(testSession), &w); err == nil || w.Len() != 0 {
				t.Errorf("SaveSession = %v after %d bytes, want an error and none", err, w.Len())
			}
		})
	}
}

func TestTheProjectFolderIsTheOneTheCLINames(t *testing.T) {
	long := "/" + strings.Repeat("a", 250)
	cut := "-" + strings.Repeat("a", 199)
	for _, tc := range []struct {
		workDir, folder string
		want            bool
	}{
		{testWorkDir, testFolder, true},
		{testWorkDir, testFolder + "-x1", false},
		{testWorkDir, strings.ToUpper(testFolder), false},
		{"/caf\u00e9/\U0001F600", "-caf----", true}, // a character outside the BMP is two units
		{"/" + strings.Repeat("a", 199), cut, true},
		{long, cut + "-1x2y3z", true},
		{long, cut, false},
		{long, cut + "-", false},
		{long, cut + "-a/b", false},
		{long, cut + "-..", false},
		{long, "-" + strings.Repeat("a", 250), false},
	} {
		if got := isProjectFolder(tc.folder, tc.workDir); got != tc.want {
			t.Errorf("isProjectFolder(%q, %q) = %v, want %v", tc.folder, tc.workDir, got, tc.want)
		}
	}
}

func TestASessionInALongWorkingDirectoryKeepsItsFolder(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	location := agentic.SessionLocation{SessionID: testSession, WorkDir: "/" + strings.Repeat("a", 250)}
	folder := "projects/-" + strings.Repeat("a", 199) + "-1x2y3z"
	want := map[string]string{folder + "/" + testSession + ".jsonl": "session"}
	writeFiles(t, from, want)

	var stream bytes.Buffer
	if _, err := providerAt(t, from).SaveSession(t.Context(), location, &stream); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if _, err := providerAt(t, to).RestoreSession(t.Context(), location, &stream); err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	if got := readFiles(t, to); !maps.Equal(got, want) {
		t.Errorf("restored %q, want %q", got, want)
	}

	// Two folders share the cut name, and nothing here tells which is the
	// working directory's.
	writeFiles(t, from, map[string]string{folder + "9/" + testSession + ".jsonl": "another"})
	if _, err := providerAt(t, from).SaveSession(t.Context(), location, io.Discard); err == nil {
		t.Error("SaveSession chose between two project folders")
	}
}

func TestTheConfigurationFolderIsTheOneARunUses(t *testing.T) {
	for _, tc := range []struct {
		name, option string
		env          []string
		want         string
	}{
		{"option", "/option", []string{"CLAUDE_CONFIG_DIR=/env", "HOME=/home"}, "/option"},
		{"variable", "", []string{"CLAUDE_CONFIG_DIR=/env", "HOME=/home"}, "/env"},
		{"home", "", []string{"HOME=/home"}, "/home/.claude"},
		{"last value", "", []string{"CLAUDE_CONFIG_DIR=/a", "HOME=/home", "CLAUDE_CONFIG_DIR=/b"}, "/b"},
		{"relative", "conf", nil, testWorkDir + "/conf"},
		{"none", "", []string{"PATH=/bin"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := providerAt(t, tc.option)
			location := agentic.SessionLocation{SessionID: testSession, WorkDir: testWorkDir, Env: tc.env}
			got, err := p.configFolder(location)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("configFolder = %q, %v, want %q", got, err, tc.want)
			}
			if tc.want != "" {
				return
			}
			if _, err := p.SaveSession(t.Context(), location, io.Discard); err == nil {
				t.Error("SaveSession succeeded")
			}
			if _, err := p.RestoreSession(t.Context(), location, strings.NewReader("")); err == nil {
				t.Error("RestoreSession succeeded")
			}
		})
	}
}

func TestAProviderOnPathReportsTheVersionItsCLIPrints(t *testing.T) {
	config := t.TempDir()
	workDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, _ := projectFolderPrefix(workDir)
	writeFiles(t, config, map[string]string{"projects/" + folder + "/" + testSession + ".jsonl": "session"})
	location := agentic.SessionLocation{SessionID: testSession, WorkDir: workDir, Env: []string{"PATH=/usr/bin:/bin", "ONLY_THERE=yes"}}
	p, err := NewOnPath(WithConfigDir(config))
	if err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct{ script, want string }{
		"answers":        {`[ "$*" = --version ] && [ "$ONLY_THERE" = yes ] && [ "$DISABLE_AUTOUPDATER" = 1 ] && echo "9.8.7 (Claude Code)"`, "9.8.7"},
		"fails":          {"echo 9.8.7; exit 1", ""},
		"prints nothing": {"exit 0", ""},
		"no binary":      {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			write := func(path, script string) {
				if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			location := location
			if tc.script != "" {
				location.Binary = filepath.Join(t.TempDir(), "pinned")
				write(location.Binary, tc.script)
			}
			// The claude on PATH is not the one the driver runs.
			bin := t.TempDir()
			ran := filepath.Join(bin, "ran")
			write(filepath.Join(bin, BinaryName), ": > '"+ran+"'; echo 6.6.6")
			t.Setenv("PATH", bin)

			var stream bytes.Buffer
			saved, err := p.SaveSession(t.Context(), location, &stream)
			if err != nil || saved.CLIVersion != tc.want {
				t.Fatalf("SaveSession = %+v, %v, want version %q", saved, err, tc.want)
			}
			if _, err := os.Stat(ran); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the claude on PATH was run: %v", err)
			}
			// The version is the one that saved, whatever runs now.
			location.Binary = ""
			restored, err := p.RestoreSession(t.Context(), location, &stream)
			if err != nil || restored != saved {
				t.Errorf("RestoreSession = %+v, %v, want %+v", restored, err, saved)
			}
		})
	}
}

// A save that stops part-way has written something, and it must not restore.
func TestAFailedSaveLeavesNoUsableCopy(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, sessionFiles())
	p := providerAt(t, dir)
	var whole bytes.Buffer
	if _, err := p.SaveSession(t.Context(), at(testSession), &whole); err != nil {
		t.Fatal(err)
	}
	for _, room := range []int{0, 10, whole.Len() / 2, whole.Len() - 1} {
		w := &shortWriter{room: room}
		if _, err := p.SaveSession(t.Context(), at(testSession), w); !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("SaveSession with room for %d = %v, want the writer's error", room, err)
		}
		if _, err := p.RestoreSession(t.Context(), at(""), bytes.NewReader(w.got)); !errors.Is(err, agentic.ErrSessionCopy) {
			t.Errorf("RestoreSession of %d bytes = %v, want ErrSessionCopy", room, err)
		}
	}
	if got := readFiles(t, dir); !maps.Equal(got, sessionFiles()) {
		t.Errorf("the session is %q, want it unchanged", slices.Collect(maps.Keys(got)))
	}
}

type shortWriter struct {
	room int
	got  []byte
}

func (w *shortWriter) Write(p []byte) (int, error) {
	n := min(len(p), w.room-len(w.got))
	w.got = append(w.got, p[:n]...)
	if n < len(p) {
		return n, io.ErrShortWrite
	}
	return n, nil
}
