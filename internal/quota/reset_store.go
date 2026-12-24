package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// resetFileVersion is the reset file's format. The file is outside the vault
// for the cache's reason, but unlike the cache it cannot be thrown away: it is
// the only record of a use whose answer never came.
const resetFileVersion = 1

// PendingReset is a use that was asked for and not definitely answered. It is
// written before the request leaves, so a crash leaves it too.
type PendingReset struct {
	Account   int       `json:"account"`
	GrantID   string    `json:"grantId"`
	RequestID string    `json:"requestId"`
	SentAt    time.Time `json:"sentAt"`
	// Left is what the grant held just before.
	Left int `json:"left"`
}

type resetFile struct {
	Version int                     `json:"version"`
	Pending map[string]PendingReset `json:"pending"`
}

// ResetStore is the pending uses on disk, one per key -- the account and its
// organization, whatever slot it is in.
type ResetStore struct {
	Path string
}

// Hold lets one run at a time read, ask about and use account number's resets.
// It is held for as long as the operator takes to answer: two runs side by side
// would each be told a reset is there, and use one each.
func (s *ResetStore) Hold(ctx context.Context, number int) (release func(), err error) {
	if err := platform.EnsurePrivateDir(filepath.Dir(s.Path)); err != nil {
		return nil, err
	}
	held, err := platform.DirLock{Path: s.Path + "." + strconv.Itoa(number) + ".lock", Stale: 60 * time.Second}.Acquire(ctx)
	if err != nil {
		return nil, err
	}

	return func() { _ = held.Release() }, nil
}

// Pending is key's open request, if any.
func (s *ResetStore) Pending(key string) (PendingReset, bool, error) {
	file, err := s.read()
	if err != nil {
		return PendingReset{}, false, err
	}
	pending, ok := file.Pending[key]

	return pending, ok, nil
}

// Put records a request about to be sent. It never replaces one still open.
func (s *ResetStore) Put(ctx context.Context, key string, pending PendingReset) error {
	return s.update(ctx, func(f *resetFile) error {
		if _, open := f.Pending[key]; open {
			return errors.New("quota: the account already has a reset request without an answer")
		}
		f.Pending[key] = pending

		return nil
	})
}

// Clear drops key's request once it is settled; another request stays.
func (s *ResetStore) Clear(ctx context.Context, key, requestID string) error {
	return s.update(ctx, func(f *resetFile) error {
		if f.Pending[key].RequestID == requestID {
			delete(f.Pending, key)
		}

		return nil
	})
}

// read answers the file; an absent one is empty. A damaged one is an error: an
// open request may be in it, and starting over could use a second reset.
func (s *ResetStore) read() (*resetFile, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	file := &resetFile{Version: resetFileVersion}
	if raw != nil {
		if err := json.Unmarshal(raw, file); err != nil {
			return nil, fmt.Errorf("quota: reading %s: %w", s.Path, err)
		}
		if file.Version != resetFileVersion {
			return nil, fmt.Errorf("quota: %s has format %d, this kyomei reads %d", s.Path, file.Version, resetFileVersion)
		}
	}
	if file.Pending == nil {
		file.Pending = map[string]PendingReset{}
	}

	return file, nil
}

func (s *ResetStore) update(ctx context.Context, fn func(*resetFile) error) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(s.Path)); err != nil {
		return err
	}
	held, err := platform.DirLock{Path: s.Path + ".lock", Stale: 60 * time.Second}.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()

	file, err := s.read()
	if err != nil {
		return err
	}
	if err := fn(file); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("quota: encoding the reset file: %w", err)
	}

	return platform.WriteFileAtomic(s.Path, raw, 0o600)
}
