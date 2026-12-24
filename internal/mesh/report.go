package mesh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// PathReport is where a member says what its machine is doing with the
// accounts it was given: how many Claude Code sessions run on each now, and --
// only when the member turned it on -- how many tokens each used per day.
// Numbers only. Added after protocol 2 and without raising it: an older
// coordinator answers 404 (ErrNotServed) and the member goes on without it.
const PathReport = "/v1/report"

// MaxSignedBody is the most of a signed request's body a coordinator reads.
const MaxSignedBody = 16 << 10

// The bounds of a report. A member is not trusted with more than its own
// numbers, and these are what keep one from filling the coordinator's disk or
// its operator's screen; together they fit MaxSignedBody.
const (
	// MaxReportRows is over all the report's days; a member with more sends
	// several reports.
	MaxReportRows     = 64
	MaxReportDays     = 64
	MaxDayRows        = 32
	MaxReportAccounts = 64
	// MaxReportSessions is per account, MaxReportTokens per number: far past
	// any real day, and far from overflowing a sum of them.
	MaxReportSessions = 1000
	MaxReportTokens   = 1_000_000_000_000
	MaxModelLen       = 64

	// ReportDays is how many days of usage a coordinator keeps, today included.
	ReportDays = 90
)

// UnknownAccount is the account of tokens the member could not attribute.
const UnknownAccount = 0

// OtherModel is where the models past MaxDayRows are added up.
const OtherModel = "other"

// ErrBadReport reports a report outside its bounds.
var ErrBadReport = errors.New("mesh: the report is not valid")

// ErrNotServed reports a coordinator that does not know the request: it runs a
// kyomei from before it existed.
var ErrNotServed = errors.New("mesh: the coordinator runs a kyomei that does not know this request")

// Report is what a member sends. The coordinator takes who it is from the
// signature, never from the body.
type Report struct {
	// Sessions are the live Claude Code sessions per team account. An account
	// that is absent has none.
	Sessions map[int]int `json:"sessions"`
	// Usage is nil while the member does not report it.
	Usage *UsageReport `json:"usage,omitempty"`
}

// UsageReport is whole days, never increments: sending one again, or losing
// one, changes nothing once a later one arrives.
type UsageReport struct {
	Days []UsageDay `json:"days"`
}

// UsageDay is everything the member counted on one UTC day, so far.
type UsageDay struct {
	Day    string       `json:"day"`
	Models []ModelUsage `json:"models"`
}

// ModelUsage is one account's use of one model.
type ModelUsage struct {
	Account int    `json:"account"`
	Model   string `json:"model"`
	Tokens
}

// Tokens are the four counts a Claude answer carries.
type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
}

// Plus is t and u added up.
func (t Tokens) Plus(u Tokens) Tokens {
	return Tokens{t.Input + u.Input, t.Output + u.Output, t.CacheRead + u.CacheRead, t.CacheWrite + u.CacheWrite}
}

// Total is all four, for ordering rows by size.
func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

// ReportResponse says how many of the report's entries were left out because
// their account is not the member's: assigned to it a moment ago, perhaps.
type ReportResponse struct {
	Ignored int `json:"ignored"`
}

// ValidModelName reports whether name can be a model's: the characters model
// ids are written with, so that a name from another machine can be printed.
func ValidModelName(name string) bool {
	if name == "" || len(name) > MaxModelLen {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.', r == ':', r == '@', r == '/', r == '[', r == ']':
		default:
			return false
		}
	}

	return true
}

// Validate checks every bound. now is the coordinator's clock; a member's may
// run ahead of it by MaxSkew, as its signature may.
func (r Report) Validate(now time.Time) error {
	if len(r.Sessions) > MaxReportAccounts {
		return fmt.Errorf("%w: sessions on more than %d accounts", ErrBadReport, MaxReportAccounts)
	}
	for account, n := range r.Sessions {
		if account < 1 || n < 0 || n > MaxReportSessions {
			return fmt.Errorf("%w: a session count is out of range", ErrBadReport)
		}
	}
	if r.Usage == nil {
		return nil
	}
	if len(r.Usage.Days) > MaxReportDays {
		return fmt.Errorf("%w: more than %d days", ErrBadReport, MaxReportDays)
	}
	latest := now.Add(MaxSkew).UTC().Format(time.DateOnly)
	seen, rows := map[string]bool{}, 0
	for _, d := range r.Usage.Days {
		// Compared as text, which DateOnly orders by date; the round trip
		// refuses any other spelling of a day, so a day has one key.
		at, err := time.Parse(time.DateOnly, d.Day)
		if err != nil || at.Format(time.DateOnly) != d.Day || d.Day > latest {
			return fmt.Errorf("%w: a day is malformed or in the future", ErrBadReport)
		}
		if seen[d.Day] {
			return fmt.Errorf("%w: a day is there twice", ErrBadReport)
		}
		seen[d.Day] = true
		if rows += len(d.Models); len(d.Models) > MaxDayRows || rows > MaxReportRows {
			return fmt.Errorf("%w: more than %d rows in a day, or %d in all", ErrBadReport, MaxDayRows, MaxReportRows)
		}
		if err := validRows(d.Models); err != nil {
			return err
		}
	}

	return nil
}

func validRows(rows []ModelUsage) error {
	type key struct {
		account int
		model   string
	}
	seen := map[key]bool{}
	for _, m := range rows {
		k := key{m.Account, m.Model}
		if m.Account < 0 || !ValidModelName(m.Model) || seen[k] {
			return fmt.Errorf("%w: a row's account or model is not valid, or is there twice", ErrBadReport)
		}
		seen[k] = true
		for _, n := range []int64{m.Input, m.Output, m.CacheRead, m.CacheWrite} {
			if n < 0 || n > MaxReportTokens {
				return fmt.Errorf("%w: a token count is out of range", ErrBadReport)
			}
		}
	}

	return nil
}

// Report sends r. ErrNotServed means the coordinator is too old to take one.
func (c *Client) Report(ctx context.Context, r Report) (ReportResponse, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return ReportResponse{}, fmt.Errorf("mesh: encoding a report: %w", err)
	}
	var out ReportResponse
	_, err = c.do(ctx, http.MethodPost, PathReport, body, true, &out)

	return out, err
}
