// Package app wires the server: configuration, storage, API, limits and shutdown.
package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"recapito/server/internal/api"
	"recapito/server/internal/hub"
	"recapito/server/internal/limit"
	"recapito/server/internal/secret"
	"recapito/server/internal/store"
	"recapito/server/internal/webui"
)

// Config is the server's process configuration, read from RECAPITO_* variables.
type Config struct {
	Addr     string
	DBPath   string
	MaxConns int
	API      api.Config
}

// LoadConfig reads configuration from getenv. Unset values keep their defaults.
func LoadConfig(getenv func(string) string) (Config, error) {
	c := Config{Addr: ":8080", DBPath: "recapito.db", MaxConns: 1000, API: api.DefaultConfig()}
	var errs []error
	str := func(key string, dst *string) {
		if v := getenv(key); v != "" {
			*dst = v
		}
	}
	num := func(key string, dst *int) {
		if v := getenv(key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				errs = append(errs, fmt.Errorf("%s must be a positive integer", key))
				return
			}
			*dst = n
		}
	}
	boolean := func(key string, dst *bool) {
		if v := getenv(key); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s must be true or false", key))
				return
			}
			*dst = b
		}
	}
	str("RECAPITO_ADDR", &c.Addr)
	str("RECAPITO_DB", &c.DBPath)
	str("RECAPITO_PUBLIC_URL", &c.API.PublicURL)
	boolean("RECAPITO_SECURE_COOKIES", &c.API.SecureCookies)
	boolean("RECAPITO_TRUST_FORWARDED_FOR", &c.API.TrustForwardedFor)
	num("RECAPITO_MAX_CONNECTIONS", &c.MaxConns)
	num("RECAPITO_SOURCE_RATE_PER_MIN", &c.API.SourceRatePerMin)
	num("RECAPITO_SOURCE_BURST", &c.API.SourceBurst)
	num("RECAPITO_READER_RATE_PER_MIN", &c.API.ReaderRatePerMin)
	num("RECAPITO_READER_BURST", &c.API.ReaderBurst)
	num("RECAPITO_LOGIN_RATE_PER_MIN", &c.API.LoginPerMin)
	num("RECAPITO_LOGIN_BURST", &c.API.LoginBurst)
	num("RECAPITO_MAX_VERIFICATIONS", &c.API.MaxVerifications)
	num("RECAPITO_IP_RATE_PER_MIN", &c.API.IPRatePerMin)
	num("RECAPITO_IP_BURST", &c.API.IPBurst)
	num("RECAPITO_MAX_STREAMS", &c.API.MaxStreams)
	num("RECAPITO_MAX_STREAMS_PER_CLIENT", &c.API.MaxStreamsPerClient)
	maxBody := int(c.API.MaxBodyBytes)
	num("RECAPITO_MAX_BODY_BYTES", &maxBody)
	c.API.MaxBodyBytes = int64(maxBody)
	hb := int(c.API.HeartbeatInterval / time.Second)
	num("RECAPITO_HEARTBEAT_SECONDS", &hb)
	c.API.HeartbeatInterval = time.Duration(hb) * time.Second
	return c, errors.Join(errs...)
}

// Run executes a command: "serve" (default) or "set-admin-password USERNAME",
// which reads the new password from stdin so it never appears in a process list or shell history.
func Run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := LoadConfig(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "configuration error:", err)
		return 2
	}
	switch cmd {
	case "serve":
		if err := serve(ctx, cfg, logger, stdout); err != nil {
			logger.Error("server stopped", "err", err.Error())
			return 1
		}
		return 0
	case "set-admin-password":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: recapito set-admin-password USERNAME  (password on stdin)")
			return 2
		}
		if err := setAdminPassword(ctx, cfg, args[1], stdin); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		fmt.Fprintln(stdout, "admin account saved; existing sessions ended")
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", cmd)
		return 2
	}
}

func setAdminPassword(ctx context.Context, cfg Config, username string, stdin io.Reader) error {
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("read the password from stdin")
	}
	hash, err := secret.HashPassword(strings.TrimRight(line, "\r\n"))
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	return st.SetAdmin(ctx, username, hash)
}

func serve(ctx context.Context, cfg Config, logger *slog.Logger, stdout io.Writer) error {
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	cfg.API.Logger = logger
	cfg.API.Web = webui.Handler(webui.Built())
	h := hub.New()
	srv, err := api.New(st, h, cfg.API)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go retentionLoop(ctx, st, logger)
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(limit.NewListener(ln, cfg.MaxConns)) }()
	logger.Info("listening", "addr", ln.Addr().String())
	fmt.Fprintf(stdout, "listening %s\n", ln.Addr().String())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		httpSrv.Close()
	}
	return nil
}

// retentionLoop enforces the retention window and storage limit at startup and every minute.
func retentionLoop(ctx context.Context, st *store.Store, logger *slog.Logger) {
	run := func() {
		if n, err := st.Prune(ctx); err != nil {
			logger.Error("retention prune failed", "err", err.Error())
		} else if n > 0 {
			logger.Info("retention pruned messages", "count", n)
		}
		if err := st.PruneExpiredAuth(ctx); err != nil {
			logger.Error("auth prune failed", "err", err.Error())
		}
	}
	run()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
