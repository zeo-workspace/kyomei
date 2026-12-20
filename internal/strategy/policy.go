package strategy

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// policyVersion is the policy file's format. The file is outside the vault
// for the reason the quota cache is: older kyomei drops vault fields it does
// not know when it writes.
const policyVersion = 1

// DirPolicy is one config directory's policy and what the swap loop
// remembers about it.
type DirPolicy struct {
	Policy Policy `json:"policy"`
	// LastSwapAt is the last automatic swap (Cooldown counts from it).
	LastSwapAt time.Time `json:"lastSwapAt,omitzero"`
	LastSwapTo int       `json:"lastSwapTo,omitempty"`
	// ExhaustedAt is set while the directory is over its threshold with no
	// account to move to, and cleared once it is under or moved: the
	// warning is raised once per episode, not every minute.
	ExhaustedAt     time.Time `json:"exhaustedAt,omitzero"`
	ExhaustedWindow string    `json:"exhaustedWindow,omitempty"`
	// ExhaustedHeld is the last decision's Held while exhausted.
	ExhaustedHeld string `json:"exhaustedHeld,omitempty"`
}

// ClearExhausted ends the directory's exhausted episode.
func (d *DirPolicy) ClearExhausted() {
	d.ExhaustedAt, d.ExhaustedWindow, d.ExhaustedHeld = time.Time{}, "", ""
}

// PolicyFile is the policy file: one entry per config directory.
type PolicyFile struct {
	Version int                  `json:"version"`
	Dirs    map[string]DirPolicy `json:"dirs"`
}

// Set gives dir policy p, keeping what the loop remembers about it.
func (f *PolicyFile) Set(dir string, p Policy) {
	if f.Dirs == nil {
		f.Dirs = map[string]DirPolicy{}
	}
	entry := f.Dirs[dir]
	entry.Policy = p
	f.Dirs[dir] = entry
}

// PolicyStore is the policy file on disk.
type PolicyStore struct {
	Path string
}

// Read returns the policy file; an absent one reads as empty. A damaged one is
// an error: unlike the quota cache, a policy is the operator's choice and is
// not silently replaced.
func (s *PolicyStore) Read() (*PolicyFile, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	file := &PolicyFile{Version: policyVersion, Dirs: map[string]DirPolicy{}}
	if raw == nil {
		return file, nil
	}
	if err := json.Unmarshal(raw, file); err != nil {
		return nil, fmt.Errorf("strategy: reading %s: %w", s.Path, err)
	}
	if file.Version != policyVersion {
		return nil, fmt.Errorf("strategy: %s has format %d, this kyomei reads %d", s.Path, file.Version, policyVersion)
	}
	if file.Dirs == nil {
		file.Dirs = map[string]DirPolicy{}
	}

	return file, nil
}

// Update runs fn on the policy file under its lock and writes it back.
func (s *PolicyStore) Update(ctx context.Context, fn func(*PolicyFile) error) error {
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
		return fmt.Errorf("strategy: encoding the policy file: %w", err)
	}

	return platform.WriteFileAtomic(s.Path, raw, 0o600)
}
