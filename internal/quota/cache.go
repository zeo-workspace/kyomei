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

// cacheVersion is the cache file's format. The cache lives OUTSIDE the vault
// on purpose: a vault field unknown to 0.3.0/0.4.0 is dropped when they write
// (the `epoch` lesson), and a quota reading is not a secret.
const cacheVersion = 1

// AccountUsage is what kyomei knows of one account's usage.
type AccountUsage struct {
	// Reading is the last successful read; a failed read keeps it, so the
	// page can say "42 %, read 20 min ago (http-429)".
	Reading *Reading `json:"reading,omitempty"`
	// LastError is the last read's failure code (FailureCode), "" after a
	// success.
	LastError   string    `json:"lastError,omitempty"`
	LastErrorAt time.Time `json:"lastErrorAt,omitzero"`
	// IntervalSeconds is the wait NextInterval chose; NextReadAt is when the
	// account may be read again.
	IntervalSeconds int64     `json:"intervalSeconds"`
	NextReadAt      time.Time `json:"nextReadAt"`
	// RefusedAt is when the account's login was confirmed refused (Refuse).
	RefusedAt time.Time `json:"refusedAt,omitzero"`
	// Plan is the state of the account's subscription (plan.go).
	Plan PlanState `json:"plan,omitzero"`
}

// Cache is the quota file: one entry per vault account number.
type Cache struct {
	Version  int                     `json:"version"`
	Accounts map[string]AccountUsage `json:"accounts"`
}

func key(number int) string { return strconv.Itoa(number) }

func (c *Cache) put(number int, usage AccountUsage) {
	if c.Accounts == nil {
		c.Accounts = map[string]AccountUsage{}
	}
	c.Accounts[key(number)] = usage
}

// Record folds one read of account number into the cache.
func (c *Cache) Record(number int, reading Reading, err error, now time.Time) {
	usage := c.Accounts[key(number)]
	next := NextInterval(time.Duration(usage.IntervalSeconds)*time.Second, reading, err)
	if err != nil {
		usage.LastError, usage.LastErrorAt = FailureCode(err), now
	} else {
		r := reading
		r.measureBurn(usage.Reading)
		usage.Reading, usage.LastError, usage.LastErrorAt = &r, "", time.Time{}
		usage.RefusedAt = time.Time{}
	}
	usage.IntervalSeconds = int64(next / time.Second)
	usage.NextReadAt = now.Add(next)
	c.put(number, usage)
}

// Refuse marks account number's login as refused: it is out of the automatic
// choices until a read of it succeeds (Record).
func (c *Cache) Refuse(number int, now time.Time) {
	usage, ok := c.Accounts[key(number)]
	if ok && !usage.Paused() {
		usage.RefusedAt = now
		c.Accounts[key(number)] = usage
	}
}

// hurryGap is the least time between two reads a session's failure can cause:
// a session failing in a loop must not spend the endpoint's hourly budget.
const hurryGap = time.Minute

// Hurry makes account number due now, unless it is waiting out a 429 or was
// read within hurryGap.
func (c *Cache) Hurry(number int, now time.Time) {
	usage, ok := c.Accounts[key(number)]
	if !ok || !now.Before(usage.NextReadAt) || usage.LastError == "http-429" {
		return
	}
	lastRead := usage.NextReadAt.Add(-time.Duration(usage.IntervalSeconds) * time.Second)
	if now.Sub(lastRead) < hurryGap {
		return
	}
	usage.NextReadAt = now
	c.Accounts[key(number)] = usage
}

// Resume ends a pause and makes the account due: it has a new login.
func (c *Cache) Resume(number int) {
	if usage, ok := c.Accounts[key(number)]; ok && usage.Paused() {
		usage.RefusedAt, usage.NextReadAt = time.Time{}, time.Time{}
		c.Accounts[key(number)] = usage
	}
}

// Paused answers whether the account's login was last seen refused.
func (u AccountUsage) Paused() bool { return !u.RefusedAt.IsZero() }

// Due answers whether account number may be read at now.
func (c *Cache) Due(number int, now time.Time) bool {
	usage, ok := c.Accounts[key(number)]

	return !ok || !now.Before(usage.NextReadAt)
}

// DueInUse is Due for an account a running Claude Code uses: it is also due
// once its last good reading is InUseInterval old. A failed read keeps its
// back-off -- a 429 is waited out whoever is waiting for the numbers.
func (c *Cache) DueInUse(number int, now time.Time) bool {
	if c.Due(number, now) {
		return true
	}
	usage := c.Accounts[key(number)]
	if usage.LastError != "" || usage.Reading == nil {
		return false
	}

	return !now.Before(usage.Reading.ReadAt.Add(InUseInterval))
}

// Of returns account number's entry, if any.
func (c *Cache) Of(number int) (AccountUsage, bool) {
	usage, ok := c.Accounts[key(number)]

	return usage, ok
}

// Forget drops account number, for an account removed from the vault.
func (c *Cache) Forget(number int) {
	delete(c.Accounts, key(number))
}

// Store is the cache file on disk.
type Store struct {
	Path string
}

func (s *Store) lock() platform.DirLock {
	return platform.DirLock{Path: s.Path + ".lock", Stale: 60 * time.Second}
}

// Read returns the cache; an absent or unreadable file reads as empty -- the
// cache only ever saves a read, and losing it costs one.
func (s *Store) Read() (*Cache, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	cache := &Cache{Version: cacheVersion, Accounts: map[string]AccountUsage{}}
	if raw == nil {
		return cache, nil
	}
	var onDisk Cache
	if json.Unmarshal(raw, &onDisk) != nil || onDisk.Version != cacheVersion {
		return cache, nil
	}
	if onDisk.Accounts != nil {
		cache.Accounts = onDisk.Accounts
	}

	return cache, nil
}

// Update runs fn on the cache under its lock and writes it back atomically.
func (s *Store) Update(ctx context.Context, fn func(*Cache) error) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(s.Path)); err != nil {
		return err
	}
	held, err := s.lock().Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()

	cache, err := s.Read()
	if err != nil {
		return err
	}
	if err := fn(cache); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return fmt.Errorf("quota: encoding the cache: %w", err)
	}
	if err := platform.WriteFileAtomic(s.Path, raw, 0o600); err != nil {
		return errors.Join(fmt.Errorf("quota: writing the cache"), err)
	}

	return nil
}
