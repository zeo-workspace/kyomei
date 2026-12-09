package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
)

// errStaleEpoch reports a coordinator answering with an epoch lower than one
// this member has already seen: a superseded coordinator (I-10 fencing).
var errStaleEpoch = errors.New("the coordinator answered with an older epoch than one already seen; it may be a superseded coordinator")

func (a *app) join(ctx context.Context, args []string) error {
	url, rest := splitRef(args)
	flags := newFlags("join")
	name := flags.String("name", "", "how the operator will see this machine")
	accessID := flags.String("access-id", "", "Cloudflare Access service token id, if the coordinator is behind Access")
	accessSecretFile := flags.String("access-secret-file", "", "file holding the Access service token secret (- for stdin)")
	force := flags.Bool("force", false, "replace this machine's existing membership")
	invite := flags.String("invite", "", "join with an invite line from the operator (- reads it from stdin); the code is asked for")
	codeFile := flags.String("code-file", "", "with --invite: read the spoken code from FILE instead of asking for it")
	storeInFile := flags.Bool("store-file", false, "keep this member's keys in member.json (0600) instead of the keyring; for a machine without one")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if *invite != "" {
		if url != "" || *name != "" || *accessID != "" {
			return usageError{"join --invite takes the address, the name and the Access pair from the invite"}
		}

		return a.joinByInvite(ctx, *invite, *codeFile, *force, *storeInFile)
	}
	if url == "" || *name == "" {
		return usageError{"join needs URL and --name, or --invite"}
	}
	if (*accessID == "") != (*accessSecretFile == "") {
		return usageError{"join: --access-id and --access-secret-file go together"}
	}
	if _, err := os.Lstat(a.paths.MemberFile); err == nil && !*force {
		return fmt.Errorf("this machine already joined a coordinator (%s); --force replaces it", a.paths.MemberFile)
	}

	if !*storeInFile {
		// Asked before the coordinator hears of this machine: a join it
		// could not keep would leave a request waiting there for nothing.
		if _, err := a.secrets.Get(ctx, memberSecretAttrs("availability-probe")); errors.Is(err, platform.ErrNoSecretService) {
			return fmt.Errorf("%w; pass --store-file to keep this member's keys in %s (0600) instead", err, a.paths.MemberFile)
		}
	}
	previous := a.previousMemberID()

	client, err := mesh.NewClient(url)
	if err != nil {
		return err
	}
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		return err
	}
	state := memberState{URL: client.BaseURL, Name: *name, AccessID: *accessID}
	if *accessSecretFile != "" {
		secret, err := readSecretFile(*accessSecretFile)
		if err != nil {
			return fmt.Errorf("reading the Access secret: %w", err)
		}
		state.AccessSecret = secret
	}
	state.SignSeed, state.EncKey = keys.MarshalSeeds()
	client.Keys, client.AccessID, client.AccessSecret = keys, state.AccessID, state.AccessSecret

	joined, err := client.Join(ctx, *name)
	if err != nil {
		return err
	}
	if joined.Code != mesh.Fingerprint(keys.SignPublic(), keys.EncPublic()) {
		// The coordinator computes the code from the keys it received. A
		// different one means the keys were swapped on the way.
		return errors.New("the coordinator's code does not match this machine's keys; something between them altered the request")
	}
	return a.finishJoin(ctx, state, joined, *storeInFile, previous)
}

type pullView struct {
	SchemaVersion int       `json:"schemaVersion"`
	Account       int       `json:"account"`
	Email         string    `json:"email,omitempty"`
	ConfigDir     string    `json:"configDir"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Epoch         uint64    `json:"epoch"`
}

func (a *app) pull(ctx context.Context, args []string) error {
	flags := newFlags("pull")
	accountRef := flags.String("account", "", "which of this member's accounts to write (number or e-mail)")
	dir := flags.String("config-dir", "", "write into this Claude Code configuration directory instead of the host's")
	importOwn := flags.Bool("import-own", false, "when the folder holds a login of its own, first keep it in this machine's own keyring")
	watch := flags.Bool("watch", false, "keep running: rewrite the badge whenever the coordinator renews it")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	state, err := a.loadMember(ctx)
	// A service starts before its user has unlocked anything: a watch waits
	// for the keyring instead of ending red on a state that passes by itself.
	for wait := a.keyringRetry; *watch && errors.Is(err, platform.ErrKeyringLocked); wait = min(2*wait, time.Minute) {
		a.log.WarnContext(ctx, "the keyring is locked; waiting for it", slog.Duration("in", wait))
		if !sleepCtx(ctx, wait) {
			return nil
		}
		state, err = a.loadMember(ctx)
	}
	if err != nil {
		return err
	}
	target, err := a.pullTarget(*dir)
	if err != nil {
		return err
	}
	client, err := memberClient(state)
	if err != nil {
		return err
	}

	if !*watch {
		_, view, err := a.pullOnce(ctx, client, &state, *accountRef, target, *importOwn)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(a.stdout, view)
		}
		fmt.Fprintf(a.stdout, "%d\t%s\t%s\n", view.Account, view.ConfigDir, view.ExpiresAt.UTC().Format(time.RFC3339))

		return nil
	}

	return a.pullWatch(ctx, client, &state, *accountRef, target, *importOwn)
}

// pullOnce fetches, fences, opens, picks and writes one badge, and answers
// the version the coordinator reported.
func (a *app) pullOnce(ctx context.Context, client *mesh.Client, state *memberState, ref string, target platform.ClaudeTarget, importOwn bool) (string, pullView, error) {
	resp, err := client.Badges(ctx)
	if err != nil {
		return "", pullView{}, err
	}
	if resp.Epoch < state.HighestEpoch {
		a.keyring.Events.Emit(ctx, observability.EventStaleEpochRejected,
			slog.Uint64("epoch", resp.Epoch), slog.Uint64("highestSeen", state.HighestEpoch))

		return "", pullView{}, fmt.Errorf("%w (got %d, seen %d)", errStaleEpoch, resp.Epoch, state.HighestEpoch)
	}

	var opened []mesh.BadgePayload
	for _, sealed := range resp.Badges {
		payload, err := mesh.OpenBadge(client.Keys.Enc, mesh.BadgeInfo(resp.Protocol, resp.Epoch, state.MemberID), sealed.Sealed)
		if err != nil {
			return "", pullView{}, err
		}
		if payload.Epoch != resp.Epoch || payload.Account != sealed.Account {
			return "", pullView{}, errors.New("a badge's sealed epoch or account differs from its envelope; refusing it")
		}
		opened = append(opened, payload)
	}
	chosen, err := pickBadge(opened, resp.Unavailable, ref, state.Account)
	if err != nil {
		return resp.Version, pullView{}, err
	}
	if err := a.writeBadge(ctx, target, chosen, importOwn); err != nil {
		return resp.Version, pullView{}, err
	}

	changed := resp.Epoch > state.HighestEpoch || state.Account != chosen.Account
	state.HighestEpoch = max(state.HighestEpoch, resp.Epoch)
	state.Account = chosen.Account
	if changed {
		if err := a.saveMember(*state); err != nil {
			return resp.Version, pullView{}, err
		}
	}

	return resp.Version, pullView{
		SchemaVersion: schemaVersion, Account: chosen.Account, Email: chosen.Email,
		ConfigDir: target.ConfigDir, ExpiresAt: chosen.ExpiresAt, Epoch: resp.Epoch,
	}, nil
}

// writeBadge writes the chosen badge into target. A folder holding a login
// of its own is refused with the flag that keeps it, or -- under that flag --
// has the login stored in this machine's own vault first.
func (a *app) writeBadge(ctx context.Context, target platform.ClaudeTarget, chosen mesh.BadgePayload, importOwn bool) error {
	if !importOwn {
		err := a.keyring.WriteMemberBadge(ctx, target, chosen.OAuth, chosen.Identity)
		if errors.Is(err, coordinator.ErrNotDelivered) {
			// The first real member (2026-12-09) was told to "log it out",
			// the one step that loses the login.
			again := "kyomei pull --import-own"
			if host, hostErr := platform.ResolveTarget("", a.getenv, a.home); hostErr != nil || host.ConfigDir != target.ConfigDir {
				again += " --config-dir " + target.ConfigDir
			}

			return fmt.Errorf("%w\n"+
				"  To keep that login -- in your own keyring, where kyomei renews it from then on --\n"+
				"  and hand this folder to the team, close any Claude Code running on it and run:\n"+
				"    %s\n"+
				"  Or leave it alone and pull into another --config-dir", err, again)
		}

		return err
	}
	adopted, err := a.keyring.ImportOwnThenWriteMemberBadge(ctx, target, chosen.OAuth, chosen.Identity)
	if err != nil {
		return err
	}
	if adopted != nil {
		fmt.Fprintf(a.stderr, "kyomei: the login %s held is now account %d in your own keyring (`kyomei list`); the folder holds the team's badge\n", target.ConfigDir, *adopted)
	}

	return nil
}

// pickBadge chooses the badge to write: the one ref names, else the one saved
// from the last --account, else the only one.
func pickBadge(badges []mesh.BadgePayload, unavailable []mesh.Unavailable, ref string, saved int) (mesh.BadgePayload, error) {
	matches := func(b mesh.BadgePayload, r string) bool {
		return strconv.Itoa(b.Account) == r || (b.Email != "" && b.Email == r)
	}
	// The saved account is a preference, not an order: when the operator
	// reassigned this member, the account it used is simply gone, and the
	// member follows the new assignment instead of failing in a loop.
	if ref == "" && saved != 0 {
		for _, b := range badges {
			if b.Account == saved {
				return b, nil
			}
		}
	}
	want := ref
	if want != "" {
		for _, b := range badges {
			if matches(b, want) {
				return b, nil
			}
		}
		for _, u := range unavailable {
			if strconv.Itoa(u.Account) == want {
				return mesh.BadgePayload{}, fmt.Errorf("account %d is unavailable on the coordinator (%s)", u.Account, u.Code)
			}
		}

		return mesh.BadgePayload{}, fmt.Errorf("this member does not receive account %q", want)
	}
	switch len(badges) {
	case 1:
		return badges[0], nil
	case 0:
		if len(unavailable) > 0 {
			return mesh.BadgePayload{}, fmt.Errorf("no badge: account %d is unavailable on the coordinator (%s)", unavailable[0].Account, unavailable[0].Code)
		}

		return mesh.BadgePayload{}, errors.New("the operator assigned this member no account yet")
	default:
		var list []int
		for _, b := range badges {
			list = append(list, b.Account)
		}

		return mesh.BadgePayload{}, fmt.Errorf("this member receives accounts %v; choose one with --account", list)
	}
}

// pullWatch keeps the badge current: pull, then hold a /v1/wait until the
// coordinator's version moves, then pull again. Failures back off from 5 s to
// a minute and never end the loop, except the answers finalForAWatch names.
func (a *app) pullWatch(ctx context.Context, client *mesh.Client, state *memberState, ref string, target platform.ClaudeTarget, importOwn bool) error {
	backoff := 5 * time.Second
	version := ""
	for ctx.Err() == nil {
		if version == "" {
			v, view, err := a.pullOnce(ctx, client, state, ref, target, importOwn)
			if finalForAWatch(err) {
				return err
			}
			if err != nil {
				a.log.WarnContext(ctx, "pull failed; retrying", slog.String("error", err.Error()), slog.Duration("in", backoff))
				version = v
				if !sleepCtx(ctx, backoff) {
					break
				}
				backoff = min(2*backoff, time.Minute)

				continue
			}
			a.log.InfoContext(ctx, "badge written", slog.Int("account", view.Account), slog.String("configDir", view.ConfigDir),
				slog.Time("expiresAt", view.ExpiresAt), slog.Uint64("epoch", view.Epoch))
			version, backoff = v, 5*time.Second
		}
		w, err := client.Wait(ctx, version)
		switch {
		case finalForAWatch(err):
			return err
		case err != nil:
			a.log.WarnContext(ctx, "waiting on the coordinator failed; retrying", slog.String("error", err.Error()), slog.Duration("in", backoff))
			if !sleepCtx(ctx, backoff) {
				return nil
			}
			backoff = min(2*backoff, time.Minute)
			// A failed wait may have missed a renewal: pull again.
			version = ""
		case w.Changed:
			version = ""
		}
	}

	return nil
}

// finalForAWatch reports the answers no retry changes: a revocation, and a
// coordinator that retired this build. A coordinator that is itself too old
// is retried -- the operator upgrading it is exactly what a watch waits for.
func finalForAWatch(err error) bool {
	return errors.Is(err, mesh.ErrRefused) || errors.Is(err, mesh.ErrUpgradeRequired)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (a *app) pullTarget(dir string) (platform.ClaudeTarget, error) {
	if dir == "" {
		return platform.ResolveTarget("", a.getenv, a.home)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return platform.ClaudeTarget{}, fmt.Errorf("resolving %s: %w", dir, err)
	}

	return platform.ResolveTarget(filepath.Clean(abs), a.getenv, a.home)
}
