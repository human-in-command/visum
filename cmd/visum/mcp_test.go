package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/ipc"
	"github.com/human-in-command/visum/internal/mcp"
)

func testCompileMCPTools(t *testing.T) map[string]mcpCompiledTool {
	t.Helper()
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatalf("load catalogue: %v", err)
	}
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	compiled, err := compileMCPTools(cat, tr, mcpListing{console: true, all: true})
	if err != nil {
		t.Fatalf("compileMCPTools: %v", err)
	}
	out := make(map[string]mcpCompiledTool, len(compiled))
	for _, tool := range compiled {
		out[tool.spec.name] = tool
	}
	return out
}

func decodeSchemaMap(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	return m
}

func TestMCPIsDeclaredAndRefusesSocketAndServedMode(t *testing.T) {
	if _, ok := commands["mcp"]; !ok {
		t.Fatal("mcp is not registered in commands")
	}
	requireNativeHelp(t, "mcp", "--help")
	var out, errs bytes.Buffer
	code := runClient("/tmp/nonexistent.sock", []string{"mcp"}, "visum", nil, &out, &errs)
	if code != exitUsage || !strings.Contains(errs.String(), "mcp") {
		t.Fatalf("client mode refusal: code=%d stdout=%q stderr=%q", code, out.String(), errs.String())
	}

	out.Reset()
	errs.Reset()
	var logBuf bytes.Buffer
	runner := childRunner{exe: "/bin/false", log: &logBuf}
	code = runner.run(context.Background(), ipc.Request{Args: []string{"--json", "mcp"}}, &out, &errs)
	if code != exitUsage {
		t.Fatalf("served mode refusal: code=%d stdout=%q stderr=%q", code, out.String(), errs.String())
	}
	var env struct {
		OK    bool `json:"ok"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil || env.OK || env.Error.Code != "usage" {
		t.Fatalf("served mode JSON refusal: err=%v env=%+v raw=%q", err, env, out.String())
	}
}

func TestParseMCPArgs(t *testing.T) {
	cases := []struct {
		name   string
		tokens []string
		want   mcpArgs
	}{
		{"empty", nil, mcpArgs{}},
		{"db and as", []string{"--db", "/x.db", "--as=owner", "--json"}, mcpArgs{db: "/x.db", actor: "owner"}},
		{"all tools", []string{"--all-tools"}, mcpArgs{allTools: true}},
		{"help", []string{"-h"}, mcpArgs{help: true}},
		{"socket option", []string{"--socket", "/s"}, mcpArgs{socketSet: true}},
		{"socket inline", []string{"--socket=/s"}, mcpArgs{socketSet: true}},
		{"missing db", []string{"--db"}, mcpArgs{missingOpt: "--db"}},
		{"invalid as", []string{"--as", "nobody"}, mcpArgs{invalidAs: "nobody"}},
		{"unknown", []string{"--bogus"}, mcpArgs{unknown: []string{"--bogus"}}},
	}
	for _, c := range cases {
		got := parseMCPArgs(c.tokens)
		if got.db != c.want.db || got.actor != c.want.actor || got.invalidAs != c.want.invalidAs ||
			got.socketSet != c.want.socketSet || got.allTools != c.want.allTools || got.help != c.want.help || got.missingOpt != c.want.missingOpt ||
			!slices.Equal(got.unknown, c.want.unknown) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestMCPToolSchemaGenerationFromCatalogue(t *testing.T) {
	tools := testCompileMCPTools(t)
	if want := len(mcpToolSpecs(mcpListing{console: true, all: true})); len(tools) != want {
		t.Fatalf("expected %d tools, got %d", want, len(tools))
	}

	// Every tool has English description, additionalProperties=false, and never exposes --db or --socket.
	for name, tool := range tools {
		if strings.TrimSpace(tool.description) == "" {
			t.Errorf("%s: empty description", name)
		}
		schema := decodeSchemaMap(t, tool.inputSchema)
		if schema["type"] != "object" {
			t.Errorf("%s: schema type = %v", name, schema["type"])
		}
		if schema["additionalProperties"] != false {
			t.Errorf("%s: additionalProperties must be false, got %v", name, schema["additionalProperties"])
		}
		props, _ := schema["properties"].(map[string]any)
		if _, hasDB := props["db"]; hasDB {
			t.Errorf("%s: schema must not expose db", name)
		}
		if _, hasSocket := props["socket"]; hasSocket {
			t.Errorf("%s: schema must not expose socket", name)
		}
	}

	// Check flag -> boolean, repeatable -> array, int -> integer, choice -> enum, positional -> named property.
	propose := decodeSchemaMap(t, tools["propose"].inputSchema)
	proposeProps := propose["properties"].(map[string]any)
	if proposeProps["exact"].(map[string]any)["type"] != "boolean" {
		t.Errorf("propose.exact: %v", proposeProps["exact"])
	}
	if proposeProps["options"].(map[string]any)["type"] != "array" {
		t.Errorf("propose.options: %v", proposeProps["options"])
	}
	if proposeProps["message"].(map[string]any)["type"] != "integer" {
		t.Errorf("propose.message: %v", proposeProps["message"])
	}
	judgment := proposeProps["judgment"].(map[string]any)
	if judgment["type"] != "string" || len(judgment["enum"].([]any)) != 2 {
		t.Errorf("propose.judgment: %v", judgment)
	}
	reqList := propose["required"].([]any)
	if len(reqList) != 2 {
		t.Errorf("propose required: %v", reqList)
	}

	// Path options are allowed as tool properties.
	mailCreate := decodeSchemaMap(t, tools["mail_create"].inputSchema)
	mcProps := mailCreate["properties"].(map[string]any)
	for _, allowed := range []string{"file", "attach", "inline"} {
		if _, ok := mcProps[allowed]; !ok {
			t.Errorf("mail_create missing allowed path option %q", allowed)
		}
	}
	if mcProps["attach"].(map[string]any)["type"] != "array" {
		t.Errorf("mail_create.attach must be array: %v", mcProps["attach"])
	}

	// Variadic positional on search (`text`) and variadic option on to_handle (`why`).
	searchProps := decodeSchemaMap(t, tools["search"].inputSchema)["properties"].(map[string]any)
	if searchProps["text"].(map[string]any)["type"] != "array" {
		t.Errorf("search.text must be array: %v", searchProps["text"])
	}
	whyProp := decodeSchemaMap(t, tools["to_handle"].inputSchema)["properties"].(map[string]any)["why"].(map[string]any)
	if whyProp["type"] != "array" || whyProp["items"].(map[string]any)["type"] != "integer" {
		t.Errorf("to_handle.why must be array of integer: %v", whyProp)
	}
}

func TestMCPToolCatalogueParity(t *testing.T) {
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range mcpToolSpecs(mcpListing{console: true, all: true}) {
		entry, ok := cat.Commands[spec.catalogueKey]
		if !ok {
			t.Fatalf("%s: missing catalogue entry %q", spec.name, spec.catalogueKey)
		}
		decl, ok := leafCommandDecl(spec.catalogueKey)
		if !ok {
			t.Fatalf("%s: missing leafCommandDecl %q", spec.name, spec.catalogueKey)
		}
		if len(entry.Options) != len(decl.options) {
			t.Errorf("%s: catalogue has %d options, decl has %d", spec.name, len(entry.Options), len(decl.options))
		}
		if len(entry.Positionals) != len(decl.positionals) {
			t.Errorf("%s: catalogue has %d positionals, decl has %d", spec.name, len(entry.Positionals), len(decl.positionals))
		}
	}
}

func TestBuildToolArgv(t *testing.T) {
	tools := testCompileMCPTools(t)

	cases := []struct {
		name  string
		tool  string
		db    string
		actor string
		args  string
		want  []string
	}{
		{
			name:  "no args state with global db and owner",
			tool:  "state",
			db:    "/tmp/demo.db",
			actor: "owner",
			args:  `null`,
			want:  []string{"--json", "--db", "/tmp/demo.db", "--as", "owner", "state"},
		},
		{
			name: "booleans and optional-value flag and variadic ints",
			tool: "to_handle",
			args: `{"checkpoint":"","limit":15,"all":false,"why":[12,15],"messages":true}`,
			want: []string{"--json", "to-handle", "--checkpoint", "--limit", "15", "--why", "12", "15", "--messages"},
		},
		{
			name: "repeatable options and choices",
			tool: "brief",
			args: `{"about":["budget","q4"],"person":["Alice","Bob"],"moment":["writing","closing"]}`,
			want: []string{"--json", "brief", "--about", "budget", "q4", "--person", "Alice", "--person", "Bob", "--moment", "writing", "--moment", "closing"},
		},
		{
			name: "path options and repeatable mail recipients",
			tool: "mail_create",
			args: `{"to":["a@example.com","b@example.com"],"subject":"Update","file":"/tmp/body.txt","attach":["/tmp/doc.pdf"],"inline":["logo=/tmp/logo.png"],"dry-run":true}`,
			want: []string{"--json", "mail", "create", "--to", "a@example.com", "--to", "b@example.com", "--file", "/tmp/body.txt", "--subject", "Update", "--attach", "/tmp/doc.pdf", "--inline", "logo=/tmp/logo.png", "--dry-run"},
		},
		{
			name: "variadic positional on search",
			tool: "search",
			args: `{"limit":5,"text":["budget","review"]}`,
			want: []string{"--json", "search", "--limit", "5", "budget", "review"},
		},
		{
			name: "leading dash positional inserts double dash",
			tool: "mail_search",
			args: `{"query":"-urgent"}`,
			want: []string{"--json", "mail", "search", "--", "-urgent"},
		},
		{
			name: "leading dash option value uses equals form",
			tool: "send",
			args: `{"message":42,"text":"-hello"}`,
			want: []string{"--json", "send", "--message", "42", "--text=-hello"},
		},
		{
			name: "agenda block remove three-word command",
			tool: "agenda_block_remove",
			args: `{"block":"blk-9","dry-run":true}`,
			want: []string{"--json", "agenda", "block", "remove", "--dry-run", "blk-9"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := buildToolArgv(tools[c.tool], c.db, c.actor, json.RawMessage(c.args))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestBuildToolArgvRefusesInvalidParams(t *testing.T) {
	tools := testCompileMCPTools(t)

	cases := []struct {
		name string
		tool string
		args string
	}{
		{"unknown property", "state", `{"extra":true}`},
		{"db property refused", "state", `{"db":"/etc/passwd"}`},
		{"socket property refused", "state", `{"socket":"/tmp/s"}`},
		{"non-object arguments", "state", `[1,2,3]`},
		{"missing required positional", "wakeup_show", `{}`},
		{"missing required option", "react", `{"message":1}`},
		{"wrong bool type", "welcome", `{"short":"yes"}`},
		{"float for int", "propose", `{"message":1.5,"judgment":"yes","reason":"ok"}`},
		{"string for int", "send", `{"message":"42","text":"hi"}`},
		{"string in int array", "to_handle", `{"why":["12"]}`},
		{"invalid enum value", "agenda_reply", `{"event":"ev-1","answer":"maybe"}`},
		{"non-array for repeatable", "mail_create", `{"to":"a@example.com"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := buildToolArgv(tools[c.tool], "", "", json.RawMessage(c.args))
			var rpcErr *mcp.JSONRPCError
			if !errors.As(err, &rpcErr) || rpcErr.Code != -32602 {
				t.Fatalf("expected -32602 invalid_params, got %v", err)
			}
		})
	}
}

func TestShapeToolResult(t *testing.T) {
	okEnv := `{"ok":true,"command":"state","local_time":"2026-12-21T10:00:00+01:00","data":{"phase":"alpha"},"warnings":[]}`
	res := shapeToolResult([]byte(okEnv+"\n"), nil, exitOK)
	if res.IsError || res.Error != nil || len(res.Content) != 1 || res.Content[0].Text != okEnv {
		t.Fatalf("success shape: %+v", res)
	}

	guardrailEnv := `{"ok":false,"command":"send","local_time":"2026-12-21T10:00:00+01:00","error":{"code":"preflight_missing","exit":3,"family":"guardrail","message":"No pre-flight was given","reason":"no pre-flight","fix":"open a new pre-flight"},"refusal":"no pre-flight","refusals":[{"code":"preflight_absent","reason":"no pre-flight","rule":"preflight"}]}`
	res = shapeToolResult([]byte(guardrailEnv+"\n"), nil, core.ExitGuardrail)
	if !res.IsError || res.Error == nil {
		t.Fatalf("guardrail shape must set IsError and Error: %+v", res)
	}
	if res.Error.Code != "preflight_missing" || res.Error.Exit != 3 || len(res.Error.Refusals) != 1 {
		t.Fatalf("guardrail error details lost: %+v", res.Error)
	}
	if len(res.Content) != 1 || res.Content[0].Text != guardrailEnv {
		t.Fatalf("guardrail content mismatch: %+v", res.Content)
	}

	crashRes := shapeToolResult(nil, []byte("boom"), exitCrash)
	if !crashRes.IsError || crashRes.Error == nil || crashRes.Error.Exit != exitCrash || crashRes.Error.Code != core.CodeExternal {
		t.Fatalf("crash fallback shape: %+v", crashRes)
	}
}

func TestMCPUnsealedSendNegativeCaseAndNoAlternateWritePath(t *testing.T) {
	// Negative guardrail case (#677): calling `send` over MCP without `--preflight` builds the plain
	// CLI `send` vector (zero bypass), never invokes any write outside the child runner, and surfaces
	// exit 3 / `preflight_missing` when the child refuses it. Unknown properties fail with -32602 before
	// the child runner is invoked.
	var captured [][]string
	guardrailEnv := `{"ok":false,"command":"send","error":{"code":"preflight_missing","exit":3,"family":"guardrail","message":"No pre-flight was given","reason":"no pre-flight","fix":"open a new pre-flight"}}`

	runner := &mcpToolRunner{
		exe: "/usr/local/bin/visum",
		env: []string{"ASSISTANT_DB=/tmp/demo.db"},
		execFn: func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
			captured = append(captured, slices.Clone(argv))
			return []byte(guardrailEnv), nil, core.ExitGuardrail, nil
		},
	}
	reg, err := buildMCPRegistry(runner)
	if err != nil {
		t.Fatalf("buildMCPRegistry: %v", err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","method":"initialize","id":1}`,
		`{"jsonrpc":"2.0","method":"tools/list","id":2}`,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"send","arguments":{"message":12,"text":"hello"}},"id":3}`,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"send","arguments":{"message":12,"bogus":true}},"id":4}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	srv := mcp.NewServer(reg, strings.NewReader(input), &out, mcp.ServerOptions{
		Info: mcp.ServerInfo{Name: "visum", Version: version},
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 responses, got %d in %q", len(lines), out.String())
	}

	// 1. initialize reports visum + binary version
	var initResp map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatal(err)
	}
	serverInfo := initResp["result"].(map[string]any)["serverInfo"].(map[string]any)
	if serverInfo["name"] != "visum" || serverInfo["version"] != version {
		t.Fatalf("serverInfo: %v", serverInfo)
	}

	// 2. tools/list has every tool of the default listing
	var listResp map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatal(err)
	}
	listed := listResp["result"].(map[string]any)["tools"].([]any)
	if want := len(mcpToolSpecs(mcpListing{})); len(listed) != want {
		t.Fatalf("tools/list count: got %d, want %d", len(listed), want)
	}

	// 3. Unsealed send ran plain CLI `send` through the child runner and surfaced exit 3 / preflight_missing
	if len(captured) != 1 {
		t.Fatalf("expected exactly 1 child call (unknown-property call must not run child), got %d", len(captured))
	}
	wantArgv := []string{"--json", "send", "--message", "12", "--text", "hello"}
	if !slices.Equal(captured[0], wantArgv) {
		t.Fatalf("send argv: got %q, want %q", captured[0], wantArgv)
	}
	var sendResp map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &sendResp); err != nil {
		t.Fatal(err)
	}
	sendResult := sendResp["result"].(map[string]any)
	if sendResult["isError"] != true {
		t.Fatalf("send must report isError=true: %v", sendResult)
	}
	sendErr := sendResult["error"].(map[string]any)
	if sendErr["code"] != "preflight_missing" || sendErr["exit"] != float64(3) {
		t.Fatalf("send error block: %v", sendErr)
	}

	// 4. Unknown property returned -32602 Invalid params without calling child runner
	var badResp map[string]any
	if err := json.Unmarshal([]byte(lines[3]), &badResp); err != nil {
		t.Fatal(err)
	}
	if badResp["error"].(map[string]any)["code"] != float64(-32602) {
		t.Fatalf("expected -32602 for unknown property, got %v", badResp)
	}
}

// The follow writes change what reaches the owner: without their words the call stops before the child
// runner, and with them it is the plain CLI verb, whose gate judges the approval.
func TestMCPFollowWritesNeedTheOwnersApproval(t *testing.T) {
	var captured [][]string
	runner := &mcpToolRunner{
		exe: "/usr/local/bin/visum",
		env: []string{"ASSISTANT_DB=/tmp/demo.db"},
		execFn: func(_ context.Context, argv []string) ([]byte, []byte, int, error) {
			captured = append(captured, slices.Clone(argv))
			return []byte(`{"ok":false,"error":{"code":"approval_missing","exit":3,"family":"guardrail","message":"No approval","reason":"no approval"}}`),
				nil, core.ExitGuardrail, nil
		},
	}
	reg, err := buildMCPRegistry(runner)
	if err != nil {
		t.Fatalf("buildMCPRegistry: %v", err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"follow_set","arguments":{"person":"x","level":"mute"}},"id":1}`,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"follow_priority","arguments":{"id":3,"priority":"1"}},"id":2}`,
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"follow_priority","arguments":{"id":3,"priority":"1","approval":"t"}},"id":3}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	srv := mcp.NewServer(reg, strings.NewReader(input), &out, mcp.ServerOptions{
		Info: mcp.ServerInfo{Name: "visum", Version: version},
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 responses, got %d in %q", len(lines), out.String())
	}
	for _, line := range lines[:2] {
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatal(err)
		}
		refusal, ok := resp["error"].(map[string]any)
		if !ok || refusal["code"] != float64(-32602) || refusal["data"] != "missing required property: approval" {
			t.Fatalf("expected -32602 naming approval, got %v", resp)
		}
	}
	wantArgv := []string{"--json", "follow", "priority", "--approval", "t", "3", "1"}
	if len(captured) != 1 || !slices.Equal(captured[0], wantArgv) {
		t.Fatalf("child calls: got %q, want only %q", captured, wantArgv)
	}
}
