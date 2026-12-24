package sensor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
)

// A transcript line says which model answered and what it cost in tokens, not
// which account paid. That is known only from which account the folder held
// when the line was written, so once a machine counts its usage it also keeps
// this history: per folder, what it held and since when. It never leaves the
// machine.

const usageFileVersion = 1

// historyDays is how far back the history answers for: past the days a count
// still takes lines for (openDays).
const historyDays = openDays + 2

// maxHeld bounds one folder's entries. An automatic swap is five minutes from
// the last, so only something switching in a loop gets here.
const maxHeld = 4000

// UsageFile is this machine's choice to count its usage, and the history the
// count needs.
type UsageFile struct {
	Version int `json:"version"`
	// Enabled is `kyomei report-usage on`; Since is when it was typed. Nothing
	// older is counted: the choice covers what comes after it.
	Enabled bool      `json:"enabled"`
	Since   time.Time `json:"since,omitzero"`
	// For is the team membership the choice was made for, empty on a machine
	// that had joined none. Another team is another choice.
	For string `json:"for,omitempty"`
	// Held is, per configuration directory, what it held from when.
	Held map[string][]Held `json:"held,omitempty"`
	// LookedAt is when the folders were last compared with Held.
	LookedAt time.Time `json:"lookedAt,omitzero"`
}

// EnabledFor is whether the choice covers the membership memberID.
func (f *UsageFile) EnabledFor(memberID string) bool { return f.Enabled && f.For == memberID }

// Held is a folder's holder from At on: the account's reference, or empty
// when kyomei stopped writing the folder.
type Held struct {
	At     time.Time `json:"at"`
	Holder string    `json:"holder"`
}

// lookEvery is how often a look that finds nothing new is still written down;
// lookGap how old the last one may be for a change to be taken as just made.
const (
	lookEvery = 5 * time.Minute
	lookGap   = 2 * lookEvery
)

// Differs is whether Note has anything to write: current is each folder's
// holder now.
func (f *UsageFile) Differs(now time.Time, current map[string]string) bool {
	if now.Sub(f.LookedAt).Abs() >= lookEvery {
		return true
	}
	for dir, holder := range current {
		if f.now(dir) != holder {
			return true
		}
	}
	for dir := range f.Held {
		if f.now(dir) != current[dir] {
			return true
		}
	}

	return false
}

func (f *UsageFile) now(dir string) string {
	if held := f.Held[dir]; len(held) > 0 {
		return held[len(held)-1].Holder
	}

	return ""
}

// Note records what changed since the last look: a folder with another
// holder, a new one, and one that current no longer names. kyomei looks
// before and after each command, so a change it makes is noted as it is made.
// One found after a long gap was made by something that keeps no history -- an
// older kyomei -- at a moment nobody knows: the account is unknown from the
// last look on.
func (f *UsageFile) Note(now time.Time, current map[string]string) {
	if f.Held == nil {
		f.Held = map[string][]Held{}
	}
	unseen := !f.LookedAt.IsZero() && now.Sub(f.LookedAt) > lookGap
	for dir := range f.Held {
		if _, held := current[dir]; !held {
			f.note(dir, "", now, unseen)
		}
	}
	for dir, holder := range current {
		f.note(dir, holder, now, unseen)
	}
	f.LookedAt = now.UTC()
	f.trim(now)
}

func (f *UsageFile) note(dir, holder string, now time.Time, unseen bool) {
	last := f.now(dir)
	if last == holder {
		return
	}
	if unseen && last != "" && holder != "" {
		f.add(dir, betweenHolders(last, holder), f.LookedAt)
	}
	f.add(dir, holder, now)
}

func (f *UsageFile) add(dir, holder string, at time.Time) {
	held := f.Held[dir]
	at = at.UTC()
	// A clock set back must not put an entry before the one it follows.
	if len(held) > 0 && at.Before(held[len(held)-1].At) {
		at = held[len(held)-1].At
	}
	f.Held[dir] = append(held, Held{At: at, Holder: holder})
}

// betweenHolders is the unknown account of the time between two holders: the
// team's when both were the same team's, else this machine's own -- what may
// be the member's own use is not the team's to hear of.
func betweenHolders(a, b string) string {
	_, teamA, _ := ReadHolder(a)
	_, teamB, _ := ReadHolder(b)
	if teamA != "" && teamA == teamB {
		return TeamHolder(mesh.UnknownAccount, teamA)
	}

	return OwnHolder(mesh.UnknownAccount)
}

// trim drops the entries that ended before historyDays, and the folders with
// nothing else.
func (f *UsageFile) trim(now time.Time) {
	oldest := now.AddDate(0, 0, -historyDays)
	for dir, held := range f.Held {
		first := max(0, len(held)-maxHeld)
		for first+1 < len(held) && !held[first+1].At.After(oldest) {
			first++
		}
		if held = held[first:]; len(held) == 1 && held[0].Holder == "" && held[0].At.Before(oldest) {
			delete(f.Held, dir)

			continue
		}
		f.Held[dir] = held
	}
}

// HolderAt answers what dir held at a moment, and whether a line written then
// is counted at all: not while kyomei was not writing the folder, nor before
// it first did -- that is its owner's own use, not one of an account here. A
// message still being answered while its folder is swapped is written after
// the swap, and counts for the new account.
func (f *UsageFile) HolderAt(dir string, at time.Time) (string, bool) {
	held := f.Held[dir]
	for i := len(held) - 1; i >= 0; i-- {
		if !held[i].At.After(at) {
			return held[i].Holder, held[i].Holder != ""
		}
	}

	return "", false
}

// A holder is how the history names an account: "4" for this machine's own
// account 4, "t4/ID" for the team's account 4 under the membership ID. The ID
// is there so that a machine that joins another team never reports to it what
// it did for the first.

// OwnHolder names this machine's own account.
func OwnHolder(account int) string { return strconv.Itoa(account) }

// TeamHolder names a team's account under a membership.
func TeamHolder(account int, memberID string) string { return fmt.Sprintf("t%d/%s", account, memberID) }

// ReadHolder is what OwnHolder (with an empty memberID) and TeamHolder wrote.
func ReadHolder(holder string) (account int, memberID string, ok bool) {
	number, memberID, team := strings.Cut(holder, "/")
	if team {
		number = strings.TrimPrefix(number, "t")
	}
	account, err := strconv.Atoi(number)

	return account, memberID, err == nil && account >= 0
}

// Move re-keys the folders to moves, for `kyomei move-dir`.
func (f *UsageFile) Move(to func(dir string) (string, bool)) {
	moved := map[string][]Held{}
	for dir, held := range f.Held {
		if other, ok := to(dir); ok {
			dir = other
		}
		moved[dir] = held
	}
	f.Held = moved
}

// UsageStore is the usage file on disk.
type UsageStore struct {
	Path string
}

// Read answers the file; an absent one is off. A damaged one is an error: it
// holds a choice, and must not be taken for the other one.
func (s *UsageStore) Read() (*UsageFile, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	file := &UsageFile{Version: usageFileVersion}
	if raw == nil {
		return file, nil
	}
	if err := json.Unmarshal(raw, file); err != nil {
		return nil, fmt.Errorf("sensor: reading %s: %w", s.Path, err)
	}
	if file.Version != usageFileVersion {
		return nil, fmt.Errorf("sensor: %s has format %d, this kyomei reads %d", s.Path, file.Version, usageFileVersion)
	}

	return file, nil
}

// Update runs fn on the file under its lock and writes it back, unless fn
// fails.
func (s *UsageStore) Update(ctx context.Context, fn func(*UsageFile) error) error {
	return updatePrivate(ctx, s.Path, 0, func() (any, error) {
		file, err := s.Read()
		if err != nil {
			return nil, err
		}
		if err := fn(file); err != nil {
			return nil, err
		}

		return file, nil
	})
}

// updatePrivate holds path's lock while next makes its new content, and
// writes it; nil content writes nothing. wait is DirLock's.
func updatePrivate(ctx context.Context, path string, wait time.Duration, next func() (any, error)) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return err
	}
	held, err := platform.DirLock{Path: path + ".lock", Stale: 60 * time.Second, Wait: wait}.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()
	content, err := next()
	if err != nil || content == nil {
		return err
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("sensor: encoding %s: %w", path, err)
	}
	// Most passes find nothing new, and the count is megabytes.
	if before, err := platform.ReadFileIfRegular(path); err == nil && bytes.Equal(before, raw) {
		return nil
	}

	return platform.WriteFileAtomic(path, raw, 0o600)
}
