package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// What the members report (mesh.Report): how many Claude Code sessions run on
// each account on their machines, and the tokens those that chose to say so
// used. It is kept outside the vault, beside the usage cache: an older kyomei
// drops the vault fields it does not know, and none of this is a secret.

const reportsVersion = 1

// SessionsFresh is how long a session count stands. A watch reports at least
// every 90 seconds, so one this old is of a machine that is off or asleep.
const SessionsFresh = 10 * time.Minute

// MemberReports is one machine's part of the file.
type MemberReports struct {
	// Name and Person are as of its last report, or its revocation: a machine
	// that left the vault keeps its past usage under its person.
	Name   string `json:"name"`
	Person string `json:"person"`
	// Sessions per account, as of SessionsAt on the coordinator's clock.
	Sessions   map[int]int `json:"sessions,omitempty"`
	SessionsAt time.Time   `json:"sessionsAt,omitzero"`
	// Reporting is whether its last report carried usage.
	Reporting bool `json:"reporting"`
	// Days are the machine's own totals per UTC day.
	Days map[string][]mesh.ModelUsage `json:"days,omitempty"`
}

// ReportsFile is every machine's reports, by member id.
type ReportsFile struct {
	Version int                      `json:"version"`
	Members map[string]MemberReports `json:"members"`
}

// ReportStore is the reports file on disk.
type ReportStore struct {
	Path string

	// mu keeps this process's own requests from waiting on each other through
	// the lock directory, which is polled.
	mu sync.Mutex
}

// Read answers the file; an absent one is empty. A damaged one is an error,
// and is never written over: the days in it cannot be read again.
func (s *ReportStore) Read() (*ReportsFile, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	file := &ReportsFile{Version: reportsVersion}
	if raw != nil {
		if err := json.Unmarshal(raw, file); err != nil {
			return nil, fmt.Errorf("coordinator: reading %s: %w", s.Path, err)
		}
		if file.Version != reportsVersion {
			return nil, fmt.Errorf("coordinator: %s has format %d, this kyomei reads %d", s.Path, file.Version, reportsVersion)
		}
	}
	if file.Members == nil {
		file.Members = map[string]MemberReports{}
	}

	return file, nil
}

// update runs fn on the file under its lock, drops what is past its time and
// writes the rest.
func (s *ReportStore) update(ctx context.Context, now time.Time, fn func(*ReportsFile)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	fn(file)
	file.expire(now)
	raw, err := json.Marshal(file)
	if err != nil {
		return fmt.Errorf("coordinator: encoding the reports: %w", err)
	}

	return platform.WriteFileAtomic(s.Path, raw, 0o600)
}

// expire drops the days past mesh.ReportDays, and a machine nothing is left
// of. Days compare as text, which their format orders by date.
func (f *ReportsFile) expire(now time.Time) {
	oldest := now.UTC().AddDate(0, 0, -(mesh.ReportDays - 1)).Format(time.DateOnly)
	for id, m := range f.Members {
		maps.DeleteFunc(m.Days, func(day string, _ []mesh.ModelUsage) bool { return day < oldest })
		if len(m.Days) == 0 && !m.Reporting && !m.fresh(now) {
			delete(f.Members, id)
		}
	}
}

// fresh is whether the machine's session counts still stand. Either way: a
// clock set back must not keep a count alive until it catches up.
func (m MemberReports) fresh(now time.Time) bool {
	return !m.SessionsAt.IsZero() && now.Sub(m.SessionsAt).Abs() < SessionsFresh
}

// Record keeps what member sent, and answers how many entries it left out for
// naming an account the member is not assigned. r must be valid.
func (s *ReportStore) Record(ctx context.Context, member vault.Member, r mesh.Report, now time.Time) (int, error) {
	ignored := 0
	err := s.update(ctx, now, func(f *ReportsFile) {
		m := f.Members[member.ID]
		m.Name, m.Person = member.Name, member.PersonName()
		m.Sessions, m.SessionsAt = map[int]int{}, now.UTC()
		for account, n := range r.Sessions {
			if !slices.Contains(member.Accounts, account) {
				ignored++

				continue
			}
			if n > 0 {
				m.Sessions[account] = n
			}
		}
		m.Reporting = r.Usage != nil
		if r.Usage != nil {
			for _, day := range r.Usage.Days {
				ignored += m.replaceDay(day, member.Accounts)
			}
		}
		f.Members[member.ID] = m
	})

	return ignored, err
}

// replaceDay puts day's rows in place of what was kept for it. What was
// reported for an account since taken from the member stays: the member can no
// longer say anything about it.
func (m *MemberReports) replaceDay(day mesh.UsageDay, assigned []int) (ignored int) {
	theirs := func(account int) bool {
		return account == mesh.UnknownAccount || slices.Contains(assigned, account)
	}
	rows := make([]mesh.ModelUsage, 0, len(day.Models))
	for _, row := range day.Models {
		if !theirs(row.Account) {
			ignored++

			continue
		}
		if row.Total() > 0 {
			rows = append(rows, row)
		}
	}
	for _, old := range m.Days[day.Day] {
		if !theirs(old.Account) && len(rows) < 2*mesh.MaxDayRows {
			rows = append(rows, old)
		}
	}
	if len(rows) == 0 {
		delete(m.Days, day.Day)

		return ignored
	}
	if m.Days == nil {
		m.Days = map[string][]mesh.ModelUsage{}
	}
	m.Days[day.Day] = rows

	return ignored
}

// Revoked takes the session counts of machines that are out away, and leaves
// their usage under the person each belonged to at the end.
func (s *ReportStore) Revoked(ctx context.Context, gone []vault.Member, now time.Time) error {
	before, err := s.Read()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(gone, func(m vault.Member) bool { _, ok := before.Members[m.ID]; return ok }) {
		return nil
	}

	return s.update(ctx, now, func(f *ReportsFile) {
		for _, member := range gone {
			m, ok := f.Members[member.ID]
			if !ok {
				continue
			}
			m.Name, m.Person = member.Name, member.PersonName()
			m.Sessions, m.SessionsAt, m.Reporting = nil, time.Time{}, false
			f.Members[member.ID] = m
		}
	})
}

// ReportedSessions is how many Claude Code sessions run on each account on
// the members' machines, as they last said. A count over SessionsFresh old,
// one of a member no longer here, and one on an account since taken from it
// are left out; so is this machine's own use. It is a hint for spreading
// sessions, so a file that cannot be read is no sessions known.
func (k *Keyring) ReportedSessions(now time.Time) map[int]int {
	sessions := map[int]int{}
	if k.Reports == nil {
		return sessions
	}
	file, err := k.Reports.Read()
	if err != nil || len(file.Members) == 0 {
		return sessions
	}
	state, err := k.Store.Read()
	if err != nil {
		return sessions
	}
	for _, member := range state.Members {
		m, ok := file.Members[member.ID]
		if member.Pending || !ok || !m.fresh(now) {
			continue
		}
		for account, n := range m.Sessions {
			if slices.Contains(member.Accounts, account) {
				sessions[account] += n
			}
		}
	}

	return sessions
}

// report is POST /v1/report. Who is reporting is who signed; the body only
// carries numbers, checked whole before any is kept.
func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	member, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if s.Keyring.Reports == nil {
		http.NotFound(w, r)

		return
	}
	if !s.reports.allow(member.ID, s.Now()) {
		writeError(w, http.StatusTooManyRequests, mesh.CodeTooMany, "too many reports; the next one can wait")

		return
	}
	// authenticate read the body within its bound, and left it to be read.
	raw, err := io.ReadAll(r.Body)
	var report mesh.Report
	if err = errors.Join(err, json.Unmarshal(raw, &report)); err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, "the body is not a report")

		return
	}
	if err := report.Validate(s.Now()); err != nil {
		writeError(w, http.StatusBadRequest, mesh.CodeBadRequest, err.Error())

		return
	}
	ignored, err := s.Keyring.Reports.Record(r.Context(), member, report, s.Now())
	if err != nil {
		s.internal(w, r, err)

		return
	}
	writeWire(w, http.StatusOK, mesh.ReportResponse{Ignored: ignored})
}

// memberLimiter holds each member to the pace of a join: each report rewrites
// a file, and one a minute is what a watch sends.
type memberLimiter struct {
	mu sync.Mutex
	by map[string]*joinLimiter
}

func (l *memberLimiter) allow(member string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.by == nil {
		l.by = map[string]*joinLimiter{}
	}
	if l.by[member] == nil {
		l.by[member] = &joinLimiter{}
	}

	return l.by[member].allow(now)
}
