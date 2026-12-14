// CLI entry point for visum-gmessages-bridge: loopback REST daemon, Google-account emoji pairing, and token generation.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/human-in-command/visum/bridges/gmessages/internal/bridge"
	"github.com/human-in-command/visum/bridges/gmessages/internal/pair"
)

const (
	defaultListenAddr = "127.0.0.1:8765"
	shutdownTimeout   = 10 * time.Second
)

func defaultConfigDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "visum-gmessages")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	return filepath.Join(home, ".config", "visum-gmessages")
}

func defaultSessionPath() string {
	return filepath.Join(defaultConfigDir(), "session.json")
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `visum-gmessages-bridge — loopback-only REST bridge for Visum Google Messages (via mautrix/gmessages libgm)

Usage:
  visum-gmessages-bridge serve [flags]      Start the loopback-only authenticated REST API
  visum-gmessages-bridge pair [flags]       Pair via Google account + emoji (no QR available)
  visum-gmessages-bridge reauth [flags]     Refresh Google cookies on an existing paired session
  visum-gmessages-bridge token-gen [flags]  Generate a 32-byte random Bearer token
  visum-gmessages-bridge --version          Print bridge version
  visum-gmessages-bridge --help             Show this help
`)
}

func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "--version", "-version", "version":
		_, _ = fmt.Fprintf(stdout, "%s %s\n", bridge.ServiceName, bridge.Version)
		return 0
	case "--help", "-h", "-help", "help":
		printUsage(stdout)
		return 0
	case "pair":
		return cmdPair(args[1:], stdin, stdout, stderr)
	case "reauth":
		return cmdReauth(args[1:], stdin, stdout, stderr)
	case "serve":
		return cmdServe(args[1:], stderr)
	case "token-gen":
		return cmdTokenGen(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command: %s\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func cmdPair(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sessPath := fs.String("session", defaultSessionPath(), "output session JSON path (written in 0600)")
	cookiesFile := fs.String("cookies-file", "", "0600 file containing Google cookies JSON or Cookie header, or '-' for stdin")
	botguardFile := fs.String("botguard-file", "", "optional 0600 file containing BotGuard JSON")
	emojiFile := fs.String("emoji-file", "", "optional 0600 file to write the pairing emoji")
	timeout := fs.Duration("timeout", 3*time.Minute, "max wait for emoji tap on phone")
	jsonOut := fs.Bool("json", false, "emit JSON lines on stdout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *cookiesFile == "" {
		_, _ = fmt.Fprintln(stderr, "error: --cookies-file is required (pass '-' for stdin)")
		return 2
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	err := pair.Run(ctx, pair.Options{
		SessionPath:  *sessPath,
		CookiesFile:  *cookiesFile,
		BotGuardFile: *botguardFile,
		EmojiFile:    *emojiFile,
		Timeout:      *timeout,
		JSONOutput:   *jsonOut,
		Stdin:        stdin,
		Stdout:       stdout,
		Stderr:       stderr,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func cmdReauth(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reauth", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sessPath := fs.String("session", defaultSessionPath(), "existing paired session JSON path (0600)")
	cookiesFile := fs.String("cookies-file", "", "0600 file containing fresh Google cookies JSON or Cookie header, or '-' for stdin")
	timeout := fs.Duration("timeout", 45*time.Second, "max wait for web config and reconnect verification")
	jsonOut := fs.Bool("json", false, "emit JSON lines on stdout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *cookiesFile == "" {
		_, _ = fmt.Fprintln(stderr, "error: --cookies-file is required (pass '-' for stdin)")
		return 2
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	err := pair.Reauth(ctx, pair.ReauthOptions{
		SessionPath: *sessPath,
		CookiesFile: *cookiesFile,
		Timeout:     *timeout,
		JSONOutput:  *jsonOut,
		Stdin:       stdin,
		Stdout:      stdout,
		Stderr:      stderr,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func cmdTokenGen(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("token-gen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outFile := fs.String("out", "", "write token to a 0600 file instead of stdout")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	tok, err := bridge.GenerateToken()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: generate token: %v\n", err)
		return 1
	}
	if *outFile != "" {
		if err := bridge.WritePrivateFile(*outFile, []byte(tok+"\n")); err != nil {
			_, _ = fmt.Fprintf(stderr, "error: write token file: %v\n", err)
			return 1
		}
		_, _ = fmt.Fprintf(stderr, "token written in 0600 to %s\n", *outFile)
		return 0
	}
	_, _ = fmt.Fprintln(stdout, tok)
	return 0
}

func cmdServe(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listenAddr := fs.String("listen", defaultListenAddr, "loopback listen address (127.0.0.1:PORT or [::1]:PORT)")
	sessPath := fs.String("session", defaultSessionPath(), "paired session JSON path (0600)")
	tokenFile := fs.String("token-file", "", "0600 file containing the mandatory Bearer token (fallback: $GMESSAGES_BRIDGE_TOKEN)")
	idemPath := fs.String("idempotency-store", "", "0600 file persisting send idempotency records (default: <session-dir>/idempotency.json)")
	echoWait := fs.Duration("echo-wait", 5*time.Second, "max wait for remote echo after POST /send")
	reqTimeout := fs.Duration("request-timeout", 30*time.Second, "timeout per upstream Google Messages request")
	readOnly := fs.Bool("read-only", false, "refuse POST /send and POST /chats/{id}/read")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	validatedAddr, err := bridge.ValidateLoopbackAddr(*listenAddr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	token, err := bridge.LoadAuthToken(*tokenFile, os.Getenv(bridge.TokenEnvVar))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	storePath := *idemPath
	if storePath == "" && *sessPath != "" {
		storePath = filepath.Join(filepath.Dir(*sessPath), "idempotency.json")
	}
	idemStore, err := bridge.NewIdempotencyStore(storePath, nil)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: load idempotency store: %v\n", err)
		return 1
	}

	logger := bridge.NewSafeLogger(stderr)
	backend, err := bridge.NewLiveBackend(*sessPath, *readOnly, logger)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: load session: %v\n", err)
		return 1
	}

	srvHandler, err := bridge.NewServer(backend, bridge.ServerConfig{
		AuthToken:      token,
		ReadOnly:       *readOnly,
		EchoWait:       *echoWait,
		RequestTimeout: *reqTimeout,
		Logger:         logger,
		Idempotency:    idemStore,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: init server: %v\n", err)
		return 2
	}

	ln, err := net.Listen("tcp", validatedAddr)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: listen on %s: %v\n", validatedAddr, err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if startErr := backend.Start(ctx); startErr != nil && !errors.Is(startErr, bridge.ErrSessionRevoked) {
		_ = ln.Close()
		_, _ = fmt.Fprintf(stderr, "error: start backend: %v\n", startErr)
		return 1
	}
	defer backend.Close()

	httpSrv := &http.Server{
		Handler:           srvHandler,
		ErrorLog:          log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Listen(ln.Addr().String(), *readOnly)
		errCh <- httpSrv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		logger.Event("bridge_stopping", "")
		shutCtx, shutCancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
		return 0
	case serveErr := <-errCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Event("bridge_serve_error", "http_error")
			return 1
		}
		return 0
	}
}

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
