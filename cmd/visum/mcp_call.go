// Argument-vector construction, child execution, and result shaping for `visum mcp` (#677): every MCP
// `tools/call` becomes the exact Visum CLI invocation (`--json [--db ...] [--as ...] <object> [verb...]
// [options] [positionals]`) run as a child of this binary with empty stdin, so every write passes through
// the CLI's native guardrails without any alternate write path.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/mcp"
)

// execRunnerFunc runs the binary with argv and returns (stdout, stderr, exitCode, err).
type execRunnerFunc func(ctx context.Context, argv []string) (stdout []byte, stderr []byte, exitCode int, err error)

// mcpToolRunner builds CLI calls for compiled MCP tools and executes them as child processes.
type mcpToolRunner struct {
	exe     string
	env     []string
	db      string
	actor   string
	listing mcpListing // what tools/list shows, read once when the server starts
	execFn  execRunnerFunc
}

func newMCPToolRunner(exe string, environ []string, db, actor string) *mcpToolRunner {
	r := &mcpToolRunner{
		exe:   exe,
		env:   childEnv(environ, nil),
		db:    db,
		actor: actor,
	}
	r.execFn = r.runChild
	return r
}

// mcpChildEnv is the environment of the children: the server's, with the key given by --client-key over the variable.
// The key never goes into the arguments of a child.
func mcpChildEnv(environ []string, flagKey string) []string {
	if flagKey == "" {
		return childEnv(environ, nil)
	}
	return childEnv(environ, map[string]string{envClientKey: flagKey})
}

// buildMCPRegistry compiles the MCP tools from the catalogue and registers their handlers. A tool the role of the
// key does not allow is registered hidden: calling it runs the command, whose gate refuses it (#800).
func buildMCPRegistry(runner *mcpToolRunner) (*mcp.Registry, error) {
	cat, err := loadHelpCatalogue()
	if err != nil {
		return nil, fmt.Errorf("load help catalogue: %w", err)
	}
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		return nil, fmt.Errorf("load english translator: %w", err)
	}
	tools, err := compileMCPTools(cat, tr, mcpListing{all: runner.listing.all})
	if err != nil {
		return nil, err
	}
	reg := mcp.NewRegistry()
	for _, compiled := range tools {
		tool := compiled
		leaf, _ := commandOf(tool.spec.catalogueKey)
		if err := reg.Register(&mcp.Tool{
			Hidden:      !leaf.listedAsTool(runner.listing),
			Name:        tool.spec.name,
			Description: tool.description,
			InputSchema: tool.inputSchema,
			Handler: func(ctx context.Context, args json.RawMessage) (mcp.ToolResult, error) {
				return runner.invoke(ctx, tool, args)
			},
		}); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

func (r *mcpToolRunner) invoke(ctx context.Context, tool mcpCompiledTool, rawArgs json.RawMessage) (mcp.ToolResult, error) {
	argv, err := buildToolArgv(tool, r.db, r.actor, rawArgs)
	if err != nil {
		return mcp.ToolResult{}, err
	}
	stdout, stderr, exitCode, runErr := r.execFn(ctx, argv)
	if runErr != nil {
		return mcp.ToolResult{}, runErr
	}
	return shapeToolResult(stdout, stderr, exitCode), nil
}

func (r *mcpToolRunner) runChild(ctx context.Context, argv []string) ([]byte, []byte, int, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, r.exe, argv...) //nolint:gosec // binary is os.Executable(); argv is validated against catalogue
	cmd.Env = r.env
	cmd.Stdin = bytes.NewReader(nil)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), stderr.Bytes(), exitOK, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return stdout.Bytes(), stderr.Bytes(), exit.ExitCode(), nil
	}
	if ctx.Err() != nil {
		return nil, nil, exitCrash, ctx.Err()
	}
	return stdout.Bytes(), stderr.Bytes(), exitCrash, nil
}

// buildToolArgv validates rawArgs against tool's schema and builds the exact CLI argument vector.
// Unknown properties, missing required properties, and type mismatches fail with *mcp.JSONRPCError (-32602).
func buildToolArgv(tool mcpCompiledTool, globalDB, globalActor string, rawArgs json.RawMessage) ([]string, error) {
	argsMap, err := decodeArgumentsObject(rawArgs)
	if err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(argsMap)) {
		if _, known := tool.byName[key]; !known {
			return nil, mcp.NewInvalidParamsError("unknown property: " + key)
		}
	}

	argv := []string{"--json"}
	if globalDB != "" {
		argv = append(argv, "--db", globalDB)
	}
	if globalActor != "" && globalActor != "assistant" {
		argv = append(argv, "--as", globalActor)
	}
	argv = append(argv, tool.spec.command...)

	for _, opt := range tool.options {
		tokens, err := optionTokensFor(opt, argsMap)
		if err != nil {
			return nil, err
		}
		argv = append(argv, tokens...)
	}

	posTokens, err := positionalTokensFor(tool.positionals, argsMap)
	if err != nil {
		return nil, err
	}
	argv = append(argv, posTokens...)
	return argv, nil
}

func decodeArgumentsObject(rawArgs json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]json.RawMessage{}, nil
	}
	if trimmed[0] != '{' {
		return nil, mcp.NewInvalidParamsError("arguments must be a JSON object")
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, mcp.NewInvalidParamsError("arguments must be a JSON object")
	}
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	return out, nil
}

func optionTokensFor(opt mcpCompiledProp, argsMap map[string]json.RawMessage) ([]string, error) {
	raw, present := argsMap[opt.name]
	if !present || isJSONNull(raw) {
		if opt.required {
			return nil, mcp.NewInvalidParamsError("missing required property: " + opt.name)
		}
		return nil, nil
	}
	switch opt.kind {
	case propBool:
		val, ok := parseJSONBool(raw)
		if !ok {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be a boolean", opt.name))
		}
		if !val {
			return nil, nil
		}
		return []string{opt.flag}, nil
	case propInt:
		val, ok := parseJSONInt(raw)
		if !ok {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be an integer", opt.name))
		}
		return []string{opt.flag, strconv.FormatInt(val, 10)}, nil
	case propString:
		return singleStringOptionTokens(opt, raw)
	case propStringArray:
		return stringArrayOptionTokens(opt, raw)
	case propIntArray:
		return intArrayOptionTokens(opt, raw)
	default:
		return nil, nil
	}
}

func singleStringOptionTokens(opt mcpCompiledProp, raw json.RawMessage) ([]string, error) {
	val, ok := parseJSONString(raw)
	if !ok {
		return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be a string", opt.name))
	}
	if len(opt.choices) > 0 && !slices.Contains(opt.choices, val) {
		return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be one of: %s", opt.name, strings.Join(opt.choices, ", ")))
	}
	if opt.optionalValue && val == "" {
		return []string{opt.flag}, nil
	}
	if looksLikeOption(val) {
		return []string{opt.flag + "=" + val}, nil
	}
	return []string{opt.flag, val}, nil
}

func stringArrayOptionTokens(opt mcpCompiledProp, raw json.RawMessage) ([]string, error) {
	items, ok := parseJSONStringArray(raw)
	if !ok {
		return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be an array of strings", opt.name))
	}
	if len(items) == 0 {
		return nil, nil
	}
	for _, item := range items {
		if len(opt.choices) > 0 && !slices.Contains(opt.choices, item) {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s items must be one of: %s", opt.name, strings.Join(opt.choices, ", ")))
		}
	}
	if opt.variadic {
		return append([]string{opt.flag}, items...), nil
	}
	tokens := make([]string, 0, len(items)*2)
	for _, item := range items {
		if looksLikeOption(item) {
			tokens = append(tokens, opt.flag+"="+item)
			continue
		}
		tokens = append(tokens, opt.flag, item)
	}
	return tokens, nil
}

func intArrayOptionTokens(opt mcpCompiledProp, raw json.RawMessage) ([]string, error) {
	items, ok := parseJSONIntArray(raw)
	if !ok {
		return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be an array of integers", opt.name))
	}
	if len(items) == 0 {
		return nil, nil
	}
	if opt.variadic {
		tokens := make([]string, 0, len(items)+1)
		tokens = append(tokens, opt.flag)
		for _, item := range items {
			tokens = append(tokens, strconv.FormatInt(item, 10))
		}
		return tokens, nil
	}
	tokens := make([]string, 0, len(items)*2)
	for _, item := range items {
		tokens = append(tokens, opt.flag, strconv.FormatInt(item, 10))
	}
	return tokens, nil
}

func positionalTokensFor(positionals []mcpCompiledProp, argsMap map[string]json.RawMessage) ([]string, error) {
	var values []string
	for _, pos := range positionals {
		raw, present := argsMap[pos.name]
		if !present || isJSONNull(raw) {
			if pos.required {
				return nil, mcp.NewInvalidParamsError("missing required property: " + pos.name)
			}
			continue
		}
		tokens, err := positionalItemTokens(pos, raw)
		if err != nil {
			return nil, err
		}
		values = append(values, tokens...)
	}
	if len(values) == 0 {
		return nil, nil
	}
	for _, v := range values {
		if looksLikeOption(v) {
			return append([]string{"--"}, values...), nil
		}
	}
	return values, nil
}

func positionalItemTokens(pos mcpCompiledProp, raw json.RawMessage) ([]string, error) {
	switch pos.kind {
	case propInt:
		val, ok := parseJSONInt(raw)
		if !ok {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be an integer", pos.name))
		}
		return []string{strconv.FormatInt(val, 10)}, nil
	case propString:
		val, ok := parseJSONString(raw)
		if !ok {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be a string", pos.name))
		}
		if len(pos.choices) > 0 && !slices.Contains(pos.choices, val) {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be one of: %s", pos.name, strings.Join(pos.choices, ", ")))
		}
		return []string{val}, nil
	case propStringArray:
		items, ok := parseJSONStringArray(raw)
		if !ok {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be an array of strings", pos.name))
		}
		return items, nil
	case propIntArray:
		items, ok := parseJSONIntArray(raw)
		if !ok {
			return nil, mcp.NewInvalidParamsError(fmt.Sprintf("property %s must be an array of integers", pos.name))
		}
		out := make([]string, len(items))
		for i, n := range items {
			out[i] = strconv.FormatInt(n, 10)
		}
		return out, nil
	case propBool:
		return nil, mcp.NewInvalidParamsError(fmt.Sprintf("unsupported positional boolean property %s", pos.name))
	default:
		return nil, nil
	}
}

// shapeToolResult turns a child invocation's (stdout, stderr, exitCode) into an MCP CallToolResult.
// On non-zero exit, IsError is true and ToolResult.Error carries the exit code and error code.
func shapeToolResult(stdout, stderr []byte, exitCode int) mcp.ToolResult {
	text := strings.TrimSpace(string(stdout))
	if exitCode == exitOK {
		return mcp.ToolResult{
			Content: []mcp.Content{{Type: "text", Text: text}},
			IsError: false,
		}
	}

	var env struct {
		Error    *mcp.ToolError `json:"error"`
		Refusals []core.Refusal `json:"refusals"`
	}
	if text != "" && json.Unmarshal([]byte(text), &env) == nil && env.Error != nil {
		if env.Error.Exit == 0 {
			env.Error.Exit = exitCode
		}
		if len(env.Refusals) > 0 && len(env.Error.Refusals) == 0 {
			env.Error.Refusals = env.Refusals
		}
		return mcp.ToolResult{
			Content: []mcp.Content{{Type: "text", Text: text}},
			IsError: true,
			Error:   env.Error,
		}
	}

	fallbackText := text
	if fallbackText == "" {
		fallbackText = strings.TrimSpace(string(stderr))
	}
	if fallbackText == "" {
		fallbackText = fmt.Sprintf("visum exited with code %d", exitCode)
	}
	code := core.CodeExternal
	family := "external"
	if exitCode == exitUsage {
		code = "usage"
		family = "usage"
	}
	return mcp.ToolResult{
		Content: []mcp.Content{{Type: "text", Text: fallbackText}},
		IsError: true,
		Error: &mcp.ToolError{
			Code:    code,
			Exit:    exitCode,
			Family:  family,
			Message: fallbackText,
			Reason:  fallbackText,
		},
	}
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func parseJSONBool(raw json.RawMessage) (bool, bool) {
	if isJSONNull(raw) {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, false
	}
	return b, true
}

func parseJSONString(raw json.RawMessage) (string, bool) {
	if isJSONNull(raw) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseJSONInt(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return 0, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var num json.Number
	if err := dec.Decode(&num); err != nil {
		return 0, false
	}
	if extra := dec.Decode(&struct{}{}); !errors.Is(extra, io.EOF) {
		return 0, false
	}
	n, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseJSONStringArray(raw json.RawMessage) ([]string, bool) {
	if isJSONNull(raw) {
		return nil, false
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil || elems == nil {
		return nil, false
	}
	out := make([]string, len(elems))
	for i, elem := range elems {
		s, ok := parseJSONString(elem)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func parseJSONIntArray(raw json.RawMessage) ([]int64, bool) {
	if isJSONNull(raw) {
		return nil, false
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil || elems == nil {
		return nil, false
	}
	out := make([]int64, len(elems))
	for i, elem := range elems {
		n, ok := parseJSONInt(elem)
		if !ok {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}
