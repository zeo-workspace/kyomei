package quota

import (
	"errors"
	"testing"
	"time"
)

var resetsNow = time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

// sampleResets is a usage body with its `cedar_ember` block. The shape is the
// one three open-source readers agree on (clauth, claudectl, sub2api, read
// 2026-12-24); every id, label and number is made up.
const sampleResets = `{
  "five_hour": {"utilization": 100, "resets_at": "2026-12-24T18:00:00Z"},
  "cedar_ember": {
    "eligible": true, "ineligible_reason": null, "at_limit": true,
    "cooldown_until": null, "weekly_resets_at": "2026-12-28T12:00:00Z",
    "next_grant_id": "synthetic-weekly",
    "grants": [
      {"id": "synthetic-weekly", "label": "Synthetic\u001b[31m weekly", "resets_total": 2, "resets_left": 1,
       "starts_at": "2026-12-01T00:00:00Z", "ends_at": "2027-01-10T22:00:00Z",
       "clears": ["five_hour", "seven_day"], "blocking": [], "percent_used": {"five_hour": 100, "seven_day": 61},
       "paused": false, "usable_now": true, "use_requires_limit": true, "unavailable_reason": null},
      {"id": 7, "resets_left": "many"},
      {"id": "synthetic-later", "resets_left": 1, "clears": ["seven_day_overage_included"], "usable_now": false}
    ]
  }
}`

func TestParseResetsReadsTheBlockAndSkipsAGrantItCannotRead(t *testing.T) {
	s, err := ParseResets([]byte(sampleResets))
	if err != nil {
		t.Fatal(err)
	}
	if s.Ineligible || !s.AtLimit || s.Next != "synthetic-weekly" || !s.CooldownUntil.IsZero() {
		t.Errorf("status = %+v", s)
	}
	if len(s.Grants) != 2 {
		t.Fatalf("grants = %+v, want the two readable ones", s.Grants)
	}
	g, ok := s.Grant("synthetic-weekly")
	if !ok || g.Left != 1 || g.Total != 2 || len(g.Clears) != 2 || !g.UsableNow || g.PercentUsed["seven_day"] != 61 {
		t.Errorf("grant = %+v", g)
	}
	if g.Label != "Synthetic[31m weekly" {
		t.Errorf("label = %q: a control character of the server's reached a terminal", g.Label)
	}
	if !g.EndsAt.Equal(time.Date(2027, 1, 10, 22, 0, 0, 0, time.UTC)) {
		t.Errorf("endsAt = %v", g.EndsAt)
	}
	if later, _ := s.Grant("synthetic-later"); !later.RequiresLimit {
		t.Error("a grant that does not say reads as needing a limit, the careful side")
	}
}

// Cleaning an id for the terminal must not turn it into one that can be sent:
// it would name another grant than the server's.
func TestAnIdThatHadToBeCleanedCannotBeUsed(t *testing.T) {
	s, err := ParseResets([]byte(`{"cedar_ember": {"at_limit": true, "grants": [{"id": "syn\u0007thetic", "resets_left": 1, "usable_now": true}]}}`))
	if err != nil || len(s.Grants) != 1 {
		t.Fatalf("status = %+v, %v", s, err)
	}
	if why := s.WhyNot(s.Grants[0], resetsNow); why != ResetBadID {
		t.Errorf("WhyNot(%q) = %q, want %q", s.Grants[0].ID, why, ResetBadID)
	}
}

func TestParseResetsWithoutABlockHasNoGrants(t *testing.T) {
	for _, body := range []string{`{}`, `{"cedar_ember": null}`, `{"cedar_ember": {}}`} {
		s, err := ParseResets([]byte(body))
		if err != nil || len(s.Grants) != 0 || s.Ineligible {
			t.Errorf("%s = %+v, %v", body, s, err)
		}
	}
}

func TestParseResetsRefusesWhatIsNotAUsageAnswer(t *testing.T) {
	for _, body := range []string{`[1]`, `null`, `not json`, `{"error": {"type": "x"}}`, `{"cedar_ember": "soon"}`} {
		if _, err := ParseResets([]byte(body)); !errors.Is(err, ErrMalformedResponse) {
			t.Errorf("%s: err = %v, want ErrMalformedResponse", body, err)
		}
	}
}

func TestWhyNotNamesWhatKeepsAGrantFromBeingUsed(t *testing.T) {
	usable := ResetGrant{ID: "g-1", Left: 1, UsableNow: true, RequiresLimit: true}
	held := ResetGrant{ID: "g-1", Left: 1, RequiresLimit: true}
	soon := resetsNow.Add(time.Hour)
	past := resetsNow.Add(-time.Hour)
	for name, c := range map[string]struct {
		status ResetStatus
		grant  func(ResetGrant) ResetGrant
		from   ResetGrant
		want   string
	}{
		"usable":        {from: usable, want: ""},
		"ineligible":    {status: ResetStatus{Ineligible: true}, from: usable, want: ResetIneligible},
		"used":          {from: usable, grant: func(g ResetGrant) ResetGrant { g.Left = 0; return g }, want: ResetUsed},
		"bad id":        {from: usable, grant: func(g ResetGrant) ResetGrant { g.ID = "../x"; return g }, want: ResetBadID},
		"paused":        {from: usable, grant: func(g ResetGrant) ResetGrant { g.Paused = true; return g }, want: ResetPaused},
		"blocked":       {from: usable, grant: func(g ResetGrant) ResetGrant { g.Blocking = []string{"seven_day"}; return g }, want: ResetBlocked},
		"cooldown":      {status: ResetStatus{CooldownUntil: soon, AtLimit: true}, from: held, want: ResetCooldown},
		"cooldown over": {status: ResetStatus{CooldownUntil: past, AtLimit: true}, from: held, want: ResetUnavailable},
		"ended":         {from: held, grant: func(g ResetGrant) ResetGrant { g.EndsAt = past; return g }, want: ResetEnded},
		"not started":   {from: held, grant: func(g ResetGrant) ResetGrant { g.StartsAt = soon; return g }, want: ResetNotStarted},
		"not at limit":  {from: held, want: ResetNotAtLimit},
		"unmarked":      {status: ResetStatus{AtLimit: true}, from: held, want: ResetUnavailable},
	} {
		grant := c.from
		if c.grant != nil {
			grant = c.grant(grant)
		}
		if got := c.status.WhyNot(grant, resetsNow); got != c.want {
			t.Errorf("%s: WhyNot = %q, want %q", name, got, c.want)
		}
	}
}
