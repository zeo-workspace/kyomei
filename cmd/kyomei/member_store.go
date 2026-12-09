package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
)

// storeFile is memberState.Store when the member's secrets are kept in the
// member file by the operator's choice (`join --store-file`).
const storeFile = "file"

// memberState is the member machine's file (platform.Paths.MemberFile, 0600):
// the coordinator's address, who this machine is to it, and the fencing
// memory. Since 0.8.0 the three secrets -- the two private keys and the
// Access secret -- are kept in the desktop keyring instead
// (docs/TEAM-MEMBER-PROPOSAL.md §2) and are in this struct in memory only;
// they are written to the file only under --store-file.
type memberState struct {
	URL          string `json:"url"`
	MemberID     string `json:"memberId"`
	Name         string `json:"name"`
	Code         string `json:"code"`
	SignSeed     []byte `json:"signSeed,omitempty"`
	EncKey       []byte `json:"encKey,omitempty"`
	AccessID     string `json:"accessId,omitempty"`
	AccessSecret string `json:"accessSecret,omitempty"`
	// CoordinatorPub is the coordinator's key, pinned from an invite: every
	// answer is checked against it. Empty for a member that joined by address.
	CoordinatorPub []byte `json:"coordinatorPub,omitempty"`
	// Store is storeFile, or empty for the keyring.
	Store string `json:"store,omitempty"`
	// HighestEpoch is the fencing memory: a badge from a lower epoch is
	// refused.
	HighestEpoch uint64 `json:"highestEpoch"`
	// Account is what 0.7.0 kept: the account last pulled with --account. It
	// is still read for a folder not registered yet; Folders replaced it.
	Account int `json:"account,omitempty"`
	// Folders are the team folders (member_folders.go): each configuration
	// directory this machine keeps current from the coordinator, and the
	// account it takes. Team is what the coordinator offered last.
	Folders map[string]int `json:"folders,omitempty"`
	Team    []teamAccount  `json:"team,omitempty"`
	// Mixed are the team folders that may also take one of this machine's
	// own accounts (team_swap.go). The value is the own slot the folder holds
	// now, 0 while it holds the team's.
	Mixed map[string]int `json:"mixed,omitempty"`

	// keepInFile is set for this run when a 0.7.0 file could not be migrated
	// (no keyring, or a locked one): a save must not strip the only copy.
	keepInFile bool
}

// memberSecrets is the keyring item's content.
type memberSecrets struct {
	SignSeed     []byte `json:"signSeed"`
	EncKey       []byte `json:"encKey"`
	AccessSecret string `json:"accessSecret,omitempty"`
}

// memberSecretAttrs are the attributes the keyring item is found by.
func memberSecretAttrs(memberID string) map[string]string {
	return map[string]string{"service": "kyomei", "kind": "member", "member": memberID}
}

func memberClient(state memberState) (*mesh.Client, error) {
	client, err := mesh.NewClient(state.URL)
	if err != nil {
		return nil, err
	}
	keys, err := mesh.LoadMemberKeys(state.SignSeed, state.EncKey)
	if err != nil {
		return nil, err
	}
	client.MemberID, client.Keys = state.MemberID, keys
	client.AccessID, client.AccessSecret = state.AccessID, state.AccessSecret
	if len(state.CoordinatorPub) > 0 {
		client.CoordinatorPub = state.CoordinatorPub
	}

	return client, nil
}

// loadMember reads the member file and brings the secrets to it from
// wherever they are kept: the keyring, or the file itself.
func (a *app) loadMember(ctx context.Context) (memberState, error) {
	raw, err := platform.ReadFileIfRegular(a.paths.MemberFile)
	if err != nil {
		return memberState{}, err
	}
	if raw == nil {
		return memberState{}, errors.New("this machine has not joined a coordinator; run `kyomei join URL --name NAME`")
	}
	var state memberState
	if err := json.Unmarshal(raw, &state); err != nil {
		return memberState{}, fmt.Errorf("reading %s: %w", a.paths.MemberFile, err)
	}
	switch {
	case state.Store == storeFile:
		// Said on every start: a silent file would undo the point of the flag.
		fmt.Fprintf(a.stderr, "kyomei: this member's keys are in %s (--store-file), not in a keyring\n", a.paths.MemberFile)

		return state, nil
	case len(state.SignSeed) > 0:
		return a.migrateMember(ctx, state)
	}

	sealed, err := a.secrets.Get(ctx, memberSecretAttrs(state.MemberID))
	if errors.Is(err, platform.ErrSecretNotFound) {
		return memberState{}, errors.New("this member's keys are not in the keyring (was the keyring reset?); join again with `kyomei join URL --name NAME --force`")
	}
	if err != nil {
		return memberState{}, err
	}
	var secrets memberSecrets
	if err := json.Unmarshal(sealed, &secrets); err != nil {
		return memberState{}, fmt.Errorf("the keyring's item for this member is not readable: %w", err)
	}
	state.SignSeed, state.EncKey, state.AccessSecret = secrets.SignSeed, secrets.EncKey, secrets.AccessSecret

	return state, nil
}

// migrateMember moves the secrets of a member file written by kyomei 0.7.0
// into the keyring, and takes them out of the file only after the keyring has
// given them back unchanged. With no keyring to move them to, the member
// keeps working from the file and is told why.
func (a *app) migrateMember(ctx context.Context, state memberState) (memberState, error) {
	err := a.storeMemberSecrets(ctx, state)
	if errors.Is(err, platform.ErrNoSecretService) || errors.Is(err, platform.ErrKeyringLocked) {
		fmt.Fprintf(a.stderr, "kyomei: this member's keys stay in %s for now: %v\n", a.paths.MemberFile, err)
		state.keepInFile = true

		return state, nil
	}
	if err != nil {
		return memberState{}, err
	}
	if err := a.saveMember(state); err != nil {
		return memberState{}, err
	}
	a.log.InfoContext(ctx, "this member's keys moved from member.json into the keyring", slog.String("member", state.MemberID))

	return state, nil
}

// storeMemberSecrets puts the member's secrets in the keyring and reads them
// back: an item the keyring did not keep whole must not be the only copy.
func (a *app) storeMemberSecrets(ctx context.Context, state memberState) error {
	want, err := json.Marshal(memberSecrets{SignSeed: state.SignSeed, EncKey: state.EncKey, AccessSecret: state.AccessSecret})
	if err != nil {
		return err
	}
	label := "kyomei team member"
	if u, err := url.Parse(state.URL); err == nil && u.Host != "" {
		label += " (" + u.Host + ")"
	}
	attrs := memberSecretAttrs(state.MemberID)
	if err := a.secrets.Put(ctx, label, attrs, want); err != nil {
		return err
	}
	got, err := a.secrets.Get(ctx, attrs)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return errors.New("the keyring gave back something other than what was stored in it")
	}

	return nil
}

// previousMemberID is the member this machine was before a join --force.
func (a *app) previousMemberID() string {
	raw, err := platform.ReadFileIfRegular(a.paths.MemberFile)
	if err != nil || raw == nil {
		return ""
	}
	var state memberState
	_ = json.Unmarshal(raw, &state)

	return state.MemberID
}

// saveMember writes the member file. The secrets are left out of it unless
// the file is where they are kept.
func (a *app) saveMember(state memberState) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(a.paths.MemberFile)); err != nil {
		return err
	}
	if state.Store != storeFile && !state.keepInFile {
		state.SignSeed, state.EncKey, state.AccessSecret = nil, nil, ""
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}

	return platform.WriteFileAtomic(a.paths.MemberFile, raw, 0o600)
}

func readSecretFile(path string) (string, error) {
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	secret := string(bytes.TrimSpace(raw))
	if secret == "" {
		return "", errors.New("the secret is empty")
	}

	return secret, nil
}
