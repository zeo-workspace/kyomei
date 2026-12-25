package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// exportView is the --json answer of `export`.
type exportView struct {
	SchemaVersion int              `json:"schemaVersion"`
	Kind          vault.ExportKind `json:"kind"`
	File          string           `json:"file"`
	Accounts      []exportedView   `json:"accounts"`
}

type exportedView struct {
	Number int    `json:"number"`
	Email  string `json:"email,omitempty"`
	// Undelivered are the directories the account stopped being delivered
	// to: a full export ends renewal here, so the timer must not try.
	Undelivered []string `json:"undelivered"`
}

// export writes accounts to an encrypted file (see vault/export.go). A full
// export moves them: their refresh tokens are single-use, so the accounts are
// marked exported here in the same locked update that read them, and stop
// renewing. --access-only copies badges instead and changes nothing here.
func (a *app) export(ctx context.Context, args []string) error {
	refs, rest := leadingRefs(args)
	flags := newFlags("export")
	out := flags.String("out", "", "the file to write (must not exist)")
	accessOnly := flags.Bool("access-only", false, "export access tokens only; the accounts keep renewing here")
	passFile := flags.String("passphrase-file", "", "read the passphrase from FILE (- for stdin) instead of the terminal")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := flags.Parse(rest); err != nil {
		return usageError{fmt.Sprintf("export: %v", err)}
	}
	refs = append(refs, flags.Args()...)
	if *out == "" {
		return usageError{"export needs --out FILE"}
	}
	if _, err := os.Lstat(*out); err == nil {
		return fmt.Errorf("refusing to overwrite %s; choose another --out", *out)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("checking %s: %w", *out, err)
	}

	passphrase, err := a.passphrase(*passFile, true)
	if err != nil {
		return err
	}
	kind := vault.ExportFull
	if *accessOnly {
		kind = vault.ExportAccessOnly
		// A badge is only worth sending with most of its life left: renew
		// what has under an hour, then rewrite the directories the renewal
		// just revoked, as `renew` does.
		if err := a.freshenForExport(ctx, refs); err != nil {
			return err
		}
	}

	view := exportView{SchemaVersion: schemaVersion, Kind: kind, File: *out, Accounts: []exportedView{}}
	written := false
	writeExport := func(st *vault.State) error {
		accounts, err := selectForExport(st, refs, kind)
		if err != nil {
			return err
		}
		bundle := vault.Bundle{Kind: kind, ExportedAt: a.now().UTC()}
		for _, acct := range accounts {
			if kind == vault.ExportFull {
				if err := st.CheckMayLeave(acct.Number); err != nil {
					return err
				}
			}
			travelling, err := vault.ExportAccount(acct, kind)
			if err != nil {
				return err
			}
			bundle.Accounts = append(bundle.Accounts, travelling)
		}
		sealed, err := vault.SealBundle(passphrase, bundle)
		if err != nil {
			return err
		}
		if err := platform.WriteFileAtomic(*out, sealed, 0o600); err != nil {
			return err
		}
		written = true
		for _, acct := range accounts {
			entry := exportedView{Number: acct.Number, Email: acct.Email, Undelivered: []string{}}
			if kind == vault.ExportFull {
				entry.Undelivered = append(entry.Undelivered, st.MarkExported(acct.Number, a.now())...)
			}
			view.Accounts = append(view.Accounts, entry)
		}

		return nil
	}
	if kind == vault.ExportFull {
		// Read, write the file and mark exported in one locked update: no
		// renewal can rotate the token between the copy and the mark (I-11).
		err = a.store.Update(ctx, writeExport)
	} else {
		// Nothing changes here: a plain read, so the vault is not rewritten.
		var st *vault.State
		if st, err = a.store.Read(); err == nil {
			err = writeExport(st)
		}
	}
	if err != nil {
		if written {
			// The file holds refresh tokens the vault was not told it gave
			// away: two live copies. Remove it rather than leave that.
			if rmErr := os.Remove(*out); rmErr != nil {
				return fmt.Errorf("%w; and %s could not be removed, delete it yourself before anyone restores it: %v", err, *out, rmErr)
			}
		}

		return err
	}

	if *asJSON {
		return writeJSON(a.stdout, view)
	}
	for _, v := range view.Accounts {
		fmt.Fprintf(a.stderr, "kyomei: exported account %d (%s)\n", v.Number, orDash(v.Email))
		for _, dir := range v.Undelivered {
			fmt.Fprintf(a.stderr, "kyomei:   no longer redelivered to %s (its badge works until it expires)\n", dir)
		}
	}
	if kind == vault.ExportFull {
		fmt.Fprintln(a.stderr, "kyomei: these accounts stop renewing here; restore the file on the other machine")
	}
	fmt.Fprintln(a.stdout, *out)

	return nil
}

// selectForExport resolves refs, or picks every account that can go when
// there are none. Naming an account that cannot go is an error; skipping it
// silently would export less than was asked for.
func selectForExport(st *vault.State, refs []string, kind vault.ExportKind) ([]vault.Account, error) {
	var picked []vault.Account
	if len(refs) == 0 {
		for _, acct := range st.Accounts {
			if acct.ExportedAt != nil || (kind == vault.ExportFull && !acct.HasRefreshToken()) {
				continue
			}
			picked = append(picked, acct)
		}
		if len(picked) == 0 {
			return nil, fmt.Errorf("no account can be exported: %w", errNothingToDo)
		}

		return picked, nil
	}
	seen := map[int]bool{}
	for _, ref := range refs {
		acct, err := st.Resolve(ref)
		if err != nil {
			return nil, err
		}
		if !seen[acct.Number] {
			seen[acct.Number] = true
			picked = append(picked, *acct)
		}
	}

	return picked, nil
}

func (a *app) freshenForExport(ctx context.Context, refs []string) error {
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	if len(refs) == 0 {
		for _, acct := range state.Accounts {
			if acct.ExportedAt == nil && acct.HasRefreshToken() {
				refs = append(refs, fmt.Sprint(acct.Number))
			}
		}
	}
	renewed := false
	for _, ref := range refs {
		acct, err := state.Resolve(ref)
		if err != nil {
			return err
		}
		if acct.ExportedAt != nil || !acct.HasRefreshToken() {
			continue
		}
		before := string(acct.OAuth)
		after, err := a.keyring.Renewal.EnsureFresh(ctx, ref, time.Hour)
		if err != nil {
			return err
		}
		renewed = renewed || string(after.OAuth) != before
	}
	if !renewed {
		return nil
	}
	_, err = a.keyring.Redeliver(ctx)

	return err
}

// restore merges an export file into the vault (vault.State.Restore), or a
// backup with its team (vault.State.RestoreBackup). Exit 2 when every account
// and member was already there, at least as new.
func (a *app) restore(ctx context.Context, args []string) error {
	if slices.Contains(args, "--host") || slices.Contains(args, "-host") {
		return a.restoreHost(ctx, args)
	}
	file, rest := splitRef(args)
	flags := newFlags("restore")
	passFile := flags.String("passphrase-file", "", "read the passphrase from FILE (- for stdin) instead of the terminal")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	if file == "" {
		return usageError{"restore needs FILE"}
	}
	raw, err := platform.ReadFileIfRegular(file)
	if err != nil {
		return err
	}
	if raw == nil {
		return fmt.Errorf("%s does not exist", file)
	}
	passphrase, err := a.passphrase(*passFile, false)
	if err != nil {
		return err
	}
	bundle, err := vault.OpenBundle(passphrase, raw)
	if err != nil {
		return err
	}

	var results []vault.Restored
	var team *vault.TeamRestored
	err = a.store.Update(ctx, func(st *vault.State) error {
		results = results[:0]
		if bundle.Kind == vault.ExportBackup {
			restored, t, err := st.RestoreBackup(bundle)
			results, team = restored, &t

			return err
		}
		for _, in := range bundle.Accounts {
			r, err := st.Restore(in, bundle.Kind)
			if err != nil {
				return err
			}
			results = append(results, r)
		}

		return nil
	})
	if err != nil {
		return err
	}

	changed := false
	for _, r := range results {
		changed = changed || r.Outcome != vault.Kept
	}
	changed = changed || (team != nil && team.MembersAdded > 0)
	if *asJSON {
		if err := writeJSON(a.stdout, struct {
			SchemaVersion int              `json:"schemaVersion"`
			Kind          vault.ExportKind `json:"kind"`
			Accounts      []vault.Restored `json:"accounts"`
			// Team is set when the file was a backup.
			Team *vault.TeamRestored `json:"team,omitempty"`
		}{schemaVersion, bundle.Kind, results, team}); err != nil {
			return err
		}
	} else {
		for _, r := range results {
			fmt.Fprintf(a.stdout, "%d\t%s\t%s\n", r.Number, r.Outcome, orDash(r.Email))
			if r.Reason != "" {
				fmt.Fprintf(a.stderr, "kyomei: account %d kept: %s\n", r.Number, r.Reason)
			}
		}
		if team != nil {
			fmt.Fprintf(a.stderr, "kyomei: team restored: epoch %d, %d member(s) added, %d already here\n", team.Epoch, team.MembersAdded, team.MembersKept)
			if team.AssignmentsDropped > 0 {
				fmt.Fprintf(a.stderr, "kyomei: %d assignment(s) pointed at accounts the backup did not carry and were dropped; check `kyomei team list`\n", team.AssignmentsDropped)
			}
			fmt.Fprintln(a.stderr, "kyomei: an account renewed after this backup was taken holds a dead refresh token: its first renewal here is refused, and `kyomei add` logs it in again")
		}
		if bundle.Kind == vault.ExportAccessOnly {
			fmt.Fprintln(a.stderr, "kyomei: access-only accounts cannot renew; they work until their tokens expire")
		}
	}
	if !changed {
		return errNothingToDo
	}

	return nil
}

// reactivate lets an exported account renew here again. Only right when the
// other copy is gone or was never restored: if the other vault has renewed,
// the token here is spent and the next renewal quarantines the account.
func (a *app) reactivate(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	if err := parse(newFlags("reactivate"), rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{"reactivate needs REF"}
	}
	var number int
	notExported := false
	err := a.store.Update(ctx, func(st *vault.State) error {
		acct, err := st.Resolve(ref)
		if err != nil {
			return err
		}
		number = acct.Number
		if acct.ExportedAt == nil {
			notExported = true

			return errNothingToDo
		}
		_, err = st.Reactivate(ref)

		return err
	})
	if notExported {
		fmt.Fprintf(a.stderr, "kyomei: account %d was not exported\n", number)

		return errNothingToDo
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "kyomei: account %d renews here again; if another vault restored it and renewed, the next renewal here is refused and it needs `kyomei add`\n", number)
	fmt.Fprintln(a.stdout, number)

	return nil
}

// passphrase reads it from file ("-" is stdin) or, without one, from the
// terminal with echo off -- never from an argument, which ps(1) and the shell
// history would keep. confirm asks twice: a typo in an export's passphrase
// makes the file unopenable.
func (a *app) passphrase(file string, confirm bool) ([]byte, error) {
	if file != "" {
		var raw []byte
		var err error
		if file == "-" {
			// A passphrase, not a file: 4 KiB bounds a mistaken pipe.
			raw, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
		} else {
			raw, err = os.ReadFile(file)
		}
		if err != nil {
			return nil, fmt.Errorf("reading the passphrase: %w", err)
		}
		raw = bytes.TrimRight(raw, "\r\n")
		if len(raw) == 0 {
			return nil, errors.New("the passphrase is empty")
		}

		return raw, nil
	}

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("no terminal to ask the passphrase on (use --passphrase-file): %w", err)
	}
	defer func() { _ = tty.Close() }()
	ask := func(prompt string) ([]byte, error) {
		fmt.Fprint(tty, prompt)
		p, err := term.ReadPassword(int(tty.Fd()))
		fmt.Fprintln(tty)
		if err != nil {
			return nil, fmt.Errorf("reading the passphrase: %w", err)
		}

		return p, nil
	}
	first, err := ask("Passphrase: ")
	if err != nil {
		return nil, err
	}
	if !confirm {
		return first, nil
	}
	if len([]rune(string(first))) < vault.MinPassphraseLen {
		return nil, vault.ErrPassphraseTooShort
	}
	second, err := ask("Again: ")
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(first, second) {
		return nil, errors.New("the two passphrases differ")
	}

	return first, nil
}

// leadingRefs takes the positional REFs before the first flag.
func leadingRefs(args []string) ([]string, []string) {
	for i, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return args[:i], args[i:]
		}
	}

	return args, nil
}
