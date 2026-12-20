package quota

import (
	"encoding/json"
	"testing"
	"time"
)

func TestExtraUsageTellsOffFromNotReported(t *testing.T) {
	for body, want := range map[string]ExtraState{
		`{}`:                                   ExtraUnknown,
		`{"extra_usage":null}`:                 ExtraUnknown,
		`{"extra_usage":{}}`:                   ExtraUnknown,
		`{"extra_usage":{"is_enabled":"yes"}}`: ExtraUnknown,
		`{"extra_usage":{"is_enabled":false}}`: ExtraOff,
		`{"extra_usage":{"is_enabled":true}}`:  ExtraOn,
		`{"extra_usage":{"is_enabled":true,"used_credits":10,"utilization":1}}`: ExtraOn,
	} {
		r, err := Parse([]byte(body), time.Unix(0, 0))
		if err != nil {
			t.Fatal(err)
		}
		// Through JSON, as the cache and the mesh carry it.
		raw, _ := json.Marshal(r)
		var back Reading
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatal(err)
		}
		if r.ExtraUsage() != want || back.ExtraUsage() != want {
			t.Errorf("%s: %q, then %q after JSON; want %q", body, r.ExtraUsage(), back.ExtraUsage(), want)
		}
	}
	if got := (&Reading{Extra: &Extra{}}).ExtraUsage(); got != ExtraOn {
		t.Errorf("a reading of an older kyomei with amounts = %q", got)
	}
	if got := (*Reading)(nil).ExtraUsage(); got != ExtraUnknown {
		t.Errorf("no reading = %q", got)
	}
}
