package quota

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ResetGrant is one banked usage-limit reset of an account, as the usage
// endpoint lists it: what Claude Code's /limit-reset offers.
type ResetGrant struct {
	ID    string
	Label string
	// Left of Total resets are still held by this grant.
	Left  int
	Total int
	// StartsAt and EndsAt bound its use; zero when the server names none.
	StartsAt time.Time
	EndsAt   time.Time
	// Clears are the usage windows a use empties, by the endpoint's keys;
	// PercentUsed is how full each is now.
	Clears      []string
	PercentUsed map[string]float64
	// UsableNow is the server's own mark; the fields below are what it says
	// about a grant without it (WhyNot).
	UsableNow     bool
	Paused        bool
	RequiresLimit bool
	Blocking      []string
	Unavailable   string
}

// ResetStatus is what the endpoint says of an account's banked resets. An
// account it says nothing about has no grants and is not ineligible.
type ResetStatus struct {
	Ineligible       bool
	IneligibleReason string
	AtLimit          bool
	CooldownUntil    time.Time
	WeeklyResetsAt   time.Time
	// Next is the grant the server puts first. It is shown and not enforced:
	// clauth uses any grant marked usable, sub2api this one only, and the
	// server has a word of its own for refusing another ("not_next_grant").
	Next   string
	Grants []ResetGrant
}

// Why a grant cannot be used now (WhyNot), a fixed vocabulary.
const (
	ResetIneligible  = "ineligible"
	ResetUsed        = "used"
	ResetBadID       = "unknown-id"
	ResetPaused      = "paused"
	ResetBlocked     = "blocked"
	ResetCooldown    = "cooldown"
	ResetEnded       = "ended"
	ResetNotStarted  = "not-started"
	ResetNotAtLimit  = "not-at-limit"
	ResetUnavailable = "unavailable"
)

// resetGrantID is the pattern Claude Code checks a grant id against before
// sending it (clauth and sub2api read the same one).
var resetGrantID = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)

// Grant is the grant listed under id.
func (s ResetStatus) Grant(id string) (ResetGrant, bool) {
	i := slices.IndexFunc(s.Grants, func(g ResetGrant) bool { return g.ID == id })
	if i < 0 {
		return ResetGrant{}, false
	}

	return s.Grants[i], true
}

// WhyNot is why g cannot be used at now, "" when it can. Only the server's own
// mark makes one usable; what it says besides can only take that away, since a
// use cannot be undone. The clock on this machine merely explains a refusal.
func (s ResetStatus) WhyNot(g ResetGrant, now time.Time) string {
	switch {
	case s.Ineligible:
		return ResetIneligible
	case g.Left <= 0:
		return ResetUsed
	case !resetGrantID.MatchString(g.ID):
		return ResetBadID
	case g.Paused:
		return ResetPaused
	case len(g.Blocking) > 0:
		// Another window stands in its way. claudectl and sub2api refuse
		// such a grant even when it is marked usable; so does this.
		return ResetBlocked
	case g.UsableNow:
		return ""
	case now.Before(s.CooldownUntil):
		return ResetCooldown
	case !g.EndsAt.IsZero() && !now.Before(g.EndsAt):
		return ResetEnded
	case now.Before(g.StartsAt):
		return ResetNotStarted
	case g.RequiresLimit && !s.AtLimit:
		return ResetNotAtLimit
	default:
		return ResetUnavailable
	}
}

// Explain is WhyNot for a person: the reason with the date, the window or the
// server's own word that goes with it. It is "" for a grant that can be used.
func (s ResetStatus) Explain(g ResetGrant, now time.Time) string {
	at := func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }
	because := func(text, word string) string {
		if word == "" {
			return text
		}

		return text + " (" + word + ")"
	}
	switch why := s.WhyNot(g, now); why {
	case ResetIneligible:
		return because("the account is not eligible", s.IneligibleReason)
	case ResetUsed:
		return "used"
	case ResetBadID:
		return "its id has a shape Claude Code does not send"
	case ResetPaused:
		return because("paused by Anthropic", g.Unavailable)
	case ResetBlocked:
		return "another limit stands in its way (" + strings.Join(g.Blocking, ", ") + ")"
	case ResetCooldown:
		return "cooling down until " + at(s.CooldownUntil)
	case ResetEnded:
		return "ended " + at(g.EndsAt)
	case ResetNotStarted:
		return "starts " + at(g.StartsAt)
	case ResetNotAtLimit:
		return "only at a limit, and the account is under it"
	case ResetUnavailable:
		return because("Anthropic does not mark it usable now", g.Unavailable)
	default:
		return why
	}
}

type rawResets struct {
	Eligible         *bool             `json:"eligible"`
	IneligibleReason string            `json:"ineligible_reason"`
	AtLimit          bool              `json:"at_limit"`
	CooldownUntil    string            `json:"cooldown_until"`
	WeeklyResetsAt   string            `json:"weekly_resets_at"`
	NextGrantID      string            `json:"next_grant_id"`
	Grants           []json.RawMessage `json:"grants"`
}

type rawGrant struct {
	ID                string             `json:"id"`
	Label             string             `json:"label"`
	ResetsLeft        int                `json:"resets_left"`
	ResetsTotal       int                `json:"resets_total"`
	StartsAt          string             `json:"starts_at"`
	EndsAt            string             `json:"ends_at"`
	Clears            []string           `json:"clears"`
	PercentUsed       map[string]float64 `json:"percent_used"`
	UsableNow         bool               `json:"usable_now"`
	Paused            bool               `json:"paused"`
	UseRequiresLimit  *bool              `json:"use_requires_limit"`
	Blocking          []string           `json:"blocking"`
	UnavailableReason string             `json:"unavailable_reason"`
}

// ParseResets reads the `cedar_ember` block out of a usage answer. A grant it
// cannot read is left out, as Parse leaves out a window: it could not be used
// either. An `error` in a 200 is the endpoint failing in-band.
func ParseResets(raw []byte) (ResetStatus, error) {
	var top map[string]json.RawMessage
	malformed := fmt.Errorf("%w (%d bytes)", ErrMalformedResponse, len(raw))
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return ResetStatus{}, malformed
	}
	if failure, ok := top["error"]; ok && string(failure) != "null" {
		return ResetStatus{}, malformed
	}
	var block rawResets
	if given, ok := top["cedar_ember"]; ok && json.Unmarshal(given, &block) != nil {
		return ResetStatus{}, malformed
	}
	status := ResetStatus{
		Ineligible:       block.Eligible != nil && !*block.Eligible,
		IneligibleReason: plain(block.IneligibleReason),
		AtLimit:          block.AtLimit,
		CooldownUntil:    parseTime(block.CooldownUntil),
		WeeklyResetsAt:   parseTime(block.WeeklyResetsAt),
		Next:             block.NextGrantID,
	}
	for _, one := range block.Grants {
		var g rawGrant
		if json.Unmarshal(one, &g) != nil || g.ID == "" {
			continue
		}
		status.Grants = append(status.Grants, ResetGrant{
			ID: grantID(g.ID), Label: plain(g.Label), Left: g.ResetsLeft, Total: max(g.ResetsTotal, g.ResetsLeft),
			StartsAt: parseTime(g.StartsAt), EndsAt: parseTime(g.EndsAt),
			Clears: plainAll(g.Clears), PercentUsed: g.PercentUsed,
			UsableNow: g.UsableNow, Paused: g.Paused, Blocking: plainAll(g.Blocking), Unavailable: plain(g.UnavailableReason),
			// Unsaid, it needs a limit: the side that refuses.
			RequiresLimit: g.UseRequiresLimit == nil || *g.UseRequiresLimit,
		})
	}

	return status, nil
}

// grantID is an id as it can be printed. One that is not Claude Code's shape
// gets a mark that keeps it so: with only its odd characters taken out, it
// could become an id that is sent, and another grant's.
func grantID(id string) string {
	if resetGrantID.MatchString(id) {
		return id
	}

	return "?" + plain(id)
}

// maxPlain bounds a word of the server's; its labels are a few words long.
const maxPlain = 80

// plain makes a word of the server's safe to print: these reach a terminal and
// a log, and a control character in one could rewrite what the operator reads
// before saying yes.
func plain(s string) string {
	kept := []rune(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}

		return r
	}, s))

	return strings.TrimSpace(string(kept[:min(len(kept), maxPlain)]))
}

func plainAll(words []string) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		out = append(out, plain(w))
	}

	return out
}
