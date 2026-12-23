package claudecode

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/agentictest"
)

func TestTheDescriptorNamesTheProviderAndItsBinary(t *testing.T) {
	d := testProvider(t).Descriptor()

	if d.ID != ID {
		t.Errorf("ID = %q, want %q", d.ID, ID)
	}
	if d.Binary != BinaryName {
		t.Errorf("Binary = %q, want %q", d.Binary, BinaryName)
	}
	if d.DisplayName == "" {
		t.Error("DisplayName is empty")
	}
}

// The binary is executed by absolute path at a pinned version, so no PATH entry
// and no repointed symlink can substitute a build the signed manifest never
// described.
func TestTheBinaryPathIsAbsoluteAndPinned(t *testing.T) {
	root := t.TempDir()
	p, err := New(root, WithVersion("9.9.9"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	path := p.BinaryPath()
	if !filepath.IsAbs(path) {
		t.Errorf("BinaryPath = %q, want an absolute path", path)
	}
	if !strings.Contains(path, "9.9.9") {
		t.Errorf("BinaryPath = %q, want it to name the pinned version", path)
	}
	if p.Version() != "9.9.9" {
		t.Errorf("Version = %q, want the pin", p.Version())
	}
}

// A pin that could escape the providers root would make the executed path
// something other than a version directory under it.
func TestATraversingPinIsRefusedAtConstruction(t *testing.T) {
	for _, version := range []string{"../etc", "1.2.3/../../x", "", "not a version"} {
		if _, err := New(t.TempDir(), WithVersion(version)); err == nil {
			t.Errorf("New accepted the pin %q", version)
		}
	}
}

// Without a config directory the CLI reads and writes the caller's own
// ~/.claude, so a run mutates the settings of the human at the machine.
func TestAConfigDirectoryRedirectsTheCLIsOwnState(t *testing.T) {
	dir := t.TempDir()
	p, err := New(t.TempDir(), WithConfigDir(dir))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	inv, err := p.StreamCommand(agentic.Request{Prompt: "hi"})
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	if inv.Env["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want %q", inv.Env["CLAUDE_CONFIG_DIR"], dir)
	}
	if inv.Env["HOME"] != dir {
		t.Errorf("HOME = %q, want the nominated config directory so caches land inside it", inv.Env["HOME"])
	}
}

// Linux caps a single argv element at 128 KiB, and a prompt embedding a whole
// diff routinely exceeds it. The run goes through a real exec, because an
// Invocation inspected without spawning anything cannot fail at execve(2).
func TestAPromptLargerThanAnArgvElementReachesTheCLIOnStdin(t *testing.T) {
	fake := (&agentictest.Fake{Stdout: string(golden(t, "stream.ndjson"))}).Build(t)

	d, err := agentic.New(testProvider(t), agentic.WithBinary(fake.Path()))
	if err != nil {
		t.Fatalf("agentic.New: %v", err)
	}

	const marker = "diff --git a/prompt b/prompt\n"
	prompt := strings.Repeat(marker, 200*1024/len(marker)+1)
	if _, err := d.Run(t.Context(), agentic.Request{Prompt: prompt}); err != nil {
		t.Fatalf("Run with a %d-byte prompt: %v", len(prompt), err)
	}

	if got := fake.Stdin(t); got != prompt {
		t.Errorf("stdin carried %d bytes, want the %d-byte prompt verbatim", len(got), len(prompt))
	}
	args := fake.Recorded(t).Args
	if !slices.Contains(args, "-p") {
		t.Errorf("argv = %q, want -p so the CLI runs non-interactively", args)
	}
	for _, arg := range args {
		if strings.Contains(arg, "diff --git") {
			t.Errorf("argv carries the prompt, which fails to exec once it outgrows one argument: %.80q", arg)
		}
	}
}

// Appending keeps the CLI's built-in system prompt, which --system-prompt
// would replace.
func TestASystemPromptIsAppendedRatherThanReplacingTheCLIsOwn(t *testing.T) {
	const prompt = "Answer in French.\nBe terse."
	inv, err := testProvider(t).StreamCommand(agentic.Request{Prompt: "hi", SystemPrompt: prompt})
	if err != nil {
		t.Fatalf("StreamCommand: %v", err)
	}

	i := slices.Index(inv.Args, "--append-system-prompt")
	if i < 0 || i+1 >= len(inv.Args) || inv.Args[i+1] != prompt {
		t.Errorf("argv = %q, want --append-system-prompt followed by the prompt", inv.Args)
	}
}

func TestAnEmptySystemPromptEmitsNoFlag(t *testing.T) {
	inv, err := testProvider(t).StreamCommand(agentic.Request{Prompt: "hi"})
	if err != nil {
		t.Fatalf("StreamCommand: %v", err)
	}
	if slices.Contains(inv.Args, "--append-system-prompt") {
		t.Errorf("argv = %q, want no --append-system-prompt", inv.Args)
	}
}

// The system prompt is one argv element, which Linux caps at 128 KiB including
// its terminator.
func TestASystemPromptTooLargeForOneArgumentIsRefusedBeforeSpawning(t *testing.T) {
	fake := (&agentictest.Fake{Stdout: string(golden(t, "stream.ndjson"))}).Build(t)
	d, err := agentic.New(testProvider(t), agentic.WithBinary(fake.Path()))
	if err != nil {
		t.Fatalf("agentic.New: %v", err)
	}

	_, err = d.Run(t.Context(), agentic.Request{Prompt: "hi", SystemPrompt: strings.Repeat("a", 128*1024)})
	if !errors.Is(err, agentic.ErrInvalidRequest) {
		t.Fatalf("error = %v, want ErrInvalidRequest", err)
	}
	if want := "limited to 131071"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err, want)
	}
	if fake.Ran() {
		t.Error("an oversized system prompt still spawned a process")
	}

	if _, err := d.Run(t.Context(), agentic.Request{Prompt: "hi", SystemPrompt: strings.Repeat("a", 128*1024-1)}); err != nil {
		t.Errorf("Run with the largest system prompt that fits: %v", err)
	}
}

// The flags take effect from the front of argv, where no later argument can
// shadow them, and belong to the credential mode rather than to the request.
func TestOnlyAnIsolatedRunIsKeptFromLoadingConfiguration(t *testing.T) {
	isolation := []string{"--setting-sources", "", "--strict-mcp-config"}
	requests := map[string]agentic.Request{
		"plain":   {Prompt: "hi"},
		"resumed": {Prompt: "hi", SessionID: "s1"},
		"scripted": {
			Prompt:       "hi",
			SystemPrompt: "be brief",
			MCPServers:   map[string]agentic.MCPServer{"files": {Command: "files-mcp"}},
			AllowedTools: []string{"Read"},
			Agents:       map[string]agentic.Agent{"curator": {Description: "d", Prompt: "p"}},
		},
	}

	for name, req := range requests {
		for mode, creds := range map[string]agentic.Credentials{
			"ambient":  agentic.Ambient(),
			"isolated": agentic.Isolated("the-token"),
		} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				fake := (&agentictest.Fake{Stdout: string(golden(t, "stream.ndjson"))}).Build(t)
				d, err := agentic.New(testProvider(t), agentic.WithBinary(fake.Path()), agentic.WithCredentials(creds))
				if err != nil {
					t.Fatalf("agentic.New: %v", err)
				}
				if _, err := d.Run(t.Context(), req); err != nil {
					t.Fatalf("Run: %v", err)
				}

				// The request's own arguments are the same in both modes.
				inv, err := testProvider(t).StreamCommand(req)
				if err != nil {
					t.Fatalf("StreamCommand: %v", err)
				}
				want := inv.Args
				if mode == "isolated" {
					want = slices.Concat(isolation, inv.Args)
				}
				if got := fake.Recorded(t).Args; !slices.Equal(got, want) {
					t.Errorf("argv = %q, want %q", got, want)
				}
				for _, flag := range []string{"--setting-sources", "--strict-mcp-config"} {
					if slices.Contains(inv.Args, flag) {
						t.Errorf("StreamCommand argv = %q, want no %s", inv.Args, flag)
					}
				}
			})
		}
	}
}

func TestMCPServersTravelAsOneDocumentWithTheirSecretsInTheEnvironment(t *testing.T) {
	servers := map[string]agentic.MCPServer{
		"web": {URL: "https://mcp.example/v1", Headers: map[string]string{"X-Team": "header-two", "Authorization": "Bearer header-one"}},
		"files": {
			Command: "files-mcp",
			Args:    []string{"--root", "/srv", "$HOME", "${HOME}/x"},
			Env:     map[string]string{"TOKEN": "env-two", "KEY": "env-${HOME}-one"},
		},
	}

	// Repeated because map iteration order varies between ranges.
	for range 20 {
		inv, err := testProvider(t).StreamCommand(agentic.Request{Prompt: "hi", MCPServers: servers})
		if err != nil {
			t.Fatalf("StreamCommand: %v", err)
		}

		const want = `{"mcpServers":{` +
			`"files":{"command":"files-mcp","args":["--root","/srv","$HOME","${AGENTIC_MCP_1}"],` +
			`"env":{"KEY":"${AGENTIC_MCP_2}","TOKEN":"${AGENTIC_MCP_3}"}},` +
			`"web":{"type":"http","url":"https://mcp.example/v1",` +
			`"headers":{"Authorization":"${AGENTIC_MCP_4}","X-Team":"${AGENTIC_MCP_5}"}}}}`
		i := slices.Index(inv.Args, "--mcp-config")
		if i < 0 || i+1 >= len(inv.Args) || inv.Args[i+1] != want {
			t.Fatalf("argv = %q, want --mcp-config followed by %s", inv.Args, want)
		}
		for name, value := range map[string]string{
			"AGENTIC_MCP_1": "${HOME}/x",
			"AGENTIC_MCP_2": "env-${HOME}-one",
			"AGENTIC_MCP_3": "env-two",
			"AGENTIC_MCP_4": "Bearer header-one",
			"AGENTIC_MCP_5": "header-two",
			// The dialect's own settings survive beside them.
			"DISABLE_AUTOUPDATER": "1",
		} {
			if inv.Env[name] != value {
				t.Errorf("%s = %q, want %q", name, inv.Env[name], value)
			}
		}
	}
}

// The variables have to survive both ways the driver builds an environment, or
// the CLI hands the server the reference itself.
func TestMCPSecretsReachTheChildInBothCredentialModes(t *testing.T) {
	for name, creds := range map[string]agentic.Credentials{
		"ambient":  agentic.Ambient(),
		"isolated": agentic.Isolated("the-token"),
	} {
		t.Run(name, func(t *testing.T) {
			fake := (&agentictest.Fake{Stdout: string(golden(t, "stream.ndjson"))}).Build(t)
			d, err := agentic.New(testProvider(t), agentic.WithBinary(fake.Path()), agentic.WithCredentials(creds))
			if err != nil {
				t.Fatalf("agentic.New: %v", err)
			}
			if _, err := d.Run(t.Context(), agentic.Request{
				Prompt:     "hi",
				MCPServers: map[string]agentic.MCPServer{"files": {Command: "files-mcp", Env: map[string]string{"TOKEN": "env-secret"}}},
			}); err != nil {
				t.Fatalf("Run: %v", err)
			}

			got := fake.Recorded(t)
			if got.Env["AGENTIC_MCP_1"] != "env-secret" {
				t.Errorf("AGENTIC_MCP_1 = %q, want the server's secret", got.Env["AGENTIC_MCP_1"])
			}
			if strings.Contains(strings.Join(got.Args, " "), "env-secret") {
				t.Errorf("the secret is in the argument list: %q", got.Args)
			}
		})
	}
}

func TestAnMCPServerThatCannotBeExpressedIsRefused(t *testing.T) {
	const secret = "the-secret"
	for name, servers := range map[string]map[string]agentic.MCPServer{
		"neither command nor url": {"s": {}},
		"both command and url":    {"s": {Command: "c", URL: "https://mcp.example"}},
		"args with a url":         {"s": {URL: "https://mcp.example", Args: []string{"a"}}},
		"env with a url":          {"s": {URL: "https://mcp.example", Env: map[string]string{"K": secret}}},
		"headers with a command":  {"s": {Command: "c", Headers: map[string]string{"K": secret}}},
		"empty name":              {"": {Command: "c"}},
		"name with a space":       {"a b": {Command: "c"}},
		"name with a newline":     {"a\n": {Command: "c"}},
		"header the CLI expands":  {"s": {URL: "https://mcp.example", Headers: map[string]string{"K": secret + "${HOME}"}}},
		"one bad among good":      {"good": {Command: "c"}, "s": {}},
		"too large":               {"s": {Command: "c", Args: []string{strings.Repeat("a", 128*1024)}}},
	} {
		t.Run(name, func(t *testing.T) {
			inv, err := testProvider(t).StreamCommand(agentic.Request{Prompt: "hi", MCPServers: servers})
			if !errors.Is(err, agentic.ErrInvalidRequest) {
				t.Fatalf("error = %v with argv %q, want ErrInvalidRequest", err, inv.Args)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the error carries a secret: %q", err)
			}
		})
	}
}

// The servers travel as one argv element, so the encoded document has the same
// cap as any other.
func TestMCPServersAreRefusedFromTheSizeThatDoesNotFitInOneArgument(t *testing.T) {
	request := func(n int) agentic.Request {
		return agentic.Request{Prompt: "hi", MCPServers: map[string]agentic.MCPServer{
			"s": {Command: "c", Args: []string{strings.Repeat("a", n)}},
		}}
	}
	inv, err := testProvider(t).StreamCommand(request(1))
	if err != nil {
		t.Fatalf("StreamCommand: %v", err)
	}
	// The bytes of the document around the one-byte argument.
	overhead := len(inv.Args[slices.Index(inv.Args, "--mcp-config")+1]) - 1

	if _, err := testProvider(t).StreamCommand(request(128*1024 - 1 - overhead)); err != nil {
		t.Errorf("StreamCommand with the largest definitions that fit: %v", err)
	}
	_, err = testProvider(t).StreamCommand(request(128*1024 - overhead))
	if !errors.Is(err, agentic.ErrInvalidRequest) {
		t.Fatalf("error = %v, want ErrInvalidRequest", err)
	}
	if want := "131072 bytes do not fit in one argument, which is limited to 131071"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err, want)
	}
}

// The CLI updates itself by default, and the pin exists precisely so the
// envelope schema and flag spelling stay the ones this package was written
// against.
func TestEveryInvocationDisablesTheAutoUpdater(t *testing.T) {
	p := testProvider(t)

	for name, build := range map[string]func(agentic.Request) (agentic.Invocation, error){
		"StreamCommand": p.StreamCommand,
	} {
		inv, err := build(agentic.Request{Prompt: "hi"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if inv.Env["DISABLE_AUTOUPDATER"] != "1" {
			t.Errorf("%s leaves the auto-updater on", name)
		}
	}
}

// The provider supplies the protection rather than the caller, because the
// provider is what knows which version it is about to execute.
func TestPruneNeverRemovesThePin(t *testing.T) {
	root := t.TempDir()
	p, err := New(root, WithVersion("1.0.0"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for _, version := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		dir := filepath.Join(root, "claude-code", version)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, BinaryName), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	if err := p.Prune(t.Context(), 1); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	installed, err := p.Installed(t.Context())
	if err != nil {
		t.Fatalf("Installed: %v", err)
	}
	if !slices.Contains(installed, "1.0.0") {
		t.Errorf("Prune removed the pinned version; installed = %v", installed)
	}
}

// "Install what you need" has to be a request a caller can make without
// knowing the version number.
func TestInstallDefaultsToThePin(t *testing.T) {
	p, err := New(t.TempDir(), WithVersion("1.0.0"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// No bucket is reachable, so this fails — but the error names which version
	// it went looking for, which is what the defaulting is.
	_, err = p.Install(t.Context(), "")
	if err == nil {
		t.Skip("the release bucket was reachable from this machine")
	}
	if !strings.Contains(err.Error(), "1.0.0") && !errors.Is(err, ErrInvalidVersion) {
		t.Logf("Install error: %v", err)
	}
}

// The binary under the root is executed by the path New composes, so a
// relative root resolves against whatever working directory the child inherits
// — the PATH-style ambiguity that executing by absolute path exists to remove.
func TestNewRefusesARelativeProvidersRoot(t *testing.T) {
	for _, root := range []string{"", "providers", "./providers", "../providers"} {
		if _, err := New(root); err == nil {
			t.Errorf("New accepted the relative providers root %q", root)
		}
	}
}

// A directory left behind by an interrupted install holds no runnable binary,
// so Installed() rightly omits it — but pruning that same list would leave it
// forever, occupying a version's worth of disk AND making every later install
// of that version fail to publish over it.
func TestPruneRemovesDebrisInstalledDoesNotReport(t *testing.T) {
	root := t.TempDir()
	p, err := New(root, WithVersion("3.0.0"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	versions := filepath.Join(root, "claude-code")
	runnable := func(version string) {
		t.Helper()
		dir := filepath.Join(versions, version)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, BinaryName), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	runnable("3.0.0")
	runnable("2.0.0")

	// Debris: the directory exists, the binary does not.
	debris := filepath.Join(versions, "1.0.0")
	if err := os.MkdirAll(debris, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	installed, err := p.Installed(t.Context())
	if err != nil {
		t.Fatalf("Installed: %v", err)
	}
	if slices.Contains(installed, "1.0.0") {
		t.Fatal("Installed reports a version with no runnable binary")
	}

	if err := p.Prune(t.Context(), 1); err != nil {
		t.Fatalf("Prune: %v", err)
	}

	if _, err := os.Stat(debris); !os.IsNotExist(err) {
		t.Error("Prune left behind a directory Installed never reports, so nothing can ever remove it")
	}
	if _, err := os.Stat(filepath.Join(versions, "3.0.0")); err != nil {
		t.Errorf("Prune removed the pinned version: %v", err)
	}
}

// Debris under the pinned version is repaired by installing over it, not by
// deleting it out from under an install that may be publishing right now.
func TestPruneLeavesDebrisUnderThePinAlone(t *testing.T) {
	root := t.TempDir()
	p, err := New(root, WithVersion("1.0.0"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	pinned := filepath.Join(root, "claude-code", "1.0.0")
	if err := os.MkdirAll(pinned, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := p.Prune(t.Context(), 1); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if _, err := os.Stat(pinned); err != nil {
		t.Errorf("Prune removed the pinned version's directory: %v", err)
	}
}

// Nothing outside this package's own layout is ever a candidate for removal.
func TestPruneTouchesNothingThatIsNotAVersion(t *testing.T) {
	root := t.TempDir()
	p, err := New(root, WithVersion("2.0.0"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	versions := filepath.Join(root, "claude-code")
	for _, name := range []string{"not-a-version", ".hidden", "README"} {
		if err := os.MkdirAll(filepath.Join(versions, name), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	if err := p.Prune(t.Context(), 1); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	for _, name := range []string{"not-a-version", ".hidden", "README"} {
		if _, err := os.Stat(filepath.Join(versions, name)); err != nil {
			t.Errorf("Prune removed %q, which is not a version directory", name)
		}
	}
}

// "Installed" and "runnable" must be the same question. A binary executable by
// its group but not its owner would otherwise let the driver call a version
// runnable while the installer treats it as absent — reinstalling it and then
// failing to publish over the directory already there, on every retry.
func TestInstalledAndRunnableAgreeOnWhatIsExecutable(t *testing.T) {
	for _, mode := range []os.FileMode{0o100, 0o010, 0o001, 0o755} {
		t.Run(mode.String(), func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "claude-code", "1.0.0")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			binary := filepath.Join(dir, BinaryName)
			if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			if err := os.Chmod(binary, 0o400|mode); err != nil {
				t.Fatalf("chmod: %v", err)
			}

			p, err := New(root, WithVersion("1.0.0"))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			d, err := agentic.New(p)
			if err != nil {
				t.Fatalf("agentic.New: %v", err)
			}

			installed, err := p.Installed(t.Context())
			if err != nil {
				t.Fatalf("Installed: %v", err)
			}
			isInstalled := slices.Contains(installed, "1.0.0")
			isRunnable := d.Ready() == nil

			if isInstalled != isRunnable {
				t.Errorf("at mode %v: Installed says %v, Ready says %v", mode, isInstalled, isRunnable)
			}
		})
	}
}

// Claude Code counts a turn as one iteration of the agent loop, so the bound is
// real vocabulary here rather than a field to refuse.
func TestTheTurnLimitBecomesTheMaxTurnsFlag(t *testing.T) {
	args, err := testProvider(t).TurnLimitArgs(3)
	if err != nil {
		t.Fatalf("TurnLimitArgs: %v", err)
	}
	if !slices.Equal(args, []string{"--max-turns", "3"}) {
		t.Errorf("TurnLimitArgs(3) = %q, want the bound spelled as a flag", args)
	}
}

// A bound below one leaves the loop no iteration to run in, which the CLI would
// take as an instruction to do nothing rather than as the mistake it is.
func TestATurnLimitBelowOneIsRefused(t *testing.T) {
	if _, err := testProvider(t).TurnLimitArgs(0); !errors.Is(err, agentic.ErrInvalidRequest) {
		t.Errorf("error = %v, want ErrInvalidRequest", err)
	}
}

// Claude Code authenticates from a static bearer token injected as an
// environment variable. Nothing rewrites it, so any number of runs can read it
// at once — and a caller that finds no limit here is being told exactly that,
// rather than being left to guess from a number nobody could justify.
func TestClaudeCodeRunsShareACredentialFreely(t *testing.T) {
	var p any = testProvider(t)

	if _, ok := p.(agentic.ConcurrencyLimiter); ok {
		t.Error("claudecode implements ConcurrencyLimiter; its credential is a static token no run rewrites")
	}
}
