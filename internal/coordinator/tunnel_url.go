package coordinator

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// CheckTunnelURL refuses a --tunnel-url the arbiter would refuse, before it is
// asked, and one that is the arbiter itself: it would forward to itself.
func CheckTunnelURL(tunnel, arbiter string) error {
	if err := checkTunnel(tunnel); err != nil {
		return err
	}
	if sameHost(tunnel, arbiter) {
		return fmt.Errorf("--tunnel-url %s is the arbiter itself: name this machine's own tunnel, or the arbiter would forward to itself", tunnel)
	}

	return nil
}

// checkTunnelURL accepts what the arbiter will: https with a host and a port
// at most, or plain http to this machine (for a local arbiter only).
func checkTunnel(raw string) error {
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
