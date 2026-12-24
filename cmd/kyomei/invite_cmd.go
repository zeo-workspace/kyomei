package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// inviteView is the --json answer of `team invite`. Invite and Code are the
// two halves, and the reason they are two is that they travel apart: the
// line by any message, the code by voice.
type inviteView struct {
	SchemaVersion int       `json:"schemaVersion"`
	Name          string    `json:"name"`
	Accounts      []int     `json:"accounts"`
	Invite        string    `json:"invite"`
	Code          string    `json:"code"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Confirm       bool      `json:"confirm"`
}

// teamInvite approves a join in advance (docs/TEAM-MEMBER-PROPOSAL.md §3): it
// prints one line that carries everything the new machine needs, encrypted
// under a code the operator says aloud.
func (a *app) teamInvite(ctx context.Context, args []string) error {
	name, rest := splitRef(args)
	flags := newFlags("team invite")
	refs := flags.String("accounts", "", "the accounts this member receives, comma-separated (number, alias or e-mail)")
	valid := flags.Duration("valid", 24*time.Hour, "how long the invite can be used")
	confirm := flags.Bool("confirm", false, "still wait for `team approve` after the invite is used")
	address := flags.String("url", "", "the address members use (default: the one kyomeid was started with, --public-url)")
	accessID := flags.String("access-id", "", "this member's Cloudflare Access service token id, if Access is in front")
	accessSecretFile := flags.String("access-secret-file", "", "file holding that service token's secret (- for stdin)")
	person := flags.String("person", "", "whose machine it is, when one person has several (\"me\": yours)")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if name == "" || *refs == "" {
		return usageError{"team invite needs NAME and --accounts"}
	}
	whose, err := personFlag(*person)
	if err != nil {
		return err
	}
	if !mesh.ValidMemberName(name) {
		return fmt.Errorf("the name must be 1 to %d printable characters", mesh.MaxNameLen)
	}
	if (*accessID == "") != (*accessSecretFile == "") {
		return usageError{"team invite: --access-id and --access-secret-file go together"}
	}
	payload := mesh.InvitePayload{Name: name, AccessID: *accessID}
	if *accessSecretFile != "" {
		secret, err := readSecretFile(*accessSecretFile)
		if err != nil {
			return fmt.Errorf("reading the Access secret: %w", err)
		}
		payload.AccessSecret = secret
	}
	var access vault.AccessRef
	var api *cloudflareAccess
	if *accessID == "" {
		// No token made by hand: make one, when this coordinator was told
		// which application is in front of it.
		var on bool
		var err error
		if api, on, err = a.accessAPI(ctx); err != nil {
			return err
		}
		if on {
			// Checked first on a plain read, so that nothing is made at
			// Cloudflare for an invite the vault will refuse.
			if err := a.inviteWouldBeRecorded(name, *refs); err != nil {
				return err
			}
			if payload.AccessID, payload.AccessSecret, access, err = api.admitMember(ctx, name); err != nil {
				return err
			}
		}
	}
	code, err := mesh.NewInviteCode()
	if err != nil {
		return err
	}
	if payload.InviteID, err = vault.NewInviteID(); err != nil {
		return err
	}

	view := inviteView{SchemaVersion: schemaVersion, Name: name, Code: code, Confirm: *confirm}
	var shared []sharedAccount
	err = a.store.Update(ctx, func(st *vault.State) error {
		numbers, err := resolveRefs(st, *refs)
		if err != nil {
			return err
		}
		payload.URL = *address
		if payload.URL == "" {
			payload.URL = st.PublicURL
		}
		if payload.URL == "" {
			return errors.New("the address members use is not known: pass --url URL, or start kyomeid with --public-url URL")
		}
		client, err := mesh.NewClient(payload.URL)
		if err != nil {
			return err
		}
		payload.URL = client.BaseURL
		key, err := st.EnsureCoordinatorKey()
		if err != nil {
			return err
		}
		payload.CoordinatorSignPub = key.Public().(ed25519.PublicKey)
		payload.ExpiresAt = a.now().Add(*valid).UTC()
		sealed, proofKey, err := mesh.SealInvite(code, payload)
		if err != nil {
			return err
		}
		inv, err := st.AddInvite(payload.InviteID, name, numbers, proofKey, *confirm, a.now(), *valid)
		if err != nil {
			return err
		}
		st.SetInviteAccess(inv.ID, access)
		if whose != "" {
			if err := st.SetPerson(name, whose); err != nil {
				return err
			}
			inv.Person = whose
		}
		view.Invite, view.Accounts, view.ExpiresAt = sealed, inv.Accounts, inv.ExpiresAt
		shared = sharedAccounts(st, joiner{name, inv.PersonName()}, inv.Accounts, a.now())

		return nil
	})
	if err != nil {
		if api != nil && access.TokenID != "" {
			// The invite was not recorded: what was made for it admits nobody.
			err = errors.Join(err, api.remove(ctx, access))
		}

		return err
	}
	// Not a catalog event: nobody asked to join yet. The join that redeems
	// it emits member-approved (or member-join-requested under --confirm).
	a.log.InfoContext(ctx, "invite recorded", slog.String("member", name), slog.String("accounts", fmt.Sprint(view.Accounts)),
		slog.Time("expiresAt", view.ExpiresAt), slog.Bool("confirm", *confirm))
	warnShared(a.stderr, shared)
	if *asJSON {
		return writeJSON(a.stdout, view)
	}
	fmt.Fprintf(a.stderr, "kyomei: send %s the line below, by any message. It is encrypted.\n", name)
	fmt.Fprintf(a.stderr, "kyomei: then SAY this code to them -- a call, in person -- and never write it beside the line:\n\n    %s\n\n", code)
	fmt.Fprintf(a.stderr, "kyomei: they run `kyomei join --invite LINE` and type the code. Works once, until %s.\n", view.ExpiresAt.Local().Format("2006-01-02 15:04"))
	fmt.Fprintln(a.stdout, view.Invite)

	return nil
}

// inviteWouldBeRecorded answers, on a read, the refusals AddInvite would
// give for name and refs.
func (a *app) inviteWouldBeRecorded(name, refs string) error {
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	if _, err := resolveRefs(state, refs); err != nil {
		return err
	}
	for _, m := range state.Members {
		if !m.Pending && m.Name == name {
			return vault.ErrNameTaken
		}
	}

	return nil
}

// joinByInvite is the member's side: open the line with the spoken code,
// then join with a proof that stands in for the pairing code.
func (a *app) joinByInvite(ctx context.Context, invite, codeFile string, force, storeInFile bool) error {
	if _, err := os.Lstat(a.paths.MemberFile); err == nil && !force {
		return fmt.Errorf("this machine already joined a coordinator (%s); --force replaces it", a.paths.MemberFile)
	}
	if invite == "-" {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("reading the invite from stdin: %w", err)
		}
		invite = line
	}
	code, err := inviteCode(codeFile)
	if err != nil {
		return err
	}
	payload, proofKey, err := mesh.OpenInvite(code, invite)
	if err != nil {
		return err
	}
	if !a.now().Before(payload.ExpiresAt) {
		return fmt.Errorf("the invite expired at %s; ask the operator for a new one", payload.ExpiresAt.Local().Format("2006-01-02 15:04"))
	}
	if !storeInFile {
		if _, err := a.secrets.Get(ctx, memberSecretAttrs("availability-probe")); errors.Is(err, platform.ErrNoSecretService) {
			return fmt.Errorf("%w; pass --store-file to keep this member's keys in %s (0600) instead", err, a.paths.MemberFile)
		}
	}
	previous := a.previousMemberID()

	client, err := mesh.NewClient(payload.URL)
	if err != nil {
		return err
	}
	keys, err := mesh.GenerateMemberKeys()
	if err != nil {
		return err
	}
	state := memberState{
		URL: client.BaseURL, Name: payload.Name, AccessID: payload.AccessID, AccessSecret: payload.AccessSecret,
		CoordinatorPub: payload.CoordinatorSignPub,
	}
	state.SignSeed, state.EncKey = keys.MarshalSeeds()
	client.Keys, client.AccessID, client.AccessSecret = keys, state.AccessID, state.AccessSecret
	client.CoordinatorPub = payload.CoordinatorSignPub

	joined, err := client.JoinWithInvite(ctx, payload.InviteID, mesh.JoinProof(proofKey, payload.InviteID, keys.SignPublic(), keys.EncPublic()))
	if err != nil {
		return err
	}
	if joined.Code != mesh.Fingerprint(keys.SignPublic(), keys.EncPublic()) {
		return errors.New("the coordinator's code does not match this machine's keys; something between them altered the request")
	}

	return a.finishJoin(ctx, state, joined, storeInFile, previous)
}

// finishJoin keeps what a join produced -- the secrets where they belong, the
// rest in the member file -- and says what happens next.
func (a *app) finishJoin(ctx context.Context, state memberState, joined mesh.JoinResponse, storeInFile bool, previous string) error {
	state.MemberID, state.Code = joined.MemberID, joined.Code
	if storeInFile {
		state.Store = storeFile
	} else if err := a.storeMemberSecrets(ctx, state); err != nil {
		return fmt.Errorf("the coordinator recorded a join this machine could not keep; fix this and join again (a used invite needs a new one): %w", err)
	}
	if err := a.saveMember(state); err != nil {
		return err
	}
	if previous != "" && previous != state.MemberID {
		// --force replaced a membership: its keys open nothing any more.
		_ = a.secrets.Delete(ctx, memberSecretAttrs(previous))
	}
	if joined.Approved {
		fmt.Fprintf(a.stderr, "kyomei: this machine is in as %s. Run `kyomei pull --watch` (contrib/systemd/kyomei-pull.service keeps it running).\n", state.Name)
	} else {
		fmt.Fprintf(a.stderr, "kyomei: read this code to the operator, who approves it with `kyomei team approve %s`;\n", joined.Code)
		fmt.Fprintf(a.stderr, "kyomei: it expires in 15 minutes. Then run `kyomei pull --watch`.\n")
	}
	fmt.Fprintln(a.stdout, joined.Code)

	return nil
}

// inviteCode reads the spoken code from file, or asks for it on the terminal
// without echo -- never from an argument, which the shell history would keep
// right beside the invite line.
func inviteCode(file string) (string, error) {
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("reading the code: %w", err)
		}

		return string(bytes.TrimSpace(raw)), nil
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", fmt.Errorf("no terminal to ask the code on (use --code-file): %w", err)
	}
	defer func() { _ = tty.Close() }()
	fmt.Fprint(tty, "Code (the operator says it to you): ")
	typed, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(tty)
	if err != nil {
		return "", fmt.Errorf("reading the code: %w", err)
	}

	return strings.TrimSpace(string(typed)), nil
}
