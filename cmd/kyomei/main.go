// Command kyomei is the main CLI. It is the reference surface: every other
// surface (TUI, web, MCP, GUI) consumes the same contract this one exposes, so
// anything that exists only elsewhere is in the wrong place.
//
// Run with no arguments it prints the version it was built with. The commands
// are the local keyring: accounts in an encrypted vault, and badges -- access
// tokens without their refresh token -- delivered into Claude Code
// configuration directories (docs/overview/06-interfaces.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// version is injected at build time with -ldflags "-X main.version=...".
// The "dev" default marks a binary built without that injection.
var version = "dev"

// Exit codes, 06-interfaces.md §1.1. 3 is never folded into 2: "blocked"
// must stay red under systemd, "nothing to do" must not.
const (
	exitActed   = 0
	exitError   = 1
	exitNothing = 2
	exitBlocked = 3
)

// errNothingToDo is a command's way of answering exit 2.
var errNothingToDo = errors.New("nothing to do")

// usageError is a malformed command line: exit 1 with the usage text.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

const usage = `usage: kyomei <command> [flags]

  list [--json]                              accounts in the vault
  add [--alias NAME] [--email ADDR]          log in to an account (browser), store it
  import --config-dir DIR [--alias NAME]     move DIR's login into the vault, leave a badge
  deliver REF --config-dir DIR [--json]      write REF's badge into DIR (renewing if needed)
  redeliver                                  rewrite every badge with under an hour left
  forget --config-dir DIR                    drop DIR from the redelivery list (no renewal; exit 2: not listed)
  renew REF                                  renew REF's access token now
  remove REF                                 drop REF from the vault (no logout)
  alias REF NAME                             name REF (an empty NAME clears it)
  switch REF [--json]                        log the host's Claude Code in as REF (a badge; exit 2: already)
  version

REF is a slot number, an alias or an e-mail.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Println(version)

		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	app, err := newApp(stdout, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kyomei:", err)

		return exitError
	}

	err = app.dispatch(ctx, args)
	var usageErr usageError
	switch {
	case err == nil:
		return exitActed
	case errors.Is(err, errNothingToDo):
		return exitNothing
	case errors.As(err, &usageErr):
		fmt.Fprintf(stderr, "kyomei: %s\n\n%s", usageErr.msg, usage)

		return exitError
	case errors.Is(err, coordinator.ErrDeliveryNotRecorded):
		// Checked before the lock timeout: the switch landed, and the vault
		// error it wraps may itself be a lock timeout -- exit 3 would say
		// nothing happened.
		fmt.Fprintln(stderr, "kyomei:", err)

		return exitError
	case errors.Is(err, platform.ErrLockTimeout), errors.Is(err, refresh.ErrQuarantined):
		fmt.Fprintln(stderr, "kyomei:", err)

		return exitBlocked
	default:
		fmt.Fprintln(stderr, "kyomei:", err)

		return exitError
	}
}

// app carries every dependency a command needs, built once from the
// environment so the commands themselves read no globals.
type app struct {
	stdout  io.Writer
	stderr  io.Writer
	home    string
	getenv  func(string) string
	store   *vault.Store
	keyring *coordinator.Keyring
}

func newApp(stdout, stderr io.Writer) (*app, error) {
	home, _ := os.UserHomeDir()
	paths, err := platform.DefaultPaths(os.Getenv, home)
	if err != nil {
		return nil, err
	}

	level := slog.LevelInfo
	if os.Getenv("KYOMEI_LOG") == "debug" {
		level = slog.LevelDebug
	}
	events := observability.NewEmitter(stderr, level)
	store := vault.New(paths)
	renewer := refresh.NewHTTPRenewer()
	renewal := &refresh.Renewal{Store: store, Renewer: renewer, Events: events, Now: renewer.Now}

	return &app{
		stdout:  stdout,
		stderr:  stderr,
		home:    home,
		getenv:  os.Getenv,
		store:   store,
		keyring: &coordinator.Keyring{Store: store, Renewal: renewal, Events: events, Getenv: os.Getenv, Home: home},
	}, nil
}

func (a *app) dispatch(ctx context.Context, args []string) error {
	name, rest := args[0], args[1:]
	switch name {
	case "version", "--version":
		fmt.Fprintln(a.stdout, version)

		return nil
	case "list":
		return a.list(rest)
	case "add":
		return a.add(ctx, rest)
	case "import":
		return a.importDir(ctx, rest)
	case "deliver":
		return a.deliver(ctx, rest)
	case "redeliver":
		return a.redeliver(ctx, rest)
	case "forget":
		return a.forget(ctx, rest)
	case "renew":
		return a.renew(ctx, rest)
	case "remove":
		return a.remove(ctx, rest)
	case "alias":
		return a.alias(ctx, rest)
	case "switch":
		return a.switchHost(ctx, rest)
	case "help", "-h", "--help":
		fmt.Fprint(a.stdout, usage)

		return nil
	default:
		return usageError{fmt.Sprintf("unknown command %q", name)}
	}
}
