package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	agentic "go.pedromvgomes.dev/agentic-driver"
)

// envelope is the part of `claude -p … --output-format json` this package
// reads. Every other field of a real envelope is deliberately left undecoded:
// modelling them would make each release's additions a breaking change here.
//
// subtype is captured only to be reported. It must never be the thing keyed on:
// a rejected token returns subtype "success" ALONGSIDE is_error true and
// api_error_status 401.
type envelope struct {
	Type           string `json:"type"`
	IsError        bool   `json:"is_error"`
	APIErrorStatus int    `json:"api_error_status"`
	Subtype        string `json:"subtype"`
	Result         string `json:"result"`
	SessionID      string `json:"session_id"`
	// StructuredOutput is the answer to a run that carried --json-schema. It is
	// ABSENT, not null and not empty, on a run that gave up on the shape — and
	// that run reports is_error false with subtype "success", so its presence
	// is the only thing that says the constraint held.
	StructuredOutput json.RawMessage `json:"structured_output"`
	// StartupFailureReason names why the CLI ran no turn at all. It sits beside
	// an errors list of prose, which is never read.
	StartupFailureReason string  `json:"startup_failure_reason"`
	NumTurns             int     `json:"num_turns"`
	TotalCostUSD         float64 `json:"total_cost_usd"`
	Usage                struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
	ModelUsage map[string]struct {
		CanonicalModel           string `json:"canonicalModel"`
		InputTokens              int    `json:"inputTokens"`
		CacheReadInputTokens     int    `json:"cacheReadInputTokens"`
		CacheCreationInputTokens int    `json:"cacheCreationInputTokens"`
	} `json:"modelUsage"`
}

// completed reports whether this document is a finished turn at all.
//
// Positive evidence is required, not merely the absence of is_error. Every
// field above is optional to a JSON decoder, so `null`, `{}` and a document
// like {"type":"error", …} all decode successfully into a zero value — and a
// zero value has IsError false. Reading that as success reports a run that
// produced no answer whatsoever as a clean one.
func (e envelope) completed() bool {
	return e.Type == "result" || e.Subtype != "" || e.SessionID != ""
}

// model is the model that answered the turn.
//
// The envelope has no field for it: modelUsage is keyed by every model the run
// touched, and a turn on one model still bills a little Haiku for the CLI's own
// housekeeping. The main model is the one that read the conversation — its
// input plus cache is the whole context, while an auxiliary call carries a few
// hundred tokens and no cache at all.
//
// The canonical name is preferred over the key, which carries a context-window
// suffix ("claude-opus-5[1m]") that is a billing detail rather than a model.
func (e envelope) model() string {
	// The winning KEY is tracked, not the name it projects to. Comparing a
	// candidate key against an already-projected canonical name would make the
	// tie-break depend on Go's randomised map iteration — the very thing it is
	// here to remove.
	var winner string
	most := -1

	for key, usage := range e.ModelUsage {
		total := usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
		if total > most || (total == most && key < winner) {
			most, winner = total, key
		}
	}
	if winner == "" {
		return ""
	}

	// Starting from -1 rather than 0 means an envelope whose entries all report
	// zero input still names the model that produced it, instead of answering
	// as though no model had been involved.
	if canonical := e.ModelUsage[winner].CanonicalModel; canonical != "" {
		return canonical
	}
	return winner
}

// Parse turns one finished invocation into a Result.
//
// The exit code is not consulted. Claude Code exits non-zero for a rejected
// credential and for a turn limit alike, and in both cases the envelope on
// stdout is the more precise answer — the code adds nothing the body does not
// already say.
//
// Two cases are errors. An exit code without a readable envelope is a failure of
// the run rather than a verdict about it. An envelope saying the session to
// resume was not found is ErrSessionNotFound: no turn was run, so there is no
// verdict to return.
func (p *dialect) Parse(stdout, stderr []byte, code int) (agentic.Result, error) {
	var env envelope
	if err := json.Unmarshal(stdout, &env); err != nil || !env.completed() {
		return agentic.Result{}, unreadable(stdout, stderr, code)
	}
	if env.StartupFailureReason == "resume_target_not_found" {
		return agentic.Result{}, fmt.Errorf("%w: %s", agentic.ErrSessionNotFound, env.SessionID)
	}

	return agentic.Result{
		Text:       p.text(env),
		Structured: env.StructuredOutput,
		SessionID:  env.SessionID,
		Model:      env.model(),
		Turns:      env.NumTurns,
		IsError:    env.IsError,
		Blocked:    env.blocked(),
		Usage: agentic.Usage{
			InputTokens:         env.Usage.InputTokens,
			OutputTokens:        env.Usage.OutputTokens,
			CacheReadTokens:     env.Usage.CacheReadInputTokens,
			CacheCreationTokens: env.Usage.CacheCreationInputTokens,
			CostUSD:             env.TotalCostUSD,
		},
	}, nil
}

// DetectableBlocks names the reasons this dialect can recognise.
//
// Both, because both arrive as an HTTP status in a field of the envelope that is
// already decoded. A status is wire contract: it is the same integer whatever
// the CLI's message says, in whatever language it says it.
func (p *dialect) DetectableBlocks() []agentic.BlockReason {
	return []agentic.BlockReason{agentic.BlockExhausted, agentic.BlockRejected}
}

// blocked reads the envelope's api_error_status as a block, or nil.
//
// The status is the whole signal. Claude Code reports a blocked run the way it
// reports a rejected token — subtype "success", is_error true, and the status in
// api_error_status — so neither the subtype nor the exit code separates them, and
// the human-readable result is display copy that is localised and rewritten
// between releases. Keying on the prose would produce a dialect that recognises
// exactly the wording it was written against.
//
// is_error is required alongside it. The field is documented as carrying the
// status of an API error, so a status present on a turn the CLI did not call a
// failure is not a statement that the run was refused.
//
// A status this does not model is not a block. It is left as the ordinary bad
// verdict it already was, which correctly tells a caller not to route on it.
func (e envelope) blocked() *agentic.Block {
	if !e.IsError {
		return nil
	}

	// No reset time accompanies either status. The envelope has no field for
	// one: Claude Code reports its window resets on the status line, which is a
	// channel a scripted run never reads. A zero ResetsAt is the honest answer,
	// and Reason already says whether the block lifts on a clock at all.
	switch e.APIErrorStatus {
	case 429:
		return &agentic.Block{Reason: agentic.BlockExhausted}
	case 401:
		return &agentic.Block{Reason: agentic.BlockRejected}
	}
	return nil
}

// text is the agent's answer, or the explanation for why there is none.
//
// A turn stopped by its limit carries a null result, so keying only on the
// result field would report a failed run as an empty success. The subtype is
// the only thing that says what happened, which is why it is rendered here even
// though it is never used to decide whether the run failed.
func (p *dialect) text(env envelope) string {
	if env.Result != "" {
		return env.Result
	}
	if env.IsError && env.Subtype != "" {
		return "claude ended the turn: " + env.Subtype
	}
	return ""
}

// isPayload reports whether structured_output carries an answer.
//
// The field is absent on a run that gave up on the shape. A JSON null is not an
// answer either: a caller unmarshalling it gets the zero value of whatever it
// decoded into and no sign that anything went wrong, which is precisely the
// outcome the schema was there to rule out.
func isPayload(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// unreadable explains a run whose stdout is not an envelope.
//
// Everything it can observe means the same thing: the invocation could not be
// understood, so nothing here is a statement about the request. stderr carries
// the CLI's own explanation and is what makes a usage error diagnosable —
// `claude` prints "error: unknown option '--x'" there and nothing at all on
// stdout.
func unreadable(stdout, stderr []byte, code int) error {
	if msg := strings.TrimSpace(string(stderr)); msg != "" {
		return fmt.Errorf("exited %d without an envelope: %s", code, msg)
	}
	if len(strings.TrimSpace(string(stdout))) == 0 {
		return fmt.Errorf("exited %d and printed nothing", code)
	}
	return fmt.Errorf("exited %d and printed output that is not a result envelope", code)
}

// streamEvent is the part of one stream-json line this package reads.
//
// A tool result's content is a bare string on a Read but a list of blocks on
// tools that return structured output, so it is decoded lazily rather than
// given a type that only one shape fits.
type streamEvent struct {
	Type    string `json:"type"`
	Message struct {
		Content messageContent `json:"content"`
	} `json:"message"`
}

// contentBlock is one entry of a message's block list.
type contentBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Content json.RawMessage `json:"content"`
}

// messageContent is a message's `content`, which carries the same
// string-or-blocks polymorphism a tool result's content does, one level up.
//
// Modelling only the block list is what makes a working stream look like a
// transport failure: a bare string is a shape the CLI emits, so refusing it
// fails the whole run over a line the caller would have skipped, and the
// refusal surfaces as the provider being unavailable.
type messageContent struct {
	// Blocks is the list form, empty when the content was a bare string.
	Blocks []contentBlock
	// Text is the string form, empty when the content was a list.
	Text string
}

// UnmarshalJSON accepts either shape, and neither: a null content leaves both
// fields zero rather than failing a line that carries no message body.
func (c *messageContent) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if trimmed[0] == '"' {
		return json.Unmarshal(trimmed, &c.Text)
	}
	return json.Unmarshal(trimmed, &c.Blocks)
}

// NewDecoder returns a decoder for one run.
func (p *dialect) NewDecoder(req agentic.Request) agentic.Decoder {
	return &decoder{dialect: p, schema: req.Schema != nil}
}

// decoder folds one run of `--output-format stream-json --verbose`.
//
// One process can print several result lines: a subagent left in the background
// finishes after the turn has answered, and the CLI runs on and reports again,
// ending with a line that carries no answer at all. The last line is therefore
// not always the verdict, and this keeps the one that is.
type decoder struct {
	*dialect
	// result is the chosen line as Parse read it, with Usage and Turns folded
	// over every line so far.
	result   agentic.Result
	complete bool
	// schema records that the run was required to answer in a shape. Parse
	// reports what the envelope said; only the run knows what it was asked for.
	schema bool
}

// Decode decodes one line of the stream.
//
// A line whose type this package does not model returns the zero Event, which
// the driver skips. Claude Code emits bookkeeping events — rate-limit notices,
// an init banner — that a caller consuming text has no use for, and a release
// adding another one is not a reason to fail a run that is working.
func (d *decoder) Decode(line []byte) (agentic.Event, error) {
	// The type is read on its own, from a shape that cannot fail on anything
	// else the line carries. Decoding the whole event first would make every
	// field's shape load-bearing on every line, including the ones nothing
	// here reads: a bookkeeping event whose `message` is a string rather than
	// an object would fail the run, and the tolerance below would never be
	// reached to skip it.
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return agentic.Event{}, err
	}

	var ev streamEvent
	switch head.Type {
	case "assistant", "user":
		if err := json.Unmarshal(line, &ev); err != nil {
			// Surfaced rather than dropped, and not fatal either. The run's
			// outcome arrives on the terminal line, so failing here would
			// trade the result for a line that only drives display — but
			// swallowing it leaves a caller rendering the turn unable to show
			// that anything happened, and one diagnosing a CLI whose output
			// has moved with nothing to look at.
			return agentic.Event{
				Kind: agentic.EventKindUnreadable,
				Text: err.Error(),
				Raw:  clone(line),
			}, nil
		}
	}

	switch head.Type {
	case "assistant":
		return d.assistantEvent(ev, line), nil

	case "user":
		// A tool's output comes back on a USER line, not an assistant one:
		// the transcript models a tool as something that answers the agent.
		// Reading tool results off assistant lines finds none, and a caller
		// watching the agent work never sees what its tools returned.
		return d.userEvent(ev, line), nil

	case "result":
		// The terminal line of a stream is the same document a non-streaming
		// run prints, so it is read by the same function rather than a second
		// implementation that could drift from it.
		result, err := d.Parse(line, nil, 0)
		if err != nil {
			return agentic.Event{}, err
		}
		d.fold(result)
		// Recorded, not yielded. The driver builds the terminal event from
		// Result, so a stream cannot announce one outcome and its fold another.
		return agentic.Event{}, nil

	default:
		return agentic.Event{}, nil
	}
}

// fold takes in one result line.
//
// Each line counts the tokens and turns since the line before it, so those are
// summed. Its cost is the session's running total, so the latest one stands.
func (d *decoder) fold(line agentic.Result) {
	usage, turns := line.Usage, line.Turns
	usage.InputTokens += d.result.Usage.InputTokens
	usage.OutputTokens += d.result.Usage.OutputTokens
	usage.CacheReadTokens += d.result.Usage.CacheReadTokens
	usage.CacheCreationTokens += d.result.Usage.CacheCreationTokens
	turns += d.result.Turns

	if !d.complete || d.supersedes(line) {
		d.result = line
	}
	d.result.Usage, d.result.Turns = usage, turns
	d.complete = true
}

// supersedes reports whether a later result line replaces the chosen one.
//
// A line that answers nothing replaces only another such line. Under a schema,
// prose does not replace a payload either: it would turn an answer the caller
// can use into an unmet constraint. An error always replaces, because a run
// that went on to fail did not end on its earlier answer.
func (d *decoder) supersedes(line agentic.Result) bool {
	if d.schema && isPayload(d.result.Structured) {
		return isPayload(line.Structured) || line.IsError
	}
	return answers(line) || !answers(d.result)
}

// answers reports whether a result line, as Parse read it, says anything.
//
// It has to be asked before the unmet-constraint correction, which marks an
// empty line as an error and would make it look like an answer.
func answers(line agentic.Result) bool {
	return isPayload(line.Structured) || line.IsError || line.Text != ""
}

// Result is the verdict of the chosen line, judged against what the run was
// asked for.
//
// Parse reports the envelope as it stands, which is the right job for something
// a caller can invoke on a document directly; only the decoder knows whether
// the run carried a schema.
func (d *decoder) Result() (agentic.Result, bool) {
	result := d.result
	if !d.complete {
		return result, false
	}

	if !d.schema {
		// Structured answers a constraint, so a run that carried none has none.
		result.Structured = nil
	} else if !isPayload(result.Structured) {
		// The CLI calls this a success: exit 0, is_error false, subtype
		// "success", and a result field holding the agent's prose account
		// of why it could not satisfy the schema. It is not a success to a
		// caller that asked for JSON, and nothing else in the envelope
		// marks it, so the verdict is corrected here.
		result.Structured = nil
		result.IsError = true
	}
	return result, true
}

// assistantEvent renders one assistant turn.
//
// A turn's content is a list of blocks, and only the first meaningful one
// becomes the Event: a caller wanting the rest reads Raw, which is why the
// undecoded line is carried. Thinking blocks match nothing here and are
// skipped — they are the agent's reasoning, not its output.
func (p *dialect) assistantEvent(ev streamEvent, line []byte) agentic.Event {
	for _, block := range ev.Message.Content.Blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				return agentic.Event{Kind: agentic.EventKindText, Text: block.Text, Raw: clone(line)}
			}
		case "tool_use":
			return agentic.Event{Kind: agentic.EventKindToolUse, Text: block.Name, Raw: clone(line)}
		}
	}
	// The string form of an assistant message is the answer itself, so it
	// reaches the caller as text rather than being dropped the way an
	// unmodelled line is.
	if ev.Message.Content.Text != "" {
		return agentic.Event{Kind: agentic.EventKindText, Text: ev.Message.Content.Text, Raw: clone(line)}
	}
	return agentic.Event{}
}

// userEvent renders a tool answering the agent.
//
// A string user message is the prompt echoed rather than a tool answering, so
// it yields nothing: a caller watching tools work has nothing to show for it.
func (p *dialect) userEvent(ev streamEvent, line []byte) agentic.Event {
	for _, block := range ev.Message.Content.Blocks {
		if block.Type == "tool_result" {
			return agentic.Event{
				Kind: agentic.EventKindToolResult,
				Text: toolResultText(block.Content),
				Raw:  clone(line),
			}
		}
	}
	return agentic.Event{}
}

// toolResultText renders a tool's output as text.
//
// The field is a bare string for most tools and a list of content blocks for
// those returning structured output. A caller that only wants to display
// progress should not have to know which, and one that needs the structure
// reads Raw.
func toolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}

	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}

	var parts []string
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// clone copies the line, because the driver scans into a buffer it reuses for
// the next one — an Event holding the original would change under its reader.
func clone(line []byte) []byte {
	out := make([]byte, len(line))
	copy(out, line)
	return out
}
