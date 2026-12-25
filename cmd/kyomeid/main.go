// Command kyomeid is the daemon: the team coordinator. It is a separate binary
// because its lifetime differs from the CLI's: it outlives every individual
// command.
//
// It holds the vault, renews the accounts its members receive, and serves
// their badges -- sealed to each member's key -- on a loopback address that a
// tunnel, a tailnet or a LAN publishes (docs/TEAM-COORDINATOR-PROPOSAL.md).
//
//	kyomeid serve [--listen 127.0.0.1:7650] [--public-url URL] [--arbiter URL [--tunnel-url URL]]
//	              [--access-id ID --access-secret-file F] [--check-every 1m] [--inhibit-sleep=false]
//	kyomeid arbiter-key     prints the public key to list in the arbiter's HOLDER_KEYS
//	kyomeid roster --arbiter URL   prints who the arbiter has seen: the baton's holder, coordinators, members
//	kyomeid                 prints the version, like every kyomei binary
//
// With --arbiter the renewal baton lives in the arbiter Worker (arbiter/)
// instead of this machine's vault, so several coordinators can race for it;
// with --tunnel-url too, the arbiter forwards members to this machine's own
// tunnel while it holds the baton, so members use the arbiter's URL. A member
// made a successor (kyomei team successor) then stands in while this machine
// is away (kyomei standby); on its return this one fetches the logins renewed
// meanwhile and takes the baton back.
//
// Exit codes follow the CLI's: 0 on a clean stop, 1 on an error, 3 when the
// startup guard finds another coordinator already answering at --public-url,
// when another machine holds the renewal baton, or when this one lost it.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"strings"
	"syscall"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// version is injected at build time with -ldflags "-X main.version=...".
// The "dev" default marks a binary built without that injection.
var version = "dev"

const (
	exitOK      = 0
	exitError   = 1
	exitBlocked = 3
)

func main() {
	if len(os.Args) < 2 || os.Args[1] == "version" || os.Args[1] == "--version" {
		fmt.Println(version)

		return
	}
	if os.Args[1] == "arbiter-key" {
		os.Exit(printArbiterKey(os.Stdout, os.Stderr))
	}
	if os.Args[1] == "roster" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		code := roster(ctx, os.Args[2:], os.Stdout, os.Stderr)
		cancel()
		os.Exit(code)
	}
	if os.Args[1] != "serve" {
		fmt.Fprintf(os.Stderr, "kyomeid: unknown command %q\nusage: kyomeid serve [--listen ADDR] [--public-url URL] [--arbiter URL [--tunnel-url URL]] [--access-id ID --access-secret-file F] [--check-every DUR] [--inhibit-sleep=false]\n       kyomeid arbiter-key\n       kyomeid roster --arbiter URL\n", os.Args[1])
		os.Exit(exitError)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[2:], os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("kyomeid", flag.ContinueOnError)
	flags.SetOutput(stderr)
	listen := flags.String("listen", "127.0.0.1:7650", "address to serve on; keep it loopback and publish it with a tunnel")
	publicURL := flags.String("public-url", "", "the address members use; checked at start so a second coordinator refuses to run")
	checkEvery := flags.Duration("check-every", time.Minute, "how often to renew the members' accounts and the local deliveries")
	arbiter := flags.String("arbiter", "", "the arbiter Worker's URL: keep the renewal baton there instead of in this vault (list `kyomeid arbiter-key` in its HOLDER_KEYS)")
	tunnelURL := flags.String("tunnel-url", "", "this machine's own tunnel (https, host and port): while it holds the baton the arbiter forwards members there; needs --arbiter")
	accessID := flags.String("access-id", "", "Cloudflare Access service token id to reach a successor's tunnel with, when it is behind Access")
	accessSecretFile := flags.String("access-secret-file", "", "file holding that service token's secret")
	inhibitSleep := flags.Bool("inhibit-sleep", true, "keep this machine from suspending while members hold badges (a systemd-logind lock)")
	if err := flags.Parse(args); err != nil {
		return exitError
	}

	level := slog.LevelInfo
	if os.Getenv("KYOMEI_LOG") == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(observability.NewRedactHandler(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level})))
	if *tunnelURL != "" {
		err := coordinator.CheckTunnelURL(*tunnelURL, *arbiter)
		if err == nil && *arbiter == "" {
			err = errors.New("--tunnel-url needs --arbiter: only the arbiter forwards to it")
		}
		if err != nil {
			log.Error("starting", slog.String("error", err.Error()))

			return exitError
		}
	}
	back, err := successorClient(*arbiter, *accessID, *accessSecretFile)
	if err != nil {
		log.Error("starting", slog.String("error", err.Error()))

		return exitError
	}
	cfg := serveConfig{
		listen: *listen, publicURL: *publicURL, arbiter: *arbiter, tunnelURL: *tunnelURL,
		checkEvery: *checkEvery, inhibitSleep: *inhibitSleep, successor: back,
	}
	for {
		code, again := serve(ctx, cfg, stderr, level, log)
		if !again {
			return code
		}
		log.Warn("a successor took the renewal baton; taking it back")
	}
}

// serveConfig is the command line, checked.
type serveConfig struct {
	listen, publicURL, arbiter, tunnelURL string
	checkEvery                            time.Duration
	inhibitSleep                          bool
	// successor asks whichever successor holds the baton; nil without an
	// arbiter.
	successor *mesh.Client
}

// successorClient reaches a successor the way members do: through the arbiter.
func successorClient(arbiter, accessID, accessSecretFile string) (*mesh.Client, error) {
	if (accessID == "") != (accessSecretFile == "") {
		return nil, errors.New("--access-id and --access-secret-file go together")
	}
	if arbiter == "" {
		if accessID != "" {
			return nil, errors.New("--access-id needs --arbiter: it is for asking a successor through it")
		}

		return nil, nil
	}
	client, err := mesh.NewClient(arbiter)
	if err != nil {
		return nil, fmt.Errorf("--arbiter %s: %w", arbiter, err)
	}
	if accessID != "" {
		raw, err := platform.ReadFileIfRegular(accessSecretFile)
		if err != nil {
			return nil, fmt.Errorf("--access-secret-file: %w", err)
		}
		client.AccessID, client.AccessSecret = accessID, strings.TrimSpace(string(raw))
		if client.AccessSecret == "" {
			return nil, fmt.Errorf("--access-secret-file %s holds no secret", accessSecretFile)
		}
	}

	return client, nil
}

// settleFor is how long a stop waits for a renewal under way. systemd waits 90
// seconds before it kills.
const settleFor = 70 * time.Second

// serve is one turn as the coordinator. It answers the exit code, and true
// when a successor took the baton meanwhile -- this machine slept through its
// lease -- and the turn is to begin again by taking it back.
func serve(ctx context.Context, cfg serveConfig, stderr io.Writer, level slog.Level, log *slog.Logger) (int, bool) {
	server, err := build(stderr, level, log, cfg.arbiter, cfg.tunnelURL)
	if err != nil {
		log.Error("starting", slog.String("error", err.Error()))

		return exitError, false
	}

	// With an arbiter the baton says whether another coordinator serves, and
	// the public address may lead to a successor standing in for this one.
	if cfg.publicURL != "" && cfg.arbiter == "" {
		client, err := mesh.NewClient(cfg.publicURL)
		if err != nil {
			log.Error("--public-url", slog.String("error", err.Error()))

			return exitError, false
		}
		guardCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = server.Keyring.GuardStartup(guardCtx, client)
		cancel()
		if errors.Is(err, coordinator.ErrAnotherCoordinator) {
			log.Warn("not taking the coordinator role", slog.String("error", err.Error()))

			return exitBlocked, false
		}
	}
	if host, _, err := net.SplitHostPort(cfg.listen); err == nil {
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			log.Warn("listening beyond loopback: anything that reaches this address reaches the join endpoint", slog.String("listen", cfg.listen))
		}
	}

	// Bind before taking the role: a process that cannot serve -- the port
	// held by a coordinator already running here -- must not advance the
	// epoch. Found 2026-12-02: a second kyomeid bumped it, failed to bind, and
	// left the vault one epoch ahead of the process actually serving.
	listener, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		log.Error("listening", slog.String("listen", cfg.listen), slog.String("error", err.Error()))

		return exitError, false
	}
	defer func() { _ = listener.Close() }()

	server.PublicURL = cfg.publicURL
	// The lease outlives two renewal checks, so one missed refresh is not
	// the end of it; never shorter than the default.
	server.LeaseFor = max(coordinator.DefaultLease, 2*cfg.checkEvery)
	epoch, err := server.TakeRoleBack(ctx, cfg.successor, 15*time.Second)
	if err != nil && ctx.Err() != nil {
		return exitOK, false
	}
	if errors.Is(err, coordinator.ErrBatonHeld) || errors.Is(err, coordinator.ErrNeedsArbiter) || errors.Is(err, coordinator.ErrOtherArbiter) {
		// Another machine serves this vault's accounts and its lease has not
		// run out, or a successor may and this one was not told the arbiter, or
		// was told another.
		// Restarting changes nothing until somebody looks.
		log.Warn("not taking the coordinator role", slog.String("error", err.Error()))

		return exitBlocked, false
	}
	if err != nil {
		log.Error("taking the coordinator role", slog.String("error", err.Error()))

		return exitError, false
	}
	defer leave(server, log)

	httpServer := &http.Server{
		Addr:              cfg.listen,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// A /v1/wait is held for mesh.WaitFor; the write deadline covers it.
		WriteTimeout: mesh.WaitFor + 30*time.Second,
		IdleTimeout:  2 * time.Minute,
	}
	log.Info("serving", slog.String("listen", listener.Addr().String()), slog.Uint64("epoch", epoch), slog.String("version", version))

	if cfg.inhibitSleep {
		blocker := &platform.SleepBlocker{Command: "systemd-inhibit"}
		server.Sleep = blocker
		defer func() { _ = blocker.Release() }()
	}
	warnWithoutLinger(log)
	turn, end := context.WithCancel(ctx)
	defer end()
	go server.RenewLoop(turn, cfg.checkEvery)
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()

	lostBaton := false
	select {
	case err := <-served:
		log.Error("serving stopped", slog.String("error", err.Error()))

		return exitError, false
	case <-server.Lost():
		// Another coordinator took the baton. Serving on would hand members an
		// epoch they already refuse. One of this vault's successors gives it
		// back; for any other, 3 keeps the unit red until someone looks.
		lostBaton = true
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdown); err != nil {
		log.Warn("shutting down", slog.String("error", err.Error()))
		_ = httpServer.Close()
	}
	log.Info("stopped")
	if lostBaton {
		state, err := server.Keyring.Store.Read()

		return exitBlocked, err == nil && state.HasSuccessors()
	}

	return exitOK, false
}

// leave ends the coordinator's work here. A renewal under way comes first: its
// answer is the only login of that account. Then the baton goes back, so that
// whoever starts next need not wait for the lease.
func leave(server *coordinator.Server, log *slog.Logger) {
	if !server.Keyring.Renewal.Settle(settleFor) {
		log.Error("stopping in the middle of a renewal: its account may need a new login")
	}
	release, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.ReleaseBaton(release); err != nil {
		log.Warn("giving the baton back", slog.String("error", err.Error()))
	}
}

// warnWithoutLinger says, once at start, that this user's services end with
// their last session: a coordinator the members reach all day must outlive a
// logout.
func warnWithoutLinger(log *slog.Logger) {
	current, err := user.Current()
	if err != nil {
		return
	}
	if enabled, known := platform.LingerEnabled("/", current.Username); known && !enabled {
		log.Warn("linger is off: this coordinator stops when you log out; run `loginctl enable-linger`", slog.String("user", current.Username))
	}
}

// build wires the same vault, renewal and keyring the CLI uses.
func build(stderr io.Writer, level slog.Level, log *slog.Logger, arbiter, tunnelURL string) (*coordinator.Server, error) {
	home, _ := os.UserHomeDir()
	paths, err := platform.DefaultPaths(os.Getenv, home)
	if err != nil {
		return nil, err
	}
	events := observability.NewEmitter(stderr, level)
	store := vault.New(paths)
	renewer := refresh.NewHTTPRenewer()
	renewal := &refresh.Renewal{Store: store, Renewer: renewer, Events: events, Now: time.Now, Gate: coordinator.MachineGate(paths, time.Now).Allow}

	holder, err := platform.InstanceID(paths.InstanceFile)
	if err != nil {
		return nil, err
	}

	var baton coordinator.Baton
	if arbiter != "" {
		remote, err := coordinator.MachineArbiter(paths, arbiter)
		if err != nil {
			return nil, err
		}
		remote.Store, remote.Origin = store, strings.TrimRight(tunnelURL, "/")
		baton = remote
	}

	return &coordinator.Server{
		Holder: holder,
		Baton:  baton,
		Keyring: &coordinator.Keyring{
			Store: store, Renewal: renewal, Events: events, Getenv: os.Getenv, Home: home,
			// The members' swaps are decided on this machine's usage
			// readings (/v1/quota), so the daemon keeps them fresh itself.
			Quota: quota.NewHTTPReader(), QuotaStore: &quota.Store{Path: paths.QuotaFile},
			// An ended plan and the operator's dates go with them.
			Plans: quota.NewHTTPPlanReader(), Placement: &strategy.PlacementStore{Path: paths.PlacementFile},
			Sessions: func() []platform.ClaudeSession { return platform.RunningClaudeSessions("/proc") },
			Reports:  &coordinator.ReportStore{Path: paths.TeamReportsFile},
		},
		Now: time.Now,
		Log: log,
		// Off until `kyomei backup setup` writes paths.BackupFile.
		Backup: &coordinator.Backup{
			Store: store, File: &coordinator.BackupStore{Path: paths.BackupFile},
			Remote: &platform.Rclone{Command: platform.RcloneCommand(os.Getenv)}, Now: time.Now,
		},
	}, nil
}

// printArbiterKey prints this machine's arbiter public key, creating the key
// on first use. The operator lists it in the arbiter's HOLDER_KEYS.
func printArbiterKey(stdout, stderr io.Writer) int {
	home, _ := os.UserHomeDir()
	paths, err := platform.DefaultPaths(os.Getenv, home)
	if err == nil {
		var key ed25519.PrivateKey
		if key, err = platform.ArbiterKey(paths.ArbiterKeyFile); err == nil {
			_, _ = fmt.Fprintln(stdout, base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))

			return exitOK
		}
	}
	_, _ = fmt.Fprintf(stderr, "kyomeid arbiter-key: %v\n", err)

	return exitError
}
