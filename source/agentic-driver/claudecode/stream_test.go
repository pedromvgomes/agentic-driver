package claudecode

import (
	"bufio"
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/agentictest"
)

// events decodes every line of a committed stream, mirroring what the driver
// does with the live one, and returns the fold alongside what a caller watching
// would have seen.
func events(t *testing.T, p *Provider, raw []byte, req agentic.Request) ([]agentic.Event, agentic.Decoder) {
	t.Helper()

	decoder := p.NewDecoder(req)
	var out []agentic.Event
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		event, err := decoder.Decode(line)
		if err != nil {
			t.Fatalf("Decode(%s): %v", line, err)
		}
		if event.Kind == agentic.EventKindUnknown {
			continue
		}
		out = append(out, event)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}
	return out, decoder
}

// decode runs one line through a fresh decoder, for the cases where a single
// line is the whole point.
func decodeOne(t *testing.T, p *Provider, line string) agentic.Event {
	t.Helper()

	event, err := p.NewDecoder(agentic.Request{}).Decode([]byte(line))
	if err != nil {
		t.Fatalf("Decode(%s): %v", line, err)
	}
	return event
}

func TestAStreamYieldsTextAndFoldsToAResult(t *testing.T) {
	p := testProvider(t)

	got, decoder := events(t, p, golden(t, "stream.ndjson"), agentic.Request{})
	if len(got) == 0 {
		t.Fatal("the stream yielded no events at all")
	}

	result, complete := decoder.Result()
	if !complete {
		t.Fatal("a stream carrying a terminal envelope folded to no result")
	}
	if result.SessionID == "" {
		t.Error("the fold carries no session, so the run cannot be resumed")
	}

	var sawText bool
	for _, event := range got {
		if event.Kind == agentic.EventKindText && event.Text != "" {
			sawText = true
		}
		// The terminal event is the driver's to build, so a decoder must never
		// announce one itself.
		if event.Kind == agentic.EventKindResult {
			t.Error("the decoder emitted a result event of its own")
		}
	}
	if !sawText {
		t.Errorf("no text event in %d events, so a caller streaming output would see nothing", len(got))
	}
}

// The stream carries bookkeeping lines a caller consuming output has no use
// for. Yielding them as errors would fail a run that is working, and a release
// adding another type would break every caller at once.
func TestAnUnmodelledLineIsSkippedNotFailed(t *testing.T) {
	p := testProvider(t)

	for _, line := range []string{
		`{"type":"rate_limit_event","status":"allowed"}`,
		`{"type":"system","subtype":"init"}`,
		`{"type":"a_type_that_does_not_exist_yet"}`,
	} {
		event := decodeOne(t, p, line)
		if event.Kind != agentic.EventKindUnknown {
			t.Errorf("Decode(%s) = %q, want it skipped", line, event.Kind)
		}
	}
}

// The terminal line of a stream is the same document a non-streaming run
// prints. Reading it twice, in two places, is how the two dialects drift.
func TestTheFoldAgreesWithParsingTheTerminalLine(t *testing.T) {
	p := testProvider(t)

	raw := golden(t, "stream.ndjson")
	_, decoder := events(t, p, raw, agentic.Request{})
	folded, complete := decoder.Result()
	if !complete {
		t.Fatal("the stream folded to no result")
	}

	var terminal []byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if bytes.Contains(line, []byte(`"type": "result"`)) {
			terminal = line
		}
	}
	if terminal == nil {
		t.Fatal("the fixture carries no terminal line")
	}

	direct, err := p.Parse(terminal, nil, 0)
	if err != nil {
		t.Fatalf("Parse of the terminal line: %v", err)
	}
	if !reflect.DeepEqual(direct, folded) {
		t.Errorf("the fold and Parse disagree:\nfold  = %+v\nparse = %+v", folded, direct)
	}
}

// The driver scans into a buffer it reuses, so an Event holding the scanner's
// slice would change under whoever reads it next.
func TestAnEventOwnsItsRawLine(t *testing.T) {
	p := testProvider(t)

	line := []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`)
	event, err := p.NewDecoder(agentic.Request{}).Decode(line)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}

	before := string(event.Raw)
	for i := range line {
		line[i] = 'x'
	}
	if string(event.Raw) != before {
		t.Error("the event's Raw changed when the caller's buffer was overwritten")
	}
}

// A tool's output comes back on a USER line, not an assistant one — the
// transcript models a tool as something that answers the agent. Reading tool
// results off assistant lines finds none, and a caller watching the agent work
// never learns what its tools returned.
func TestAStreamCarriesToolUseAndItsResult(t *testing.T) {
	p := testProvider(t)

	got, _ := events(t, p, golden(t, "stream-tools.ndjson"), agentic.Request{})

	var use, result *agentic.Event
	for i := range got {
		switch got[i].Kind {
		case agentic.EventKindToolUse:
			use = &got[i]
		case agentic.EventKindToolResult:
			result = &got[i]
		}
	}

	if use == nil {
		t.Fatal("no tool-use event in a stream that used a tool")
	}
	if use.Text != "Read" {
		t.Errorf("tool-use event names %q, want the tool's name", use.Text)
	}
	if result == nil {
		t.Fatal("no tool-result event in a stream whose tool answered")
	}
	if !strings.Contains(result.Text, "hello") {
		t.Errorf("tool-result text = %q, want the tool's own output", result.Text)
	}
}

// The agent's reasoning is not its output, and yielding it as text would put it
// in front of anyone streaming the answer.
func TestThinkingBlocksAreNotYieldedAsText(t *testing.T) {
	p := testProvider(t)

	event := decodeOne(t, p, `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"deliberating"}]}}`)
	if event.Kind != agentic.EventKindUnknown {
		t.Errorf("a thinking block yielded a %q event", event.Kind)
	}
}

// Most tools return a bare string; those with structured output return a list
// of blocks. A caller displaying progress should not have to know which.
func TestAToolResultIsTextWhicheverShapeItArrivesIn(t *testing.T) {
	p := testProvider(t)

	for name, line := range map[string]string{
		"bare string": `{"type":"user","message":{"content":[{"type":"tool_result","content":"plain output"}]}}`,
		"block list":  `{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"plain output"}]}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			event := decodeOne(t, p, line)
			if event.Kind != agentic.EventKindToolResult {
				t.Fatalf("Kind = %q, want a tool result", event.Kind)
			}
			if event.Text != "plain output" {
				t.Errorf("Text = %q, want %q", event.Text, "plain output")
			}
		})
	}
}

// A message's content is a bare string on some lines and a list of blocks on
// others, the same way a tool result's is. A decoder that fits only one shape
// fails the whole run on a stream that is working, and the caller sees a
// transport failure rather than a line it could have skipped.
func TestAMessageWhoseContentIsAStringDoesNotFailTheRun(t *testing.T) {
	p := testProvider(t)

	for name, line := range map[string]string{
		"user":      `{"type":"user","message":{"role":"user","content":"resuming"}}`,
		"assistant": `{"type":"assistant","message":{"role":"assistant","content":"a plain answer"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := p.NewDecoder(agentic.Request{}).Decode([]byte(line)); err != nil {
				t.Errorf("Decode(%s): %v", line, err)
			}
		})
	}
}

// The string form of an assistant message carries the answer itself, so it
// reaches a caller as text rather than being dropped as an unmodelled line.
func TestAStringAssistantMessageIsText(t *testing.T) {
	p := testProvider(t)

	event := decodeOne(t, p, `{"type":"assistant","message":{"role":"assistant","content":"a plain answer"}}`)
	if event.Kind != agentic.EventKindText {
		t.Fatalf("Kind = %v, want text", event.Kind)
	}
	if event.Text != "a plain answer" {
		t.Errorf("Text = %q, want the message body", event.Text)
	}
}

// A string user message is the prompt echoed back, not a tool answering, so it
// yields nothing for a caller watching tools work.
func TestAStringUserMessageYieldsNoToolResult(t *testing.T) {
	p := testProvider(t)

	event := decodeOne(t, p, `{"type":"user","message":{"role":"user","content":"resuming"}}`)
	if event.Kind != agentic.EventKindUnknown {
		t.Errorf("Kind = %v, want the zero event", event.Kind)
	}
}

// The block form keeps working: the two shapes are alternatives, and a decoder
// that accepted the string by giving up on blocks would lose every tool result.
func TestBlockContentStillDecodes(t *testing.T) {
	p := testProvider(t)

	event := decodeOne(t, p,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"file contents"}]}}`)
	if event.Kind != agentic.EventKindToolResult {
		t.Fatalf("Kind = %v, want tool_result", event.Kind)
	}
	if event.Text != "file contents" {
		t.Errorf("Text = %q, want the tool output", event.Text)
	}
}

// The tolerance for a line this package does not model has to survive the
// line's own shape. Decoding the whole event before reading its type makes
// every field's shape load-bearing on every line, including the ones nothing
// here reads — so a bookkeeping event the CLI adds later fails a run that is
// working, and reports it as the provider being unavailable.
func TestAnUnmodelledLineCannotFailTheRunWhateverItsShape(t *testing.T) {
	p := testProvider(t)

	for name, line := range map[string]string{
		"string message":  `{"type":"system","subtype":"compact_boundary","message":"context compacted"}`,
		"numeric message": `{"type":"rate_limit_event","message":42}`,
		"array message":   `{"type":"system","message":["a","b"]}`,
		"nested content":  `{"type":"summary","message":{"content":{"blocks":[]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			event, err := p.NewDecoder(agentic.Request{}).Decode([]byte(line))
			if err != nil {
				t.Fatalf("Decode(%s): %v", line, err)
			}
			if event.Kind != agentic.EventKindUnknown {
				t.Errorf("Kind = %v, want the zero event for a line this package does not model", event.Kind)
			}
		})
	}
}

// A modelled line whose shape is unreadable is surfaced rather than dropped.
// It is not fatal — the run's outcome comes off the terminal line — but a
// caller rendering the turn has to be able to show that something happened it
// could not read, and one diagnosing a CLI version drift needs the line
// itself. Swallowing it makes the two indistinguishable from silence.
func TestAModelledLineWithAnUnreadableShapeIsSurfaced(t *testing.T) {
	p := testProvider(t)

	line := `{"type":"user","message":"resuming from a summary"}`
	event, err := p.NewDecoder(agentic.Request{}).Decode([]byte(line))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if event.Kind != agentic.EventKindUnreadable {
		t.Fatalf("Kind = %v, want unreadable", event.Kind)
	}
	if string(event.Raw) != line {
		t.Errorf("Raw = %s, want the undecoded line", event.Raw)
	}
	if event.Text == "" {
		t.Error("Text is empty; a caller diagnosing this has nothing to show")
	}
}

// The terminal line is the run's outcome rather than progress, so an
// unreadable one is still an error: reporting success off a result nobody
// could parse would invent a verdict.
func TestAnUnreadableResultLineIsStillAnError(t *testing.T) {
	p := testProvider(t)

	if _, err := p.NewDecoder(agentic.Request{}).Decode([]byte(`{"type":"result","subtype":[]}`)); err == nil {
		t.Error("an unreadable result line was accepted")
	}
}

// foldLines folds result lines written inline, for the orders no capture holds.
func foldLines(t *testing.T, req agentic.Request, lines ...string) agentic.Result {
	t.Helper()

	_, decoder := events(t, testProvider(t), []byte(strings.Join(lines, "\n")), req)
	result, complete := decoder.Result()
	if !complete {
		t.Fatal("the result lines folded to no result")
	}
	return result
}

// A process whose subagent outlives the first answer reports again, and ends
// on a line with no answer. The answer is the last line that has one, while
// what the run consumed is spread over all of them.
func TestSeveralResultLinesFoldToTheLastAnswer(t *testing.T) {
	_, decoder := events(t, testProvider(t), golden(t, "multi-result.ndjson"), agentic.Request{})
	result, complete := decoder.Result()
	if !complete {
		t.Fatal("the stream folded to no result")
	}

	if !strings.HasPrefix(result.Text, `{"status":"plan"`) {
		t.Errorf("Text = %q, want the second line's plan", result.Text)
	}
	if result.IsError || result.Structured != nil {
		t.Errorf("IsError = %v, Structured = %s, want a clean verdict with no structured answer",
			result.IsError, result.Structured)
	}
	if result.Model != "claude-opus-5-5" {
		t.Errorf("Model = %q, want the model that answered", result.Model)
	}
	if result.Turns != 6 {
		t.Errorf("Turns = %d, want the sum over the lines, 6", result.Turns)
	}
	want := agentic.Usage{
		InputTokens:         10,
		OutputTokens:        1081,
		CacheReadTokens:     68542,
		CacheCreationTokens: 24329,
		CostUSD:             0.32141660000000005,
	}
	if result.Usage != want {
		t.Errorf("Usage = %+v, want tokens summed and the last cost %+v", result.Usage, want)
	}
}

// The cost is a running total that keeps growing after the answer, so it comes
// from the last line even when the answer does not.
func TestTheCostIsTheLastLinesWhicheverLineAnswered(t *testing.T) {
	result := foldLines(t, agentic.Request{},
		`{"type":"result","result":"answer","total_cost_usd":0.25}`,
		`{"type":"result","result":"","total_cost_usd":0.5}`)
	if result.Text != "answer" || result.Usage.CostUSD != 0.5 {
		t.Errorf("Text = %q, CostUSD = %v, want the first line's answer at the last line's cost",
			result.Text, result.Usage.CostUSD)
	}
}

// A run that fails after answering has failed: reporting the earlier answer
// would hide that, and would lose the block a caller routes on.
func TestALaterErrorLineReplacesAnAnswer(t *testing.T) {
	answer := `{"type":"result","result":"answer","structured_output":{"answer":"yes"}}`
	refused := `{"type":"result","is_error":true,"api_error_status":429,"result":"limit reached"}`

	for name, req := range map[string]agentic.Request{
		"no schema": {},
		"schema":    {Schema: schema},
	} {
		t.Run(name, func(t *testing.T) {
			result := foldLines(t, req, answer, refused, `{"type":"result","result":""}`)
			if !result.IsError || result.Text != "limit reached" || result.Structured != nil {
				t.Errorf("result = %+v, want the error line's verdict", result)
			}
			if result.Blocked == nil || result.Blocked.Reason != agentic.BlockExhausted {
				t.Errorf("Blocked = %+v, want the error line's block", result.Blocked)
			}
		})
	}
}

// With no answer anywhere, the last line is the only account of how the run
// ended.
func TestWithNoAnswerTheLastLineIsTheVerdict(t *testing.T) {
	result := foldLines(t, agentic.Request{},
		`{"type":"result","result":"","modelUsage":{"first":{"inputTokens":1}}}`,
		`{"type":"result","result":"","modelUsage":{"last":{"inputTokens":1}}}`)
	if result.Model != "last" {
		t.Errorf("Model = %q, want the last line's", result.Model)
	}
}

func TestAMissingSessionEndsARunAsSessionNotFound(t *testing.T) {
	fake := (&agentictest.Fake{
		Stdout:   string(golden(t, "missing-session.ndjson")),
		Stderr:   "stderr detail",
		ExitCode: 1,
	}).Build(t)
	d, err := agentic.New(testProvider(t), agentic.WithBinary(fake.Path()),
		agentic.WithCredentials(agentic.Isolated("token")))
	if err != nil {
		t.Fatalf("agentic.New: %v", err)
	}

	_, err = d.Run(t.Context(), agentic.Request{Prompt: "hi", SessionID: "00000000-0000-4000-8000-000000000000"})
	if !errors.Is(err, agentic.ErrSessionNotFound) || errors.Is(err, agentic.ErrProviderUnavailable) {
		t.Fatalf("Run = %v, want ErrSessionNotFound alone", err)
	}
	if strings.Contains(err.Error(), "unreadable") || !strings.Contains(err.Error(), "stderr detail") {
		t.Errorf("Run = %v, want the stderr suffix and no unreadable event", err)
	}
}
