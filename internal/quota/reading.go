package quota

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrMalformedResponse reports an answer that is not the usage object.
var ErrMalformedResponse = errors.New("quota: the usage endpoint's answer is not a usage object")

// Window is one usage window of an account: how much of it is used and when it
// starts over. Name is the endpoint's key -- "five_hour", "seven_day",
// "seven_day_opus", ... -- or "model:<display name>" for a per-model weekly
// limit from the `limits` array.
type Window struct {
	Name     string    `json:"name"`
	Percent  float64   `json:"percent"`
	ResetsAt time.Time `json:"resetsAt,omitzero"`
}

// Extra is the account's paid extra usage, in the account's currency (the
// endpoint answers cents).
type Extra struct {
	Used      float64   `json:"used"`
	Limit     float64   `json:"limit"`
	Unlimited bool      `json:"unlimited,omitempty"`
	Percent   float64   `json:"percent"`
	Currency  string    `json:"currency"`
	ResetsAt  time.Time `json:"resetsAt,omitzero"`
}

// Reading is one answer of the usage endpoint for one account.
type Reading struct {
	Windows []Window  `json:"windows"`
	Extra   *Extra    `json:"extra,omitempty"`
	ReadAt  time.Time `json:"readAt"`
}

// Window returns the window named name, or nil.
func (r *Reading) Window(name string) *Window {
	if r == nil {
		return nil
	}
	for i := range r.Windows {
		if r.Windows[i].Name == name {
			return &r.Windows[i]
		}
	}

	return nil
}

// FiveHour is the name of the one window that is not weekly.
const FiveHour = "five_hour"

// ModelPrefix starts the name of a per-model weekly window.
const ModelPrefix = "model:"

// Length is how long the window runs from start to reset.
func (w Window) Length() time.Duration {
	if w.Name == FiveHour {
		return 5 * time.Hour
	}

	return 7 * 24 * time.Hour
}

// elapsed is how far into the window now is, or false when the reset is
// unknown or the window has already reset.
func (w Window) elapsed(now time.Time) (time.Duration, bool) {
	if w.ResetsAt.IsZero() {
		return 0, false
	}
	left := w.ResetsAt.Sub(now)
	if left <= 0 || left > w.Length() {
		return 0, false
	}

	return w.Length() - left, true
}

// Pace is how many points the window's use is ahead of the time that passed
// in it: positive means it is being spent faster than the window runs.
func (w Window) Pace(now time.Time) (float64, bool) {
	elapsed, ok := w.elapsed(now)
	if !ok {
		return 0, false
	}

	return w.Percent - 100*float64(elapsed)/float64(w.Length()), true
}

// ProjectedFull is when the window reaches 100 % at the pace it has had so
// far, or false when it would reset first (or nothing can be projected).
func (w Window) ProjectedFull(now time.Time) (time.Time, bool) {
	elapsed, ok := w.elapsed(now)
	if !ok || elapsed <= 0 || w.Percent <= 0 {
		return time.Time{}, false
	}
	if w.Percent >= 100 {
		return now, true
	}
	perPoint := float64(elapsed) / w.Percent
	full := now.Add(time.Duration(perPoint * (100 - w.Percent)))
	if !full.Before(w.ResetsAt) {
		return time.Time{}, false
	}

	return full, true
}

type rawWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    string   `json:"resets_at"`
}

type rawExtra struct {
	IsEnabled    bool     `json:"is_enabled"`
	UsedCredits  *float64 `json:"used_credits"`
	MonthlyLimit *float64 `json:"monthly_limit"`
	Utilization  *float64 `json:"utilization"`
	Currency     string   `json:"currency"`
	ResetsAt     string   `json:"resets_at"`
}

type rawLimit struct {
	Kind  string `json:"kind"`
	Scope struct {
		Model struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
	Percent  *float64 `json:"percent"`
	ResetsAt string   `json:"resets_at"`
}

// Parse reads the usage endpoint's answer. A window it does not recognise, or
// one with no utilization, is left out rather than failing the reading: the
// endpoint has grown keys before (seven_day_oauth_apps, limits).
func Parse(raw []byte, now time.Time) (Reading, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return Reading{}, fmt.Errorf("%w (%d bytes)", ErrMalformedResponse, len(raw))
	}
	reading := Reading{Windows: []Window{}, ReadAt: now}

	keys := make([]string, 0, len(top))
	for key := range top {
		if key == FiveHour || strings.HasPrefix(key, "seven_day") {
			keys = append(keys, key)
		}
	}
	// five_hour first, then seven_day, then the per-model ones by name.
	slices.SortFunc(keys, func(a, b string) int { return strings.Compare(windowOrder(a), windowOrder(b)) })
	for _, key := range keys {
		var w rawWindow
		if json.Unmarshal(top[key], &w) != nil || w.Utilization == nil {
			continue
		}
		reading.Windows = append(reading.Windows, Window{Name: key, Percent: *w.Utilization, ResetsAt: parseTime(w.ResetsAt)})
	}

	var limits []rawLimit
	if json.Unmarshal(top["limits"], &limits) == nil {
		for _, l := range limits {
			name := l.Scope.Model.DisplayName
			if l.Kind != "weekly_scoped" || name == "" || l.Percent == nil {
				continue
			}
			reading.Windows = append(reading.Windows, Window{Name: ModelPrefix + name, Percent: *l.Percent, ResetsAt: parseTime(l.ResetsAt)})
		}
	}

	var extra rawExtra
	if json.Unmarshal(top["extra_usage"], &extra) == nil && extra.IsEnabled && extra.UsedCredits != nil && extra.Utilization != nil {
		e := &Extra{Used: *extra.UsedCredits / 100, Percent: *extra.Utilization, Currency: extra.Currency, ResetsAt: parseTime(extra.ResetsAt)}
		if extra.MonthlyLimit == nil {
			e.Unlimited = true
		} else {
			e.Limit = *extra.MonthlyLimit / 100
		}
		if e.Currency == "" {
			e.Currency = "USD"
		}
		reading.Extra = e
	}

	return reading, nil
}

func windowOrder(key string) string {
	switch key {
	case FiveHour:
		return "0"
	case "seven_day":
		return "1"
	default:
		return "2" + key
	}
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}

	return t.UTC()
}
