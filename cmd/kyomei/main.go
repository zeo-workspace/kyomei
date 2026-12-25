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
  quota [--refresh [--all]] [--json] [--verbose]
                                             each account's usage: plan, 5 h and weekly windows, pace,
                                             login health, and the folders taking it (● running); then, for the
                                             accounts of each plan together, when none of them has room and when one
                                             has again, at the speed they are used now (7 days ahead at most)
  resets [REF] [--json]                      each account's banked limit resets: how many are left, until when, the
                                             windows they empty, and whether one can be used now (exit 2: none)
  resets use REF [GRANT] [--yes] [--json]    use ONE, after asking; it cannot be undone. GRANT may be left out when
                                             only one can be used now. A request whose answer was lost is sent
                                             again, never replaced by another (exit 1: not known whether it was
                                             used; 2: declined, or used before; 3: refused)
  policy --config-dir DIR [--five-hour N] [--weekly N] [--model NAME=N]... [--pool REF,REF|all]
         [--allow-extra-usage[=false]] [--early[=false]]
                                             swap DIR when a window reaches N %, to the account that would lose the
                                             most quota at its weekly reset; never to one with paid extra usage on,
                                             or not known to be off, unless --allow-extra-usage.
                                             --early also swaps before N %, when a watched window would
                                             be full within ten minutes at the speed it is filling
  policy --config-dir DIR --off | --list [--json]
                                             remove DIR's policy; list every policy
  claude-settings [--config-dir DIR] [--account-dialog=ask|skip] [--report-failures=on|off] [--json]
                                             two choices in DIR's Claude Code settings (default: this host's);
                                             with neither flag, show them.
                                             --account-dialog=skip stops Claude Code asking, in a conversation
                                             begun on one account, whether to continue it on another.
                                             --report-failures=on tells kyomei at once when a turn ends for
                                             its account's limit or login, so the next tick reads its usage
  tick [--json]                              the timer's run: redeliver, read the due accounts' usage, swap
  add [--alias NAME] [--email ADDR]          log in to an account (browser), store it
  add --setup-token [--token-file F] [--alias NAME]
                                             store a one-year token from claude setup-token
                                             (never renewed, usage unread; read from F, - or the terminal)
  import --config-dir DIR [--alias NAME]     move DIR's login into the vault, leave a badge
  deliver REF --config-dir DIR [--json]      write REF's badge into DIR (renewing if needed) and bind DIR
                                             to REF; tN is the team's account N on a member machine
  deliver --config-dir DIR [--json]          write what DIR is bound to; unbound, the active account,
                                             which DIR then follows (exit 2: DIR keeps its own login)
                                             under DIR's policy, an account at its limit is not written:
                                             DIR keeps its account or moves to the one with most room
  redeliver                                  rewrite every badge with under an hour left
  forget --config-dir DIR                    drop DIR from the redelivery list, and from the team's folders
                                             (no renewal; exit 2: not listed)
  renew REF                                  renew REF's access token now
  remove REF                                 drop REF from the vault (no logout) and its
                                             badge from the folders that hold it
  alias REF NAME                             name REF (an empty NAME clears it)
  bind --config-dir DIR REF|--active|--own-login [--json]
                                             which account DIR uses; a DIR holding a badge gets it now
                                             (not exit 0: the choice is recorded, the badge was not written)
  hold --config-dir DIR --for DURATION | --off; hold --list [--json]
                                             keep DIR on its account for a while (4h, 90m): no automatic swap moves
                                             it; a command naming DIR still does (--off: release it now)
  prune [--under DIR] [--apply] [--json]     drop the bindings, policies and holds of folders that no longer
                                             exist. A dry run unless --apply: a folder on a disk that is not
                                             mounted looks gone too (exit 2: none)
  disable REF | enable REF                   hold REF out of the automatic swap and picks, or put it back
                                             (it keeps its login and stays an explicit choice; exit 2: already)
  plan-ends REF DATE | REF none              when REF's plan stops working (YYYY-MM-DD: from the start of that day,
                                             or RFC 3339): the automatic swap uses up what it has before then. "none"
                                             clears it; a date that passed changes nothing (exit 3: in the past)
  plan-ends [--json]                         list the dates (exit 2: none)
  switch REF [--json]                        log the host's Claude Code in as REF, the active account (a
                                             badge; exit 2: already); folders bound to --active follow it
  export [REF...] --out FILE [--access-only] [--passphrase-file F] [--json]
                                             encrypt accounts to FILE (all when no REF); a full export
                                             moves them: they stop renewing here
  restore FILE [--passphrase-file F] [--json]
                                             merge an export into the vault (exit 2: nothing newer)
  restore --host REF [--force] [--json]      give the host's Claude Code REF's full login back, refresh
                                             token included, and stop renewing REF here (exit 2: already;
                                             refused while the host holds a login kyomei did not write, or
                                             -- without --force -- other folders take REF); what the host
                                             held is copied to $XDG_STATE_HOME/kyomei/host-backups/ first
  move-dir OLD NEW [--apply] [--json]        a folder moved: re-key kyomei's records of OLD (and of folders
                                             under it) to NEW -- deliveries, bindings, policies, team folders.
                                             A dry run unless --apply (exit 2: nothing recorded under OLD)
  reactivate REF                             let an exported account renew here again
  backup setup --to REMOTE --passphrase-file F [--keep N]
                                             copy the vault, encrypted, to an rclone remote after each renewal
                                             (kyomeid and tick run it; the restore command takes it back)
  backup [--force] | status | drill | off    take one now (exit 2: still current); what the last runs did;
                                             prove the newest restores; stop

team -- on the coordinator (kyomeid serves the members; docs/TEAM-COORDINATOR-PROPOSAL.md):
  team list [--json]                         members and join requests waiting
                                             (several machines of one person stand under their name)
  team invite NAME --accounts REF[,REF] [--person P] [--valid 24h] [--confirm] [--url URL]
              [--access-id ID --access-secret-file F] [--json]
                                             approve a join in advance: prints one encrypted line to send
                                             and a code to SAY; the line works once (--confirm: still approve)
  team access --account-id ID --app-id ID    let 'team invite' make each member's Cloudflare Access service
                                             token and policy itself (API token in the keyring:
                                             service=cloudflare account=kyomei-access); --off; --sweep [--apply]
                                             lists [removes] what it made that nobody uses any more
  team approve CODE [--accounts REF[,REF]] [--person P]
                                             let in the request with CODE (compare it with the member first)
  team assign NAME --accounts REF[,REF]      change what a member receives
  team successor NAME --accounts REF[,REF] [--yes]
                                             give NAME a copy of these accounts' logins, to renew them and serve the
                                             team while this machine is away (it runs 'kyomei standby'; needs
                                             kyomeid --arbiter). Only for a machine you trust as this one
  team successor NAME --remove [--force]     take the copies back: NAME may not stand in any more, and renewing the
                                             accounts ends what it held. --force: with the arbiter gone for good (no
                                             NAME: every successor), or to give up a login only NAME has
  team revoke NAME [--keep-badges]           remove a member (or cancel its invite) and renew its accounts,
                                             which kills the badges it holds; --keep-badges leaves them to expire
  team revoke --person P [--keep-badges]     the same for all of a person's machines and invites
  team person NAME P                         say whose machine NAME is ("me": yours; "": its own person)
  team usage [--days N] [--json]             tokens per person, account and model, of the last 7 days: what the
                                             machines that turned report-usage on said (exit 2: nobody to show)

team -- on a member machine:
  join --invite LINE [--code-file F] [--force] [--store-file]
                                             join with the operator's invite; asks the code they said to you
  join URL --name NAME [--access-id ID --access-secret-file F] [--force] [--store-file]
                                             ask to join; prints the code to read to the operator. This
                                             machine's keys go to the desktop keyring; --store-file keeps
                                             them in member.json (0600) on a machine without one
  pull [--account REF] [--config-dir DIR] [--watch] [--import-own] [--json]
                                             fetch this member's badge and write it (exit 3: pending, revoked,
                                             a locked keyring, or one side needs a newer kyomei)
                                             each folder pulled into is kept current by one 'pull --watch'
                                             with no --config-dir; a deliver or a pull typed by hand moves a
                                             folder between your own accounts and the team's
                                             --import-own: a folder with a login of its own has it kept in
                                             this machine's own keyring first (close Claude Code on it)
  status [--json]                            this member: is the coordinator reachable, how long each
                                             team folder's badge has left, is a watch running (exit 1: a
                                             badge expired or no watch; exit 2: this machine joined none)
  standby --tunnel-url URL [--listen ADDR] [--after 10m] [--check-every 1m] [--inhibit-sleep=false]
                                             on a member the operator made a successor: keep the copies current, and
                                             stand in for the coordinator when it was silent for --after and nobody
                                             else did; it takes the role back when it returns (exit 3: not a
                                             successor, and any copy kept here is deleted)
  report-usage [on|off] [--json]             count the tokens Claude Code uses in kyomei's folders, from now on
                                             (off by default): a member's watch tells the coordinator daily totals
                                             per account and model; on the coordinator they are "me" in team usage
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

// deps are what a test replaces: the token endpoint, the desktop and the
// clock. A zero field means the production one.
type deps struct {
	renewer  refresh.Renewer
	quota    quota.Reader
	plans    quota.PlanReader
	resets   quota.ResetClient
	notifier platform.Notifier
	now      func() time.Time
	// terminal opens the terminal a question is asked on.
	terminal func() (io.ReadWriteCloser, error)
	// sessions lists the running Claude Code processes; tests pass a fake
	// list so nothing reads the operator's /proc.
	sessions func() []platform.ClaudeSession
	// backupRemote is where `kyomei backup` stores; rclone outside tests.
	backupRemote coordinator.BackupRemote
	// secrets is the desktop keyring; keyringRetry how long a watch first
	// waits for a locked one (5 s outside tests).
	secrets      platform.SecretStore
	keyringRetry time.Duration
	// cloudflareAPI is the Cloudflare API's base address; a fake in tests.
	cloudflareAPI string
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runWith(ctx, args, stdout, stderr, deps{})
}

func runWith(ctx context.Context, args []string, stdout, stderr io.Writer, d deps) int {
	app, err := newApp(stdout, stderr, d)
	if err != nil {
		fmt.Fprintln(stderr, "kyomei:", err)

		return exitError
	}

	err = app.dispatch(ctx, args)
	// Whatever the command, a renewal that failed may need the operator.
	app.noticeFailures(ctx, err)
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
	case errors.Is(err, platform.ErrLockTimeout), errors.Is(err, refresh.ErrQuarantined), errors.Is(err, vault.ErrExported),
		errors.Is(err, mesh.ErrPending), errors.Is(err, mesh.ErrRefused), errors.Is(err, errStaleEpoch),
		errors.Is(err, mesh.ErrInviteRefused), errors.Is(err, mesh.ErrNotTheCoordinator),
		errors.Is(err, mesh.ErrUpgradeRequired), errors.Is(err, mesh.ErrCoordinatorTooOld),
		errors.Is(err, platform.ErrKeyringLocked),
		errors.Is(err, coordinator.ErrHostLoginInUse), errors.Is(err, coordinator.ErrResetRefused),
		errors.Is(err, refresh.ErrNotRenewable), errors.Is(err, refresh.ErrCopyBehind),
		errors.Is(err, vault.ErrHoldsCopy), errors.Is(err, coordinator.ErrNotSuccessor),
		errors.Is(err, errPlanEndPast):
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
	stdout   io.Writer
	stderr   io.Writer
	home     string
	getenv   func(string) string
	paths    platform.Paths
	store    *vault.Store
	keyring  *coordinator.Keyring
	notifier platform.Notifier
	now      func() time.Time
	sessions func() []platform.ClaudeSession
	backup   *coordinator.Backup
	secrets  platform.SecretStore
	terminal func() (io.ReadWriteCloser, error)
	// keyringRetry is the first wait of a `pull --watch` on a locked keyring.
	keyringRetry  time.Duration
	cloudflareAPI string
	// log is for the CLI's own diagnostics (a notice sent or not): JSON on
	// stderr through the same redacting handler as the catalog events.
	log *slog.Logger
}

func newApp(stdout, stderr io.Writer, d deps) (*app, error) {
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
	if d.now == nil {
		d.now = time.Now
	}
	if d.renewer == nil {
		renewer := refresh.NewHTTPRenewer()
		renewer.Now = d.now
		d.renewer = renewer
	}
	if d.notifier == nil {
		d.notifier = notifierFromEnv(os.Getenv)
	}
	if d.sessions == nil {
		d.sessions = func() []platform.ClaudeSession { return platform.RunningClaudeSessions("/proc") }
	}
	if d.quota == nil {
		reader := quota.NewHTTPReader()
		reader.Now = d.now
		d.quota = reader
	}
	if d.plans == nil {
		d.plans = quota.NewHTTPPlanReader()
	}
	if d.resets == nil {
		d.resets = quota.NewHTTPResetClient()
	}
	if d.terminal == nil {
		d.terminal = openTerminal
	}
	if d.secrets == nil {
		d.secrets = &platform.SecretService{Getenv: os.Getenv}
	}
	if d.keyringRetry == 0 {
		d.keyringRetry = 5 * time.Second
	}
	if d.cloudflareAPI == "" {
		d.cloudflareAPI = cloudflareAPIBase
	}
	if d.backupRemote == nil {
		d.backupRemote = &platform.Rclone{Command: platform.RcloneCommand(os.Getenv)}
	}
	renewal := &refresh.Renewal{Store: store, Renewer: d.renewer, Events: events, Now: d.now, Gate: coordinator.MachineGate(paths, d.now).Allow}

	return &app{
		stdout: stdout,
		stderr: stderr,
		home:   home,
		paths:  paths,
		getenv: os.Getenv,
		store:  store,
		keyring: &coordinator.Keyring{
			Store: store, Renewal: renewal, Events: events, Getenv: os.Getenv, Home: home,
			Quota: d.quota, QuotaStore: &quota.Store{Path: paths.QuotaFile}, Sessions: d.sessions,
			Plans: d.plans, Resets: d.resets, ResetStore: &quota.ResetStore{Path: paths.ResetsFile},
			Policies:  &strategy.PolicyStore{Path: paths.PolicyFile},
			Placement: &strategy.PlacementStore{Path: paths.PlacementFile},
			Reports:   &coordinator.ReportStore{Path: paths.TeamReportsFile},
		},
		notifier: d.notifier,
		now:      d.now,
		sessions: d.sessions,
		terminal: d.terminal,
		secrets:  d.secrets, keyringRetry: d.keyringRetry,
		cloudflareAPI: d.cloudflareAPI,
		backup:        &coordinator.Backup{Store: store, File: &coordinator.BackupStore{Path: paths.BackupFile}, Remote: d.backupRemote, Now: d.now},
		log:           slog.New(observability.NewRedactHandler(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level}))),
	}, nil
}

func (a *app) dispatch(ctx context.Context, args []string) error {
	name, rest := args[0], args[1:]
	a.noteHoldings(ctx)
	defer a.noteHoldings(ctx)
	switch name {
	case "version", "--version":
		fmt.Fprintln(a.stdout, version)

		return nil
	case "list":
		return a.list(rest)
	case "quota":
		return a.quota(ctx, rest)
	case "resets":
		return a.resets(ctx, rest)
	case "policy":
		return a.policy(ctx, rest)
	case "claude-settings":
		return a.claudeSettings(rest)
	case "tick":
		return a.tick(ctx, rest)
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
	case "bind":
		return a.bind(ctx, rest)
	case "hold":
		return a.hold(ctx, rest)
	case "prune":
		return a.prune(ctx, rest)
	case "disable":
		return a.setDisabled(ctx, rest, true)
	case "enable":
		return a.setDisabled(ctx, rest, false)
	case "plan-ends":
		return a.planEnds(ctx, rest)
	case "switch":
		return a.switchHost(ctx, rest)
	case "export":
		return a.export(ctx, rest)
	case "restore":
		return a.restore(ctx, rest)
	case "move-dir":
		return a.moveDir(ctx, rest)
	case "reactivate":
		return a.reactivate(ctx, rest)
	case "backup":
		return a.backupCmd(ctx, rest)
	case "join":
		return a.join(ctx, rest)
	case "pull":
		return a.pull(ctx, rest)
	case "team":
		return a.team(ctx, rest)
	case "status":
		return a.status(ctx, rest)
	case "standby":
		return a.standby(ctx, rest)
	case "report-usage":
		return a.reportUsage(ctx, rest)
	case "help", "-h", "--help":
		fmt.Fprint(a.stdout, usage)

		return nil
	default:
		return usageError{fmt.Sprintf("unknown command %q", name)}
	}
}
