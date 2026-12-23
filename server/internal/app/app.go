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
	"os"
	"path/filepath"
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
	boolean("RECAPITO_SECURITY_ALERTS", &c.API.SecurityAlerts)
	if v := getenv("RECAPITO_TRUSTED_PROXIES"); v != "" {
		p, err := api.ParseTrustedProxies(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("RECAPITO_TRUSTED_PROXIES: %w", err))
		}
		c.API.TrustedProxies = p
	}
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

// Run executes a command: "serve" (default), "backup FILE", "restore FILE", "healthcheck", "version" or "set-admin-password USERNAME",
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
	case "backup":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: recapito backup FILE  (consistent copy; safe while the server runs)")
			return 2
		}
		if args[1] == "-" {
			if err := backupToWriter(ctx, cfg.DBPath, stdout); err != nil {
				fmt.Fprintln(stderr, "error:", err)
				return 1
			}
			fmt.Fprintln(stderr, "backup written to standard output")
			return 0
		}
		if err := store.Backup(ctx, cfg.DBPath, args[1]); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		fmt.Fprintln(stdout, "backup written to", args[1])
		return 0
	case "restore":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: recapito restore FILE  (stop the server first)")
			return 2
		}
		backupPath := args[1]
		if backupPath == "-" {
			p, cleanup, err := stdinToTemp(cfg.DBPath, stdin)
			if err != nil {
				fmt.Fprintln(stderr, "error:", err)
				return 1
			}
			defer cleanup()
			backupPath = p
		}
		aside, err := store.Restore(ctx, backupPath, cfg.DBPath, time.Now())
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		if aside != "" {
			fmt.Fprintln(stdout, "previous database kept as", aside)
		}
		fmt.Fprintln(stdout, "restored; start the server")
		return 0
	case "healthcheck":
		if err := healthcheck(ctx, cfg.Addr); err != nil {
			fmt.Fprintln(stderr, "unhealthy:", err)
			return 1
		}
		return 0
	case "version":
		fmt.Fprintln(stdout, Version)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", cmd)
		return 2
	}
}

// Version is set at build time with -ldflags "-X recapito/server/internal/app.Version=...".
var Version = "dev"

// healthcheck asks the local server's /healthz, for the container's HEALTHCHECK
// where the image has no curl.
func healthcheck(ctx context.Context, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// backupToWriter backs up through a temporary file next to the database (the
// only place a container's read-only root leaves writable) and streams it, so
// `docker compose exec -T ... backup - > file` needs no host path mapping.
func backupToWriter(ctx context.Context, dbPath string, w io.Writer) error {
	dir, err := os.MkdirTemp(filepath.Dir(dbPath), ".backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "backup.db")
	if err := store.Backup(ctx, dbPath, file); err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

// stdinToTemp saves standard input next to the database so Restore can verify
// it and rename into place on the same filesystem.
func stdinToTemp(dbPath string, r io.Reader) (string, func(), error) {
	dir, err := os.MkdirTemp(filepath.Dir(dbPath), ".restore-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	file := filepath.Join(dir, "backup.db")
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		cleanup()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return file, cleanup, nil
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
	cfg.API.Version = Version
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
