package strategy

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// placementVersion is the placement file's format. The file is outside the
// vault for the policy file's reason: an older kyomei drops vault fields it
// does not know when it writes, and a choice of the operator must survive one.
const placementVersion = 1

// The two binding references that name no account (hub
// docs/ACCOUNTS-SYNC-PROPOSAL.md, "Vocabulary").
const (
	// RefActive: the folder follows the active account -- the one the host's
	// Claude Code holds -- and moves when it is switched.
	RefActive = "active"
	// RefOwnLogin: the folder keeps a login of its own; kyomei writes nothing
	// there.
	RefOwnLogin = "own-login"
)

// AccountRef names an account the way a choice remembers it: Ref is the own
// slot number ("4") or the team slot ("t4"), and the identity is what the
// account was when it was chosen, so a slot that later holds another account
// -- a removal and a new login, or the own 4 gone and the team's 4 offered --
// is not taken for it.
type AccountRef struct {
	Ref         string `json:"ref"`
	Email       string `json:"email,omitempty"`
	AccountUUID string `json:"accountUuid,omitempty"`
}

// Binding is a config directory's choice: an AccountRef, or Ref RefActive or
// RefOwnLogin with no identity.
type Binding = AccountRef

// Identifies answers whether an account with this uuid and e-mail is the one
// the reference was recorded for. Nothing recorded identifies anything (a
// choice written before identities were); a uuid on both sides decides alone;
// otherwise the e-mail does -- a team account carries no uuid to this machine.
func (r AccountRef) Identifies(uuid, email string) bool {
	if r.AccountUUID == "" && r.Email == "" {
		return true
	}
	if r.AccountUUID != "" && uuid != "" {
		return r.AccountUUID == uuid
	}

	return r.Email != "" && r.Email == email
}

// PlacementFile is where accounts go: each config directory's binding, the
// accounts held out of every automatic choice, and the directories on hold.
type PlacementFile struct {
	Version  int                `json:"version"`
	Bindings map[string]Binding `json:"bindings"`
	Disabled []AccountRef       `json:"disabled,omitempty"`
	// Holds is when each directory on hold is released (hold.go).
	Holds map[string]time.Time `json:"holds,omitempty"`
	// PlanEnds is when the operator said accounts' plans end (plan_end.go).
	PlanEnds []PlanEnd `json:"planEnds,omitempty"`
}

// Bind records dir's binding.
func (f *PlacementFile) Bind(dir string, b Binding) {
	if f.Bindings == nil {
		f.Bindings = map[string]Binding{}
	}
	f.Bindings[dir] = b
}

// Unbind drops dir's binding.
func (f *PlacementFile) Unbind(dir string) { delete(f.Bindings, dir) }

// SetDisabled holds ref out of the automatic choices, or puts it back.
func (f *PlacementFile) SetDisabled(ref AccountRef, disabled bool) {
	f.Disabled = slices.DeleteFunc(f.Disabled, func(d AccountRef) bool { return d.Ref == ref.Ref })
	if disabled {
		f.Disabled = append(f.Disabled, ref)
		slices.SortFunc(f.Disabled, func(a, b AccountRef) int {
			switch {
			case a.Ref < b.Ref:
				return -1
			case a.Ref > b.Ref:
				return 1
			}

			return 0
		})
	}
}

// IsDisabled answers whether ref is held out. A caller holding the account's
// identity checks it with DisabledEntry.
func (f *PlacementFile) IsDisabled(ref string) bool {
	_, ok := f.DisabledEntry(ref)

	return ok
}

// DisabledEntry is ref's entry, when it has one.
func (f *PlacementFile) DisabledEntry(ref string) (AccountRef, bool) {
	for _, d := range f.Disabled {
		if d.Ref == ref {
			return d, true
		}
	}

	return AccountRef{}, false
}

// PlacementStore is the placement file on disk.
type PlacementStore struct {
	Path string
}

// Read returns the placement file; an absent one reads as empty. A damaged one
// is an error: it holds the operator's choices and is never silently replaced.
func (s *PlacementStore) Read() (*PlacementFile, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	file := &PlacementFile{Version: placementVersion, Bindings: map[string]Binding{}}
	if raw == nil {
		return file, nil
	}
	if err := json.Unmarshal(raw, file); err != nil {
		return nil, fmt.Errorf("strategy: reading %s: %w", s.Path, err)
	}
	if file.Version != placementVersion {
		return nil, fmt.Errorf("strategy: %s has format %d, this kyomei reads %d", s.Path, file.Version, placementVersion)
	}
	if file.Bindings == nil {
		file.Bindings = map[string]Binding{}
	}

	return file, nil
}

// Update runs fn on the placement file under its lock and writes it back.
func (s *PlacementStore) Update(ctx context.Context, fn func(*PlacementFile) error) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(s.Path)); err != nil {
		return err
	}
	held, err := platform.DirLock{Path: s.Path + ".lock", Stale: 60 * time.Second}.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()

	file, err := s.Read()
	if err != nil {
		return err
	}
	if err := fn(file); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("strategy: encoding the placement file: %w", err)
	}

	return platform.WriteFileAtomic(s.Path, raw, 0o600)
}
