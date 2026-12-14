// Interactive CLI pairing for Google Messages using a Google account (Gaia cookies + emoji verification).
//
// QR pairing is intentionally absent because Google Messages on Google-account-linked phones requires
// Gaia emoji pairing. Cookies and session keys are never printed or logged, and the resulting session
// is written atomically with 0600 permissions inside a 0700 directory.
package pair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"

	"github.com/human-in-command/visum/bridges/gmessages/internal/bridge"
)

// Options controls one Google account + emoji pairing run.
type Options struct {
	SessionPath  string
	CookiesFile  string
	BotGuardFile string
	EmojiFile    string
	Timeout      time.Duration
	JSONOutput   bool
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
}

// ReauthOptions controls one cookie-only re-authentication against an existing paired Google account session.
type ReauthOptions struct {
	SessionPath string
	CookiesFile string
	Timeout     time.Duration
	JSONOutput  bool
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
}

type jsonEvent struct {
	Event   string `json:"event"`
	Emoji   string `json:"emoji,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Session string `json:"session,omitempty"`
}

func emitEvent(out io.Writer, asJSON bool, ev jsonEvent) {
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(ev)
		return
	}
	switch ev.Event {
	case "emoji":
		_, _ = fmt.Fprintf(out, "EMOJI=%s\n", ev.Emoji)
	case "paired":
		_, _ = fmt.Fprintf(out, "PAIRED=true mode=%s session=%s\n", ev.Mode, ev.Session)
	case "reauthenticated":
		_, _ = fmt.Fprintf(out, "REAUTH=true mode=%s session=%s\n", ev.Mode, ev.Session)
	}
}

func readSecretInput(path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		return io.ReadAll(io.LimitReader(stdin, 256*1024))
	}
	if err := bridge.CheckPrivateFileMode(path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// Run executes Google account + emoji pairing and writes the resulting session file in 0600 mode.
func Run(ctx context.Context, opts Options) error {
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if strings.TrimSpace(opts.SessionPath) == "" {
		return errors.New("session path is required")
	}
	if strings.TrimSpace(opts.CookiesFile) == "" {
		return errors.New("--cookies-file is required (pass '-' to read from stdin)")
	}
	if opts.CookiesFile == "-" && opts.BotGuardFile == "-" {
		return errors.New("--cookies-file and --botguard-file cannot both read from stdin")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 3 * time.Minute
	}

	rawCookies, err := readSecretInput(opts.CookiesFile, opts.Stdin)
	if err != nil {
		return fmt.Errorf("read cookies: %w", err)
	}
	cookies, err := bridge.ParseGoogleCookies(rawCookies)
	if err != nil {
		return err
	}

	var bgToken *libgm.BotGuardToken
	if strings.TrimSpace(opts.BotGuardFile) != "" {
		rawBG, bgErr := readSecretInput(opts.BotGuardFile, opts.Stdin)
		if bgErr != nil {
			return fmt.Errorf("read botguard file: %w", bgErr)
		}
		bgToken, err = libgm.ParseBotGuardToken(strings.TrimSpace(string(rawBG)))
		if err != nil {
			return errors.New("invalid BotGuard token JSON")
		}
	}

	ad := libgm.NewAuthData()
	ad.SetCookies(cookies)
	// zerolog.Nop() ensures libgm never logs cookies, account emails, or pairing keys.
	cli := libgm.NewClient(ad, nil, zerolog.Nop(), bridge.NewLibGMHTTPSettings())
	cli.SetEventHandler(func(any) {})

	fetchCtx, fetchCancel := context.WithTimeout(ctx, 20*time.Second)
	err = cli.FetchConfig(fetchCtx)
	fetchCancel()
	if err != nil {
		return errors.New("failed to fetch Google Messages web configuration")
	}
	if strings.TrimSpace(cli.Config.GetDeviceInfo().GetEmail()) == "" {
		return errors.New("cookies are not signed into a Google account (export cookies from an isolated Firefox profile without signing out)")
	}

	bgCtx, bgCancel := context.WithCancel(ctx)
	defer bgCancel()

	startCtx, startCancel := context.WithTimeout(ctx, 45*time.Second)
	emoji, ps, err := cli.StartGaiaPairing(startCtx, bgCtx, bgToken)
	startCancel()
	if err != nil {
		cli.Disconnect()
		return errors.New("failed to start Google account pairing (verify cookies and Google account sign-in)")
	}

	if strings.TrimSpace(opts.EmojiFile) != "" {
		if writeErr := bridge.WritePrivateFile(opts.EmojiFile, []byte(emoji+"\n")); writeErr != nil {
			cli.Disconnect()
			return fmt.Errorf("write emoji file: %w", writeErr)
		}
	}

	emitEvent(opts.Stdout, opts.JSONOutput, jsonEvent{Event: "emoji", Emoji: emoji})
	if f, ok := opts.Stdout.(*os.File); ok {
		_ = f.Sync()
	}
	_, _ = fmt.Fprintln(opts.Stderr, "On your phone: open Google Messages, accept the pairing prompt, and tap the matching emoji.")

	waitCtx, waitCancel := context.WithTimeout(ctx, opts.Timeout)
	defer waitCancel()
	_, err = cli.FinishGaiaPairing(waitCtx, ps)
	cli.Disconnect()
	if err != nil {
		return errors.New("pairing did not complete (timed out or cancelled on the phone)")
	}

	if err := bridge.SaveSession(opts.SessionPath, cli.AuthData); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	emitEvent(opts.Stdout, opts.JSONOutput, jsonEvent{
		Event:   "paired",
		Mode:    "google",
		Session: opts.SessionPath,
	})
	return nil
}

// Reauth replaces the Google cookies on an existing paired session without repeating emoji pairing,
// verifying the cookies against /web/config, account ownership, and Connect before saving atomically in 0600.
func Reauth(ctx context.Context, opts ReauthOptions) error {
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if strings.TrimSpace(opts.SessionPath) == "" {
		return errors.New("session path is required")
	}
	if strings.TrimSpace(opts.CookiesFile) == "" {
		return errors.New("--cookies-file is required (pass '-' to read from stdin)")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 45 * time.Second
	}

	ad, err := bridge.LoadSession(opts.SessionPath)
	if err != nil {
		return fmt.Errorf("load existing session: %w", err)
	}
	if !bridge.CanReauthSession(ad) {
		return errors.New("existing session is not a paired Google account session; run 'pair' instead")
	}

	rawCookies, err := readSecretInput(opts.CookiesFile, opts.Stdin)
	if err != nil {
		return fmt.Errorf("read cookies: %w", err)
	}
	cookies, err := bridge.ParseGoogleCookies(rawCookies)
	if err != nil {
		return err
	}

	ad.SetCookies(cookies)
	// zerolog.Nop() ensures libgm never logs cookies, account emails, or pairing keys.
	cli := libgm.NewClient(ad, nil, zerolog.Nop(), bridge.NewLibGMHTTPSettings())
	cli.SetEventHandler(func(any) {})

	opCtx, opCancel := context.WithTimeout(ctx, opts.Timeout)
	defer opCancel()

	if err := cli.FetchConfig(opCtx); err != nil {
		return errors.New("failed to fetch Google Messages web configuration with new cookies")
	}
	email := strings.TrimSpace(cli.Config.GetDeviceInfo().GetEmail())
	if email == "" {
		return errors.New("new cookies are not signed into a Google account (export cookies from an isolated Firefox profile without signing out)")
	}
	if expected := strings.TrimSpace(ad.Mobile.GetSourceID()); expected != "" && !strings.EqualFold(email, expected) {
		return errors.New("new cookies belong to a different Google account than the paired session")
	}
	if err := cli.Connect(opCtx); err != nil {
		cli.Disconnect()
		return errors.New("existing pairing could not reconnect with new cookies; run 'pair' to re-pair")
	}
	cli.Disconnect()

	if err := bridge.SaveSession(opts.SessionPath, cli.AuthData); err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	emitEvent(opts.Stdout, opts.JSONOutput, jsonEvent{
		Event:   "reauthenticated",
		Mode:    "google",
		Session: opts.SessionPath,
	})
	return nil
}
