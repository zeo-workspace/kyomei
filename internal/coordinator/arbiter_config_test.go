package coordinator

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
)

// C24: the publication settings the route's protection rests on. None of them
// has any effect under node or a local workerd, so only reading the file can
// keep them; only a deployed run proves what they do.
func TestC24WranglerKeepsTheRouteBehindTheFrontDoor(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", "arbiter", "wrangler.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for why, want := range map[string]*regexp.Regexp{
		// Without it a fetch() to a host in the Worker's own zone goes straight
		// to the origin, past WAF and Access: the holder's Access would never
		// check the member's token the Worker relays.
		"global_fetch_strictly_public": regexp.MustCompile(`(?m)^compatibility_flags\s*=\s*\[[^\]]*"global_fetch_strictly_public"`),
		// The zone's rate-limit rule does not cover *.workers.dev.
		"workers_dev = false":  regexp.MustCompile(`(?m)^workers_dev\s*=\s*false\s*(#.*)?$`),
		"preview_urls = false": regexp.MustCompile(`(?m)^preview_urls\s*=\s*false\s*(#.*)?$`),
	} {
		if !want.Match(raw) {
			t.Errorf("arbiter/wrangler.toml lacks %s", why)
		}
	}
}

// C26: the operator is told, before deploying, what the open address costs.
func TestC26TheReadmeWarnsOfTheOpenArbitersSharedQuota(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"100,000", "error 1027", "Rate limiting rules", "counting by IP", "10 s block", "custom domain", "workers_dev = false", "preview_urls = false", "global_fetch_strictly_public"} {
		if !regexp.MustCompile(regexp.QuoteMeta(want)).Match(raw) {
			t.Errorf("README.md does not mention %q", want)
		}
	}
}
