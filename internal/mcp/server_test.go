// Offline unit tests for the MCP JSON-RPC 2.0 stdio server over in-memory io.Reader/io.Writer.

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// runServer feeds input lines to a new Server over strings.Reader and returns everything the server wrote.
func runServer(t *testing.T, input string, registry *Registry) string {
	t.Helper()
	return runServerOpts(t, input, registry, ServerOptions{})
}

// runServerOpts is runServer with explicit server options.
func runServerOpts(t *testing.T, input string, registry *Registry, opts ServerOptions) string {
	t.Helper()
	var out bytes.Buffer
	srv := NewServer(registry, strings.NewReader(input), &out, opts)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("serve: %v", err)
	}
	return out.String()
}

// parseLine unmarshals one output line into a generic map.
func parseLine(t *testing.T, line string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(line), &v); err != nil {
		t.Fatalf("cannot parse line %q: %v", line, err)
	}
	return v
}

// lastLineOf returns the last non-empty output line.
func lastLineOf(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[len(lines)-1]) == "" {
		t.Fatalf("no output line in %q", out)
	}
	return strings.TrimSpace(lines[len(lines)-1])
}

func TestInitialize(t *testing.T) {
	reg := NewRegistry()
	out := runServer(t, `{"jsonrpc":"2.0","method":"initialize","id":1}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	if got["id"] != float64(1) {
		t.Fatalf("id: got %v, want 1", got["id"])
	}
	result, ok := got["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing: %v", got)
	}
	if result["protocolVersion"] != "2024-11-05" {
		t.Fatalf("protocolVersion: got %v", result["protocolVersion"])
	}
	caps, ok := result["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("capabilities missing: %v", result)
	}
	if _, ok := caps["tools"]; !ok {
		t.Fatal("capabilities.tools missing")
	}
	info, ok := result["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("serverInfo missing: %v", result)
	}
	if info["name"] != "visum" || info["version"] != "1.0.0" {
		t.Fatalf("serverInfo: %v", info)
	}
}

func TestInitializeReportsConfiguredServerInfo(t *testing.T) {
	reg := NewRegistry()
	out := runServerOpts(t, `{"jsonrpc":"2.0","method":"initialize","id":1}`+"\n", reg,
		ServerOptions{Info: ServerInfo{Name: "", Version: "9.9.9-test"}})
	result, ok := parseLine(t, lastLineOf(t, out))["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing in %q", out)
	}
	info, ok := result["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("serverInfo missing: %v", result)
	}
	if info["name"] != "visum" {
		t.Fatalf("empty name must default to visum, got %v", info)
	}
	if info["version"] != "9.9.9-test" {
		t.Fatalf("version: got %v", info)
	}
}

func TestInitializedNotificationIsIgnored(t *testing.T) {
	reg := NewRegistry()
	out := runServer(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n", reg)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("expected no response for notifications/initialized, got %q", out)
	}
}

func TestPing(t *testing.T) {
	reg := NewRegistry()
	out := runServer(t, `{"jsonrpc":"2.0","method":"ping","id":2}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	result, ok := got["result"].(map[string]any)
	if !ok || len(result) != 0 {
		t.Fatalf("ping result: got %v, want empty object", got["result"])
	}
}

// noOpHandler satisfies Register for tools whose handler is never invoked by the test.
func noOpHandler(context.Context, json.RawMessage) (ToolResult, error) {
	return ToolResult{}, nil
}

func TestToolsListObjectShapeAndSortedOrder(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&Tool{Name: "zebra", Description: "z", InputSchema: []byte(`{"type":"object","properties":{}}`), Handler: noOpHandler}); err != nil {
		t.Fatalf("register zebra: %v", err)
	}
	if err := reg.Register(&Tool{Name: "alpha", Description: "a", InputSchema: []byte(`{"type":"object"}`), Handler: noOpHandler}); err != nil {
		t.Fatalf("register alpha: %v", err)
	}
	// mid carries no schema: tools/list must default it to a bare JSON object, not emit a string or null.
	if err := reg.Register(&Tool{Name: "mid", Description: "m", Handler: noOpHandler}); err != nil {
		t.Fatalf("register mid: %v", err)
	}

	out := runServer(t, `{"jsonrpc":"2.0","method":"tools/list","id":3}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	result, ok := got["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/list result must be an object {\"tools\": [...]}, got %v", got["result"])
	}
	tools, ok := result["tools"].([]any)
	if !ok || len(tools) != 3 {
		t.Fatalf("result.tools: %v", result)
	}
	want := []string{"alpha", "mid", "zebra"}
	for i, w := range want {
		entry, ok := tools[i].(map[string]any)
		if !ok {
			t.Fatalf("tool %d: entry is not an object: %v", i, tools[i])
		}
		if entry["name"] != w {
			t.Fatalf("tool %d: got %v, want %v", i, entry["name"], w)
		}
		if _, ok := entry["description"]; !ok {
			t.Fatalf("tool %s: missing description", w)
		}
		schema, ok := entry["inputSchema"].(map[string]any)
		if !ok {
			t.Fatalf("tool %s: inputSchema must be a JSON object, got %T (%v)", w, entry["inputSchema"], entry["inputSchema"])
		}
		if schema["type"] != "object" {
			t.Fatalf("tool %s: inputSchema.type: got %v", w, schema["type"])
		}
	}
}

func TestToolsCallSuccess(t *testing.T) {
	reg := NewRegistry()
	tool := &Tool{
		Name:        "echo",
		Description: "echoes text",
		InputSchema: []byte(`{"type":"object"}`),
		Handler: func(ctx context.Context, args json.RawMessage) (ToolResult, error) {
			if ctx == nil {
				t.Fatal("handler received a nil context")
			}
			var in struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return ToolResult{}, err
			}
			return ToolResult{Content: []Content{{Type: "text", Text: in.Text}}}, nil
		},
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register echo: %v", err)
	}

	out := runServer(t, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}},"id":4}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	result, ok := got["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing: %v", got)
	}
	if result["isError"] != false {
		t.Fatalf("isError: got %v, want false", result["isError"])
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("expected 1 content block, got %v", result["content"])
	}
	block, ok := content[0].(map[string]any)
	if !ok {
		t.Fatalf("content block is not an object: %v", content[0])
	}
	if block["type"] != "text" || block["text"] != "hi" {
		t.Fatalf("content block: %v", block)
	}
}

// ctxProbeKey is the context key TestToolsCallForwardsContext reads back from the handler.
type ctxProbeKey struct{}

func TestToolsCallForwardsContext(t *testing.T) {
	reg := NewRegistry()
	seen := ""
	tool := &Tool{
		Name:        "ctxprobe",
		Description: "captures the context",
		Handler: func(ctx context.Context, _ json.RawMessage) (ToolResult, error) {
			v, _ := ctx.Value(ctxProbeKey{}).(string)
			seen = v
			return ToolResult{Content: []Content{{Type: "text", Text: "ok"}}}, nil
		},
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register ctxprobe: %v", err)
	}

	var out bytes.Buffer
	srv := NewServer(reg, strings.NewReader(`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"ctxprobe"},"id":5}`+"\n"), &out, ServerOptions{})
	if err := srv.Serve(context.WithValue(context.Background(), ctxProbeKey{}, "carried")); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if seen != "carried" {
		t.Fatalf("handler context value: got %q, want carried", seen)
	}
}

func TestToolsCallUnknownTool(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&Tool{Name: "known", Description: "k", InputSchema: []byte(`{}`), Handler: noOpHandler}); err != nil {
		t.Fatalf("register known: %v", err)
	}

	out := runServer(t, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"nope"},"id":6}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	if err, ok := got["error"].(map[string]any); !ok || err["code"] != float64(-32602) {
		t.Fatalf("expected -32602 for unknown tool, got %v", got)
	}
}

func TestToolsCallHandlerJSONRPCError(t *testing.T) {
	reg := NewRegistry()
	tool := &Tool{
		Name:        "strict",
		Description: "rejects bad arguments at protocol level",
		InputSchema: []byte(`{"type":"object"}`),
		Handler: func(context.Context, json.RawMessage) (ToolResult, error) {
			return ToolResult{}, NewInvalidParamsError("unknown property: bogus")
		},
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register strict: %v", err)
	}

	out := runServer(t, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"strict","arguments":{"bogus":1}},"id":12}`+"\n", reg)
	got := parseLine(t, lastLineOf(t, out))
	if _, hasResult := got["result"]; hasResult {
		t.Fatalf("protocol-level invalid params must not return a result: %v", got)
	}
	errObj, ok := got["error"].(map[string]any)
	if !ok {
		t.Fatalf("expected JSON-RPC error, got %v", got)
	}
	if errObj["code"] != float64(-32602) || errObj["message"] != "Invalid params" || errObj["data"] != "unknown property: bogus" {
		t.Fatalf("unexpected error object: %v", errObj)
	}
}

func TestMalformedJSON(t *testing.T) {
	reg := NewRegistry()
	out := runServer(t, `not json at all`+"\n", reg)
	if !strings.Contains(out, "-32700") {
		t.Fatalf("expected -32700 parse error, got %q", out)
	}
	if !strings.Contains(out, "null") {
		t.Fatalf("parse error should carry null id, got %q", out)
	}
}

func TestOversizeLineIsDiscardedAndServingContinues(t *testing.T) {
	// One line past the framing limit, then a valid ping: the server answers one error under a null id and
	// keeps serving the ping.
	reg := NewRegistry()
	input := strings.Repeat("a", lineLimit+512) + "\n" +
		`{"jsonrpc":"2.0","method":"ping","id":11}` + "\n"
	out := runServer(t, input, reg)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 output lines (error then ping), got %d in %q", len(lines), out)
	}
	errResp := parseLine(t, lines[0])
	if errObj, ok := errResp["error"].(map[string]any); !ok || errObj["code"] != float64(-32600) {
		t.Fatalf("expected -32600 for the oversize line, got %v", errResp)
	}
	if errResp["id"] != nil {
		t.Fatalf("oversize-line error should carry null id, got %v", errResp["id"])
	}
	ping := parseLine(t, lines[1])
	if ping["id"] != float64(11) || ping["result"] == nil {
		t.Fatalf("ping after the oversize line was not answered: %v", ping)
	}
}

func TestInvalidRequest(t *testing.T) {
	reg := NewRegistry()
	out := runServer(t, `{"jsonrpc":"2.0","id":7}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	if err, ok := got["error"].(map[string]any); !ok || err["code"] != float64(-32600) {
		t.Fatalf("expected -32600 invalid request, got %v", got)
	}
}

func TestUnknownMethod(t *testing.T) {
	reg := NewRegistry()
	out := runServer(t, `{"jsonrpc":"2.0","method":"does/not/exist","id":8}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	if err, ok := got["error"].(map[string]any); !ok || err["code"] != float64(-32601) {
		t.Fatalf("expected -32601 method not found, got %v", got)
	}
}

func TestExitThreeGuardrailError(t *testing.T) {
	// Tool returns a core.RefusalsError carrying an exit-3 refusal: every field must survive verbatim, and MCP
	// requires a non-empty content array beside the structured error.
	reg := NewRegistry()
	tool := &Tool{
		Name:        "guardrail_tool",
		Description: "guards something",
		InputSchema: []byte(`{}`),
		Handler: func(context.Context, json.RawMessage) (ToolResult, error) {
			return ToolResult{}, core.NewRefusals(core.Refusal{
				Code:   "agenda_evenement_annule",
				Reason: "the event is cancelled",
				Rule:   "agenda_annule",
			})
		},
	}
	if err := reg.Register(tool); err != nil {
		t.Fatalf("register guardrail_tool: %v", err)
	}

	out := runServer(t, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"guardrail_tool"},"id":9}`+"\n", reg)
	line := lastLineOf(t, out)
	got := parseLine(t, line)
	result, ok := got["result"].(map[string]any)
	if !ok {
		t.Fatalf("result missing: %v", got)
	}
	if result["isError"] != true {
		t.Fatalf("isError: got %v, want true", result["isError"])
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("MCP requires a non-empty content array on isError, got %v", result["content"])
	}
	textBlock, ok := content[0].(map[string]any)
	if !ok || textBlock["type"] != "text" {
		t.Fatalf("error content[0] must be a text block, got %v", content[0])
	}
	if text, ok := textBlock["text"].(string); !ok || strings.TrimSpace(text) == "" {
		t.Fatalf("error content[0] must carry non-empty text, got %v", textBlock)
	}
	errObj, ok := result["error"].(map[string]any)
	if !ok {
		t.Fatalf("error missing: %v", result)
	}
	if errObj["code"] != "agenda_evenement_annule" {
		t.Fatalf("code: got %v", errObj["code"])
	}
	if errObj["exit"] != float64(core.ExitGuardrail) {
		t.Fatalf("exit: got %v", errObj["exit"])
	}
	if errObj["family"] != "guardrail" {
		t.Fatalf("family: got %v", errObj["family"])
	}
	if errObj["reason"] != "the event is cancelled" {
		t.Fatalf("reason: got %v", errObj["reason"])
	}
	if errObj["message"] == nil {
		t.Fatal("message missing")
	}
	// The catalogue carries no remedy for this code: fix is present as null, never omitted.
	if _, hasFix := errObj["fix"]; !hasFix {
		t.Fatal("fix key missing")
	}
	refusals, ok := errObj["refusals"].([]any)
	if !ok || len(refusals) != 1 {
		t.Fatalf("refusals: got %v", errObj["refusals"])
	}
	ref, ok := refusals[0].(map[string]any)
	if !ok {
		t.Fatalf("refusal is not an object: %v", refusals[0])
	}
	if ref["code"] != "agenda_evenement_annule" || ref["reason"] != "the event is cancelled" {
		t.Fatalf("refusal: %v", ref)
	}
}

func TestSendNotificationSeam(t *testing.T) {
	var buf bytes.Buffer
	srv := NewServer(NewRegistry(), strings.NewReader(""), &buf, ServerOptions{})
	n := srv.Notifier()

	if err := n.SendNotification("example.wake", map[string]any{"line": "hello"}); err != nil {
		t.Fatalf("SendNotification: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "example.wake") {
		t.Fatalf("notification missing method, got %q", out)
	}
	if !strings.Contains(out, "jsonrpc") {
		t.Fatalf("notification missing jsonrpc, got %q", out)
	}
}

// goschedWriter yields between bytes so two unsynchronized concurrent Write calls would tear each other's
// lines apart; the framing mutex must keep every message whole. It never sleeps.
type goschedWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *goschedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range p {
		if err := w.buf.WriteByte(b); err != nil {
			return 0, err
		}
		runtime.Gosched()
	}
	return len(p), nil
}

func (w *goschedWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestSendNotificationDoesNotInterleaveWithResponses(t *testing.T) {
	// A handler broadcasts notifications through the server's seam while other requests get their responses:
	// every output line must stay one whole, parsable JSON message.
	reg := NewRegistry()
	var srv *Server
	broadcaster := &Tool{
		Name:        "broadcaster",
		Description: "broadcasts while answering",
		Handler: func(context.Context, json.RawMessage) (ToolResult, error) {
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					_ = srv.SendNotification("example.progress", map[string]any{"step": i})
				}(i)
			}
			wg.Wait()
			return ToolResult{Content: []Content{{Type: "text", Text: "done"}}}, nil
		},
	}
	if err := reg.Register(broadcaster); err != nil {
		t.Fatalf("register broadcaster: %v", err)
	}

	w := &goschedWriter{}
	srv = NewServer(reg, strings.NewReader(strings.Repeat(
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"broadcaster"},"id":1}`+"\n", 4)), w, ServerOptions{})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("serve: %v", err)
	}
	out := w.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	// 4 responses plus 32 notifications: nothing lost, nothing torn.
	if len(lines) != 36 {
		t.Fatalf("expected 36 output lines, got %d in %q", len(lines), out)
	}
	responses := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			t.Fatalf("blank output line in %q", out)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("interleaved or torn output line %q: %v", line, err)
		}
		if _, hasID := v["id"]; hasID {
			responses++
			if v["result"] == nil && v["error"] == nil {
				t.Fatalf("response line %q carries neither result nor error", line)
			}
		} else if v["method"] != "example.progress" {
			t.Fatalf("unexpected notification line %q", line)
		}
	}
	if responses != 4 {
		t.Fatalf("expected 4 responses, got %d", responses)
	}
}
