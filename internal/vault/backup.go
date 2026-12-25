package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
)

// ExportBackup is a copy of the vault for the day this machine is lost
// (docs/TEAM-MEMBER-PROPOSAL.md §9). It differs from a full export in what it
// does to the source -- nothing: the accounts keep renewing here, so the copy
// is current only until the next renewal rotates a refresh token, and a new
// backup is taken after each one. It also carries what a restored coordinator
// needs to be accepted by its members: the epoch and the roster.
//
// kyomei 0.7.0 and older refuse the kind, which is intended: they would
// restore the accounts and drop the team without saying so.
const ExportBackup ExportKind = "backup"

// TeamSnapshot is the coordinator's side of the team in a backup. Members
// hold public keys only; the coordinator's own key is the exception.
type TeamSnapshot struct {
	// Epoch is the fencing counter. A member refuses any coordinator below
	// the highest epoch it has seen, so a restore that started again from
	// zero would be refused by every member.
	Epoch   uint64   `json:"epoch"`
	Members []Member `json:"members,omitempty"`
	// CoordinatorKey is a secret: the seed invited members pinned the public
	// half of. A restored coordinator without it would be refused by each of
	// them. PublicURL is where they reach it.
	CoordinatorKey []byte `json:"coordinatorKey,omitempty"`
	PublicURL      string `json:"publicUrl,omitempty"`
	Arbiter        string `json:"arbiter,omitempty"`
	ArbiterID      string `json:"arbiterId,omitempty"`
	// CopyKey opens what a successor that stands in gives back: without it a
	// restored coordinator could not read the logins renewed since.
	CopyKey []byte `json:"copyKey,omitempty"`
}

// TeamRestored is what RestoreBackup did with a backup's team.
type TeamRestored struct {
	Epoch        uint64 `json:"epoch"`
	MembersAdded int    `json:"membersAdded"`
	// MembersKept are members already here, by id or by name: left as they
	// are, never merged.
	MembersKept int `json:"membersKept"`
	// AssignmentsDropped counts assignments to accounts the backup did not
	// carry. A member is never given a slot by its old number alone.
	AssignmentsDropped int `json:"assignmentsDropped"`
}

// Backup returns the vault as a bundle of kind ExportBackup, changing nothing.
// Accounts whose refresh token left with a full export are skipped: the token
// here is the one the other vault now owns. Join requests still pending are
// skipped too; they expire in minutes.
func (st *State) Backup(now time.Time) Bundle {
	bundle := Bundle{Kind: ExportBackup, ExportedAt: now.UTC(), Accounts: []ExportedAccount{}, Team: &TeamSnapshot{
		Epoch: st.Epoch, CoordinatorKey: st.CoordinatorKey, PublicURL: st.PublicURL,
		Arbiter: st.Arbiter, ArbiterID: st.ArbiterID, CopyKey: st.CopyKey,
	}}
	for _, a := range st.Accounts {
		if a.ExportedAt != nil {
			continue
		}
		bundle.Accounts = append(bundle.Accounts, ExportedAccount{
			Alias: a.Alias, Email: a.Email, AccountUUID: a.AccountUUID, OAuth: a.OAuth, Identity: a.Identity,
			Number: a.Number, LongLived: a.LongLived, CopyVersion: a.Copy.Version,
		})
	}
	for _, m := range st.Members {
		if m.Pending {
			continue
		}
		// When a member last fetched a badge says nothing a restore needs,
		// and would make every fetch look like a change worth backing up.
		m.LastSeenAt, m.LastCopyAt = nil, nil
		bundle.Team.Members = append(bundle.Team.Members, m)
	}

	return bundle
}

// BundleFingerprint names what a bundle holds, apart from when it was taken:
// two backups of an unchanged vault share it, and any renewal, assignment or
// new member changes it. It is a hash, safe to keep in a status file.
func BundleFingerprint(b Bundle) string {
	// When it was taken, and the version SealBundle stamps on the way to a
	// file, are not part of what it holds.
	b.ExportedAt, b.Version = time.Time{}, exportVersion
	raw, err := json.Marshal(b)
	if err != nil {
		// Bundle holds only marshalable fields; an empty fingerprint never
		// equals a stored one, so the caller backs up again.
		return ""
	}
	sum := sha256.Sum256(raw)

	return hex.EncodeToString(sum[:16])
}

// RestoreBackup merges a backup into the vault: each account by Restore's
// rules (a newer token is never replaced by an older one), then the team. It
// only adds -- a member already here is left alone and the epoch never goes
// down.
func (st *State) RestoreBackup(b Bundle) ([]Restored, TeamRestored, error) {
	if b.Kind != ExportBackup {
		return nil, TeamRestored{}, fmt.Errorf("vault: the bundle is a %q export, not a backup", b.Kind)
	}
	results := make([]Restored, 0, len(b.Accounts))
	// slotOf maps a slot number in the backed-up vault to the slot the same
	// account has here.
	slotOf := map[int]int{}
	// The versions of another arbiter than this vault's say nothing here: any
	// renewal that this one knows of counts as later.
	comparable := b.Team == nil || st.ArbiterID == "" || st.ArbiterID == b.Team.ArbiterID
	for _, in := range b.Accounts {
		tokens, err := credential.ReadTokens(in.OAuth)
		if err != nil {
			return nil, TeamRestored{}, fmt.Errorf("restoring %s: %w", orUnknown(in.Email), err)
		}
		kind := ExportFull
		if tokens.RefreshToken == "" {
			kind = ExportAccessOnly
		}
		r, err := st.Restore(in, kind)
		if err != nil {
			return nil, TeamRestored{}, err
		}
		if r.Outcome != Kept {
			if slot, err := st.Resolve(fmt.Sprint(r.Number)); err == nil {
				slot.LongLived = in.LongLived
				// Not a new login: if the account was renewed since, by a
				// successor or by the machine that was backed up, this token
				// is spent. The arbiter's version says so.
				slot.Copy = CopyState{Restored: slot.HasRefreshToken()}
				if comparable {
					slot.Copy.Version = in.CopyVersion
				}
			}
		}
		if in.Number != 0 {
			slotOf[in.Number] = r.Number
		}
		results = append(results, r)
	}

	team := TeamRestored{Epoch: st.Epoch}
	if b.Team == nil {
		return results, team, nil
	}
	st.Epoch = max(st.Epoch, b.Team.Epoch)
	if len(st.CoordinatorKey) == 0 {
		st.CoordinatorKey = b.Team.CoordinatorKey
	}
	if st.PublicURL == "" {
		st.PublicURL = b.Team.PublicURL
	}
	if len(st.CopyKey) == 0 {
		st.CopyKey = b.Team.CopyKey
	}
	if st.Arbiter == "" {
		st.Arbiter, st.ArbiterID = b.Team.Arbiter, b.Team.ArbiterID
	}
	team.Epoch = st.Epoch
	for _, m := range b.Team.Members {
		if m.Pending {
			continue
		}
		if st.FindMember(m.ID) != nil || st.approvedByName(m.Name) {
			team.MembersKept++

			continue
		}
		var accounts []int
		for _, n := range m.Accounts {
			slot, ok := slotOf[n]
			if !ok {
				team.AssignmentsDropped++

				continue
			}
			accounts = append(accounts, slot)
		}
		var copies []int
		for _, n := range m.Successor {
			slot, ok := slotOf[n]
			if !ok {
				continue
			}
			copies = append(copies, slot)
			if a, err := st.Resolve(fmt.Sprint(slot)); err == nil && a.Copy.Alone() {
				// The login stayed as it was here, and only now is it known
				// that a successor may have renewed it.
				a.Copy = CopyState{Version: a.Copy.Version, Restored: true}
			}
		}
		m.Accounts, m.Successor, m.LastSeenAt = accounts, copies, nil
		st.Members = append(st.Members, m)
		team.MembersAdded++
	}

	return results, team, nil
}

func (st *State) approvedByName(name string) bool {
	for _, m := range st.Members {
		if !m.Pending && m.Name == name {
			return true
		}
	}

	return false
}
