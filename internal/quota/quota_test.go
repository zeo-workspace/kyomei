package quota

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// sampleUsage is the shape /api/oauth/usage answers, from Claude Code's own
// reader and claude-swap's (realiti4/claude-swap 1.4.0, oauth.py
// build_usage_result): windows as {utilization, resets_at}, extra usage in
// cents, per-model weekly limits in a `limits` array.
const sampleUsage = `{
  "five_hour": {"utilization": 42.5, "resets_at": "2026-12-03T18:00:00Z"},
  "seven_day": {"utilization": 61, "resets_at": "2026-12-08T12:00:00Z"},
  "seven_day_opus": {"utilization": 80, "resets_at": "2026-12-08T12:00:00Z"},
  "seven_day_sonnet": null,
  "seven_day_oauth_apps": {"utilization": null, "resets_at": null},
  "extra_usage": {"is_enabled": true, "used_credits": 1250, "monthly_limit": 5000, "utilization": 25, "currency": "USD"},
  "limits": [
    {"kind": "weekly_scoped", "scope": {"model": {"display_name": "Fable"}}, "percent": 12.5, "resets_at": "2026-12-09T00:00:00Z"},
    {"kind": "weekly_scoped", "scope": {}, "percent": 3}
  ]
}`

func TestParseReadsEveryWindowItKnowsAndSkipsTheRest(t *testing.T) {
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)
	r, err := Parse([]byte(sampleUsage), now)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"five_hour": 42.5, "seven_day": 61, "seven_day_opus": 80, "model:Fable": 12.5}
	if len(r.Windows) != len(want) {
		t.Fatalf("windows = %+v, want %v", r.Windows, want)
	}
	for _, w := range r.Windows {
		if want[w.Name] != w.Percent {
			t.Errorf("%s = %v, want %v", w.Name, w.Percent, want[w.Name])
		}
	}
	if w := r.Window("five_hour"); w == nil || !w.ResetsAt.Equal(time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("five_hour reset = %+v", w)
	}
	if r.Extra == nil || r.Extra.Used != 12.5 || r.Extra.Limit != 50 || r.Extra.Percent != 25 || r.Extra.Currency != "USD" {
		t.Errorf("extra = %+v", r.Extra)
	}
	if !r.ReadAt.Equal(now) {
		t.Errorf("readAt = %v", r.ReadAt)
	}
}

func TestParseRefusesWhatIsNotAnObject(t *testing.T) {
	if _, err := Parse([]byte(`[1,2]`), time.Now()); !errors.Is(err, ErrMalformedResponse) {
		t.Errorf("err = %v, want ErrMalformedResponse", err)
	}
}

func TestHTTPReaderSendsTheBearerAndReadsTheAnswer(t *testing.T) {
	var gotAuth, gotBeta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotBeta = r.Header.Get("Authorization"), r.Header.Get("anthropic-beta")
		_, _ = w.Write([]byte(sampleUsage))
	}))
	defer srv.Close()
	reader := &HTTPReader{Client: srv.Client(), Endpoint: srv.URL, Now: time.Now}

	r, err := reader.Read(context.Background(), "tok-123")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok-123" || gotBeta != oauthBeta {
		t.Errorf("headers: auth %q beta %q", gotAuth, gotBeta)
	}
	if r.Window("seven_day") == nil {
		t.Error("no seven_day window")
	}
}

func TestHTTPReaderNamesA429AndItsRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "900")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	reader := &HTTPReader{Client: srv.Client(), Endpoint: srv.URL, Now: time.Now}

	_, err := reader.Read(context.Background(), "tok")
	var limited *RateLimitedError
	if !errors.As(err, &limited) || limited.RetryAfter != 15*time.Minute {
		t.Fatalf("err = %v, want a RateLimitedError of 15m", err)
	}
	if FailureCode(err) != "http-429" {
		t.Errorf("code = %q", FailureCode(err))
	}
}

func TestTheScheduleSpeedsUpWhenHotAndBacksOffOn429(t *testing.T) {
	hot := Reading{Windows: []Window{{Name: "five_hour", Percent: 85}}}
	cool := Reading{Windows: []Window{{Name: "five_hour", Percent: 10}}}

	if got := NextInterval(BaseInterval, hot, nil); got != max(BaseInterval/2, MinInterval) {
		t.Errorf("hot: %v", got)
	}
	if got := NextInterval(MinInterval, hot, nil); got != MinInterval {
		t.Errorf("hot at the floor: %v", got)
	}
	if got := NextInterval(MinInterval, cool, nil); got != BaseInterval {
		t.Errorf("cool after hot: %v", got)
	}
	if got := NextInterval(20*time.Minute, cool, nil); got != 10*time.Minute {
		t.Errorf("cool after a back-off halves toward base: %v", got)
	}
	limited := &RateLimitedError{}
	if got := NextInterval(BaseInterval, Reading{}, limited); got != 2*BaseInterval {
		t.Errorf("429: %v", got)
	}
	if got := NextInterval(MaxInterval, Reading{}, limited); got != MaxInterval {
		t.Errorf("429 at the ceiling: %v", got)
	}
	if got := NextInterval(BaseInterval, Reading{}, &RateLimitedError{RetryAfter: 40 * time.Minute}); got != 40*time.Minute {
		t.Errorf("a longer Retry-After wins: %v", got)
	}
}

func TestTheCacheKeepsEachAccountsReadingAndError(t *testing.T) {
	store := &Store{Path: filepath.Join(t.TempDir(), "quota.json")}
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)
	reading, _ := Parse([]byte(sampleUsage), now)

	err := store.Update(context.Background(), func(c *Cache) error {
		c.Record(1, reading, nil, now)
		c.Record(2, Reading{}, &RateLimitedError{}, now)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cache, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	one, two := cache.Accounts["1"], cache.Accounts["2"]
	if one.Reading == nil || one.Reading.Window("five_hour").Percent != 42.5 || one.LastError != "" {
		t.Errorf("account 1 = %+v", one)
	}
	// seven_day_opus is at 80 %: hot, so the next read comes at half the base,
	// never sooner than the floor.
	hotWait := max(BaseInterval/2, MinInterval)
	if !one.NextReadAt.Equal(now.Add(hotWait)) {
		t.Errorf("account 1 next read %v", one.NextReadAt)
	}
	if two.LastError != "http-429" || two.Reading != nil || !two.NextReadAt.Equal(now.Add(2*BaseInterval)) {
		t.Errorf("account 2 = %+v", two)
	}
	if !cache.Due(1, now.Add(hotWait)) || cache.Due(1, now.Add(time.Minute)) || !cache.Due(3, now) {
		t.Error("due: an unread account is due, a read one waits its interval")
	}
}

func TestARecordedErrorKeepsThePreviousReading(t *testing.T) {
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)
	reading, _ := Parse([]byte(sampleUsage), now)
	c := &Cache{}
	c.Record(1, reading, nil, now)
	c.Record(1, Reading{}, errors.New("boom"), now.Add(time.Minute))
	if got := c.Accounts["1"]; got.Reading == nil || got.LastError != "unreachable" {
		t.Errorf("account = %+v", got)
	}
}

func TestPaceAndProjectionOfAWeeklyWindow(t *testing.T) {
	resets := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	// Two days into the week (5 left): 2/7 = 28.6 % of the week has passed.
	now := resets.Add(-5 * 24 * time.Hour)
	w := Window{Name: "seven_day", Percent: 50, ResetsAt: resets}

	pace, ok := w.Pace(now)
	if !ok || pace < 21 || pace > 22 {
		t.Errorf("pace = %v (ok %v), want ~21.4 points ahead of the week", pace, ok)
	}
	full, ok := w.ProjectedFull(now)
	// 50 % in 2 days -> 100 % after 4 days, i.e. 2 days from now.
	if !ok || full.Sub(now) != 48*time.Hour {
		t.Errorf("projected full in %v (ok %v), want 48h", full.Sub(now), ok)
	}
	if _, ok := (Window{Name: "seven_day", Percent: 10, ResetsAt: resets}).ProjectedFull(now); ok {
		t.Error("a window that resets before it fills has no projection")
	}
}

func TestNoCadenceReadsAnAccountMoreThanTwentyTimesAnHour(t *testing.T) {
	// claude-swap measured the endpoint's budget at ~28-30 reads an hour per
	// identity (its poll_policy.py, 2026-07-11); 20 leaves room for a manual
	// --refresh and for the adapter's hover.
	for name, d := range map[string]time.Duration{"MinInterval": MinInterval, "InUseInterval": InUseInterval} {
		if time.Hour/d > 20 {
			t.Errorf("%s = %v allows %d reads an hour", name, d, time.Hour/d)
		}
	}
}
