package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// onlineWithin is how recent a last request must be to count as online: a
// member holds a /v1/wait for 90 s, so a live one is never quiet for longer
// than two of them.
const onlineWithin = 3 * time.Minute

// checkTunnelURL accepts what the arbiter will: https with a host and a port
// at most, or plain http to this machine (for a local arbiter only).
func checkTunnelURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("--tunnel-url %q is not a URL", raw)
	}
	host := u.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return fmt.Errorf("--tunnel-url %q must be https", raw)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("--tunnel-url %q must be a scheme, a host and a port, nothing more", raw)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("--tunnel-url %q has no valid port", raw)
		}
	}
	if len(raw) > 512 {
		return fmt.Errorf("--tunnel-url is over 512 characters")
	}

	return nil
}

// sameHost reports whether a and b reach the same place: one hostname, which
// on Cloudflare is one Worker whatever the port; on loopback, one port too.
func sameHost(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || !strings.EqualFold(ua.Hostname(), ub.Hostname()) {
		return false
	}
	host := strings.ToLower(ua.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return effectivePort(ua) == effectivePort(ub)
	}

	return true
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "http" {
		return "80"
	}

	return "443"
}

// roster prints who the arbiter has seen. Exit 1 when it cannot be asked.
func roster(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("kyomeid roster", flag.ContinueOnError)
	flags.SetOutput(stderr)
	arbiter := flags.String("arbiter", "", "the arbiter Worker's URL")
	if err := flags.Parse(args); err != nil {
		return exitError
	}
	if *arbiter == "" {
		_, _ = fmt.Fprintln(stderr, "kyomeid roster: --arbiter URL is required")

		return exitError
	}
	home, _ := os.UserHomeDir()
	paths, err := platform.DefaultPaths(os.Getenv, home)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "kyomeid roster: %v\n", err)

		return exitError
	}
	key, err := platform.ArbiterKey(paths.ArbiterKeyFile)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "kyomeid roster: %v\n", err)

		return exitError
	}
	b := &coordinator.ArbiterBaton{URL: *arbiter, Key: key, Client: &http.Client{Timeout: 10 * time.Second}}
	r, err := b.Roster(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "kyomeid roster: %v\n", err)

		return exitError
	}
	names := map[string]string{}
	if state, err := vault.New(paths).Read(); err != nil {
		_, _ = fmt.Fprintf(stderr, "kyomeid roster: members shown by id: reading this machine's vault: %v\n", err)
	} else {
		for _, m := range state.Members {
			names[m.ID] = m.Name
		}
	}
	printRoster(stdout, r, names, base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))

	return exitOK
}

func printRoster(w io.Writer, r coordinator.Roster, names map[string]string, self string) {
	now := time.UnixMilli(r.Now)
	// presence answers "online" or "offline", and ", seen 40s ago".
	presence := func(lastSeen int64) (string, string) {
		ago := max(now.Sub(time.UnixMilli(lastSeen)).Truncate(time.Second), 0)
		if ago <= onlineWithin {
			return "online", ", seen " + ago.String() + " ago"
		}

		return "offline", ", seen " + ago.String() + " ago"
	}

	if h := r.Holder; h != nil {
		tunnel := h.Origin
		if tunnel == "" {
			tunnel = "none named: members get no-holder"
		}
		_, _ = fmt.Fprintf(w, "baton held by %s, epoch %d, until %s, tunnel %s\n", h.Key, h.Epoch, time.UnixMilli(h.ExpiresAt).UTC().Format(time.RFC3339), tunnel)
	} else {
		_, _ = fmt.Fprintln(w, "no coordinator holds the baton")
	}
	for _, c := range r.Coordinators {
		state, seen := presence(c.LastSeen)
		if c.Key == self {
			state += " (this machine)"
		}
		_, _ = fmt.Fprintf(w, "coordinator %s %s%s\n", c.Key, state, seen)
	}
	members := append([]coordinator.RosterMember(nil), r.Members...)
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
	for _, m := range members {
		who := m.ID
		if name := names[m.ID]; name != "" {
			who = fmt.Sprintf("%s (%s)", name, m.ID)
		}
		state, seen := presence(m.LastSeen)
		_, _ = fmt.Fprintf(w, "member %s %s%s\n", who, state, seen)
	}
}
