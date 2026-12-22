// The external control-channel bridge (ported from `assistant/pont.py`): the configured executable
// is run directly, never through a shell, with one JSON payload on stdin and one JSON answer on
// stdout. Four actions exist — wake, post, ask, read — and every failure answers as a named external
// or configuration failure carrying no payload, secret or account data.
package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// The catalogue codes of a bridge failure, by their internal names.
const (
	codeConfigInvalid = "config_invalide" //nolint:misspell // catalogue internal code
	codeBridgeFailed  = "pont_echec"      //nolint:misspell // catalogue internal code
)

// DefaultTimeoutSeconds is the bridge delay when [bridge] timeout_s says nothing.
const DefaultTimeoutSeconds = 60

// MaxWakeRunes and MaxSummaryRunes are the length limits of a wake text and of a summary.
const (
	MaxWakeRunes    = 200
	MaxSummaryRunes = 200
)

// RunResult is one finished bridge run: its code and both captured streams.
type RunResult struct {
	Code   int
	Stdout string
	Stderr string
}

// Runner runs the bridge executable with input on stdin. The real runner is exec.Command directly;
// tests inject a stand-in so no process is launched.
type Runner func(ctx context.Context, argv []string, input string, timeout time.Duration) (RunResult, error)

// Bridge is the configured control bridge. It implements core.Bridge: Notify wakes the owner channel
// and decides nothing by itself.
type Bridge struct {
	conf core.Config
	run  Runner
}

var _ core.Bridge = (*Bridge)(nil)

// New is the bridge of a configuration, with an injected runner (nil keeps the real one).
func New(conf core.Config, run Runner) *Bridge {
	if run == nil {
		run = runReal
	}
	return &Bridge{conf: conf, run: run}
}

// NewDefault is the bridge of a configuration with the real process runner.
func NewDefault(conf core.Config) *Bridge { return New(conf, nil) }

// Notify implements core.Bridge with the wake action.
func (b *Bridge) Notify(ctx context.Context, text string) error {
	ok, detail := b.Wake(ctx, text)
	if ok {
		return nil
	}
	return &core.AppError{Code: codeBridgeFailed, Reason: detail}
}

// Wake is the wake action: it answers (true, detail) on success and (false, reason) otherwise,
// including an empty or overlong text refused before any call.
func (b *Bridge) Wake(ctx context.Context, text string) (bool, string) {
	line := strings.TrimSpace(text)
	if line == "" {
		return false, "refused: empty wake text"
	}
	if count := len([]rune(line)); count > MaxWakeRunes {
		return false, fmt.Sprintf("refused: wake text exceeds %d chars (%d)", MaxWakeRunes, count)
	}
	fields := []core.Field{field("text", core.StringValue(line))}
	if thread := b.wakeChannel(); thread != "" {
		fields = []core.Field{field("channel", core.StringValue(thread)), fields[0]}
	}
	data, err := b.call(ctx, payload("wake", fields...))
	if err != nil {
		return false, err.Error()
	}
	if detail := dataText(data, "detail"); detail != "" {
		return true, detail
	}
	return true, "ok"
}

// wakeChannel is `[bridge] channel` trimmed: the thread wake-ups go to, empty when unset (the request then has no
// `channel` and the bridge chooses). It is not checked: a bridge may name its threads.
func (b *Bridge) wakeChannel() string {
	value, _ := b.conf.Value("bridge", "channel")
	return strings.TrimSpace(value)
}

// PostOptions are the optional fields of the post action.
type PostOptions struct {
	Summary string
	ReplyTo *core.Value
}

// PostResult is the answer of a post: the message identifier the bridge returned, and its whole answer.
type PostResult struct {
	MessageID core.Value
	Data      core.Value
}

// Post is the post action.
func (b *Bridge) Post(ctx context.Context, channel, text string, opts PostOptions) (PostResult, error) {
	fields := []core.Field{field("channel", core.StringValue(channel)), field("text", core.StringValue(text))}
	if opts.Summary != "" {
		fields = append(fields, field("summary", core.StringValue(truncateRunes(opts.Summary, MaxSummaryRunes))))
	}
	if opts.ReplyTo != nil {
		fields = append(fields, field("reply_to", *opts.ReplyTo))
	}
	data, err := b.call(ctx, payload("post", fields...))
	if err != nil {
		return PostResult{}, err
	}
	return PostResult{MessageID: dataValue(data, "message_id"), Data: data}, nil
}

// AskOptions are the optional fields of the ask action.
type AskOptions struct {
	Options     []string
	Recommended *int
	Summary     string
	To          string
}

// AskResult is the answer of an ask: the message identifier the bridge returned, and its whole answer.
type AskResult struct {
	MessageID core.Value
	Data      core.Value
}

// Ask is the ask action.
func (b *Bridge) Ask(ctx context.Context, channel, text string, opts AskOptions) (AskResult, error) {
	fields := []core.Field{field("channel", core.StringValue(channel)), field("text", core.StringValue(text))}
	if len(opts.Options) > 0 {
		items := make([]core.Value, len(opts.Options))
		for i, option := range opts.Options {
			items[i] = core.StringValue(option)
		}
		fields = append(fields, field("options", core.ListValue(items)))
	}
	if opts.Recommended != nil {
		fields = append(fields, field("recommended", core.IntValue(int64(*opts.Recommended))))
	}
	if opts.Summary != "" {
		fields = append(fields, field("summary", core.StringValue(truncateRunes(opts.Summary, MaxSummaryRunes))))
	}
	if opts.To != "" {
		fields = append(fields, field("to", core.StringValue(opts.To)))
	}
	data, err := b.call(ctx, payload("ask", fields...))
	if err != nil {
		return AskResult{}, err
	}
	return AskResult{MessageID: dataValue(data, "message_id"), Data: data}, nil
}

// Read is the read action: the message it names, or found=false when the bridge answers null. The
// message identifier travels as an opaque JSON value, as the bridge returns it.
func (b *Bridge) Read(ctx context.Context, channel string, messageID core.Value) (core.Value, bool, error) {
	data, err := b.call(ctx, payload("read",
		field("channel", core.StringValue(channel)),
		field("message_id", messageID),
	))
	if err != nil {
		return core.Value{}, false, err
	}
	message, present := data.Object.Get("message")
	if !present || message.Kind == core.ValueNull {
		return core.NullValue(), false, nil
	}
	if message.Kind != core.ValueObject {
		return core.Value{}, false, &core.AppError{Code: codeBridgeFailed,
			Reason: "bridge read returned invalid message object"}
	}
	return message, true, nil
}

// call runs one payload and answers the object of a successful bridge answer.
func (b *Bridge) call(ctx context.Context, body core.Value) (core.Value, error) {
	argv, err := BridgeCommand(b.conf)
	if err != nil {
		return core.Value{}, err
	}
	timeout, err := BridgeTimeout(b.conf)
	if err != nil {
		return core.Value{}, err
	}
	input, err := core.EncodeJSON(body, false)
	if err != nil {
		return core.Value{}, &core.AppError{Code: codeBridgeFailed, Reason: "encode the bridge payload"}
	}
	result, err := b.run(ctx, argv, input, timeout)
	if err != nil {
		return core.Value{}, err
	}
	return analyzeResponse(result)
}

// BridgeCommand parses [bridge] cmd into an argv, without a shell: quotes and escapes are resolved
// the POSIX way and a leading ~ of the executable expands to the account home.
func BridgeCommand(conf core.Config) ([]string, error) {
	raw := ""
	if conf != nil {
		value, _ := conf.Value("bridge", "cmd")
		raw = strings.TrimSpace(value)
	}
	if raw == "" {
		return nil, &core.AppError{Code: codeConfigInvalid, Reason: missingCommandReason(conf)}
	}
	argv, err := SplitCommand(raw)
	if err != nil {
		return nil, &core.AppError{Code: codeConfigInvalid,
			Reason: fmt.Sprintf("invalid [bridge] cmd setting (%s)", err.Error())}
	}
	if len(argv) == 0 {
		return nil, &core.AppError{Code: codeConfigInvalid, Reason: missingCommandReason(conf)}
	}
	argv[0] = expandUser(argv[0])
	return argv, nil
}

// missingCommandReason names every `[bridge]` key the configuration lacks, `cmd` first, and where the whole block is
// explained.
func missingCommandReason(conf core.Config) string {
	missing := core.BridgeMissingKeys(conf, "cmd")
	if len(missing) == 0 {
		missing = []string{"cmd"}
	}
	return "missing " + core.BridgeMissingText(missing) +
		" setting: configure the external bridge executable (`visum help bridge` shows the whole block)"
}

// BridgeTimeout is [bridge] timeout_s: a positive number of seconds, at least one, else the default.
func BridgeTimeout(conf core.Config) (time.Duration, error) {
	raw := ""
	if conf != nil {
		value, _ := conf.Value("bridge", "timeout_s")
		raw = strings.TrimSpace(value)
	}
	if raw == "" {
		return time.Duration(DefaultTimeoutSeconds) * time.Second, nil
	}
	seconds, err := strconv.Atoi(raw)
	if err != nil {
		return 0, &core.AppError{Code: codeConfigInvalid,
			Reason: "invalid [bridge] timeout_s: expected positive integer"}
	}
	if seconds < 1 {
		seconds = 1
	}
	return time.Duration(seconds) * time.Second, nil
}

// analyzeResponse is the pure reading of one bridge answer.
func analyzeResponse(result RunResult) (core.Value, error) {
	stdout := strings.TrimSpace(result.Stdout)
	stderr := strings.TrimSpace(result.Stderr)
	failed := func(reason string) (core.Value, error) {
		return core.Value{}, &core.AppError{Code: codeBridgeFailed, Reason: reason}
	}
	if result.Code != 0 {
		switch {
		case stderr != "":
			return failed(stderr)
		case stdout != "":
			return failed(stdout)
		default:
			return failed(fmt.Sprintf("exit code %d", result.Code))
		}
	}
	if stdout == "" {
		if stderr != "" {
			return failed(stderr)
		}
		return failed("empty bridge response")
	}
	var data core.Value
	if err := data.UnmarshalJSON([]byte(stdout)); err != nil {
		return failed(fmt.Sprintf("invalid JSON from bridge (%s): %s", err.Error(), truncateRunes(stdout, 200)))
	}
	if data.Kind != core.ValueObject {
		return failed("bridge JSON response must be an object")
	}
	if okValue, present := data.Object.Get("ok"); !present || okValue.Kind != core.ValueBool || !okValue.Bool {
		reason := dataText(data, "error")
		switch {
		case reason != "":
		case stderr != "":
			reason = stderr
		default:
			reason = "bridge returned ok=false"
		}
		return failed(reason)
	}
	return data, nil
}

// runReal runs the executable directly with input on stdin and the timeout as its bound.
func runReal(ctx context.Context, argv []string, input string, timeout time.Duration) (RunResult, error) {
	if len(argv) == 0 {
		return RunResult{}, &core.AppError{Code: codeConfigInvalid,
			Reason: "missing [bridge] cmd setting: configure the external bridge executable"}
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(input)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	// A child the bridge leaves behind keeps the pipes open: bound the wait for them after the exit.
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	// ErrWaitDelay with a clean exit: the bridge answered and only a leftover child still holds the pipes.
	if err == nil || errors.Is(err, exec.ErrWaitDelay) && bounded.Err() == nil {
		return RunResult{Code: 0, Stdout: stdoutBuf.String(), Stderr: stderrBuf.String()}, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return RunResult{}, ctxErr
	}
	if bounded.Err() != nil {
		return RunResult{}, &core.AppError{Code: codeBridgeFailed,
			Reason: fmt.Sprintf("bridge command timed out after %d s", int(timeout.Seconds()))}
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return RunResult{Code: exitErr.ExitCode(), Stdout: stdoutBuf.String(), Stderr: stderrBuf.String()}, nil
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return RunResult{}, &core.AppError{Code: codeBridgeFailed,
			Reason: "bridge executable not found: " + argv[0]}
	}
	return RunResult{}, &core.AppError{Code: codeBridgeFailed,
		Reason: fmt.Sprintf("failed to launch bridge command: %v", err)}
}

// payload makes one action body, the action field first as the reference writes it.
func payload(action string, fields ...core.Field) core.Value {
	all := append([]core.Field{field("action", core.StringValue(action))}, fields...)
	return core.ObjectValue(core.NewOrderedObject(all...))
}

func field(key string, value core.Value) core.Field { return core.Field{Key: key, Value: value} }

// dataValue is one field of an answer object, null when it is absent.
func dataValue(data core.Value, key string) core.Value {
	if data.Kind != core.ValueObject {
		return core.NullValue()
	}
	if value, present := data.Object.Get(key); present {
		return value
	}
	return core.NullValue()
}

// dataText renders one field of an answer as the reference renders it with str(): its text, its
// number, True or False, and nothing for null or an absent field.
func dataText(data core.Value, key string) string {
	if data.Kind != core.ValueObject {
		return ""
	}
	value, present := data.Object.Get(key)
	if !present {
		return ""
	}
	switch value.Kind {
	case core.ValueString:
		return value.Text
	case core.ValueInt:
		return strconv.FormatInt(value.Int, 10)
	case core.ValueFloat:
		return core.PythonRepr(value.Float)
	case core.ValueBool:
		if value.Bool {
			return "True"
		}
		return "False"
	case core.ValueNull, core.ValueList, core.ValueObject:
		return ""
	default:
		return ""
	}
}

// truncateRunes cuts s to at most n runes, the way a Python slice cuts code points.
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
