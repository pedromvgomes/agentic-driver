package agentic

import "errors"

// The sentinels a caller matches with errors.Is. They divide every failure into
// the two answers a caller actually acts on: the CLI could not be run, or the
// CLI ran and said no.
var (
	// ErrProviderUnavailable means the invocation could not be carried out, or
	// could not be understood. A missing binary, a timeout, a crash and
	// unparseable output all land here: none of them is a statement about the
	// request or the credential.
	ErrProviderUnavailable = errors.New("provider unavailable")

	// ErrInvalidRequest means the provider refused to build a command from the
	// Request. No process is started.
	ErrInvalidRequest = errors.New("invalid request")

	// ErrIsolationUnsupported means Isolated credentials were asked of a
	// provider that does not implement Isolator, so there is no vocabulary for
	// constructing an environment that carries the token.
	ErrIsolationUnsupported = errors.New("provider does not support isolated credentials")

	// ErrResumeUnsupported means Request.SessionID was set on a provider that
	// does not implement Resumer. Silently dropping the field would start a
	// fresh session and answer as though the history had been read.
	ErrResumeUnsupported = errors.New("provider does not support resuming a session")

	// ErrAgentsUnsupported means Request.Agents was set on a provider that does
	// not implement AgentDefiner. Dropping the roster leaves a run that answers
	// the prompt itself instead of delegating, and says so nowhere.
	ErrAgentsUnsupported = errors.New("provider does not support defining agents")

	// ErrPermissionsUnsupported means Request.AllowedTools or
	// Request.PermissionMode was set on a provider that does not implement
	// Permitter. Dropping either widens what the run may do, so the silent
	// failure runs with more authority than was asked for, never less.
	ErrPermissionsUnsupported = errors.New("provider does not support scripted permissions")

	// ErrDisallowUnsupported means Request.DisallowedTools was set on a
	// provider that does not implement Disallower. Dropping the list widens
	// what the run may do, so the silent failure runs with more authority than
	// was asked for, never less.
	ErrDisallowUnsupported = errors.New("provider does not support disallowing tools")

	// ErrSystemPromptUnsupported means Request.SystemPrompt was set on a
	// provider that does not implement SystemPrompter. Dropping it leaves a run
	// that answers without the instructions it was meant to answer under.
	ErrSystemPromptUnsupported = errors.New("provider does not support appending a system prompt")

	// ErrMCPUnsupported means Request.MCPServers was set on a provider that does
	// not implement MCPConfigurer. Dropping the servers leaves a run that
	// answers without the tools it was given, and says so nowhere.
	ErrMCPUnsupported = errors.New("provider does not support defining MCP servers")

	// ErrTurnLimitUnsupported means Request.MaxTurns was set on a provider that
	// does not implement TurnLimiter. Dropping the bound leaves the loop to run
	// as long as the CLI's own default allows, while the caller believes a cap
	// was applied.
	ErrTurnLimitUnsupported = errors.New("provider does not support bounding the agent loop")

	// ErrSchemaUnsupported means Request.Schema was set on a provider that does
	// not implement SchemaConstrainer. Dropping the schema leaves a run that
	// answers in prose while the caller waits to unmarshal it, and the reply
	// says nothing about the constraint having been skipped.
	ErrSchemaUnsupported = errors.New("provider does not support constraining output to a schema")

	// ErrSaveUnsupported means a session was to be saved or restored with a
	// provider that does not implement SessionSaver.
	ErrSaveUnsupported = errors.New("provider does not support saving a session")

	// ErrSessionNotFound means there is no session under the id to save, or none
	// the CLI can resume. It is not an ErrProviderUnavailable.
	ErrSessionNotFound = errors.New("session not found")

	// ErrSessionCopy means a saved session's stream is damaged, incomplete or
	// another provider's.
	ErrSessionCopy = errors.New("unusable session copy")

	// ErrWorkDirMismatch means the working copy is missing, or is at another
	// path than the one the session was saved at.
	ErrWorkDirMismatch = errors.New("working directory mismatch")

	// ErrInstallUnsupported means the provider vendors no binary, so there is
	// nothing for Install to fetch.
	ErrInstallUnsupported = errors.New("provider installs nothing")

	// ErrProvenanceUnsupported means the provider does not verify a publisher's
	// signature over the binary it runs. A provider that pins a version still
	// lands here: a committed digest settles WHICH bytes run, and says nothing
	// about who built them.
	ErrProvenanceUnsupported = errors.New("provider verifies no publisher signature")
)
