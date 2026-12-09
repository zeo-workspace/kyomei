package coordinator

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/mesh"
)

// A member older than the minimum is told to upgrade before anything about it
// is looked at -- its signature, its membership, the vault.
func TestTheCoordinatorRefusesAMemberBelowItsMinimum(t *testing.T) {
	s := newServed(t)
	for _, path := range []string{mesh.PathBadges, mesh.PathWait, mesh.PathJoin} {
		method := http.MethodGet
		if path == mesh.PathJoin {
			method = http.MethodPost
		}
		// No Kyomei-Protocol header: what kyomei 0.7.0 sends.
		req, _ := http.NewRequest(method, s.http.URL+path, strings.NewReader("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body mesh.ErrorBody
		_ = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUpgradeRequired || body.Error.Code != mesh.CodeUpgradeRequired {
			t.Errorf("%s without the header: HTTP %d %q, want 426 upgrade-required", path, resp.StatusCode, body.Error.Code)
		}
		if !strings.Contains(body.Error.Message, mesh.MinProtocolRelease) {
			t.Errorf("%s: message %q does not name the release to upgrade to (%s)", path, body.Error.Message, mesh.MinProtocolRelease)
		}
		if got := resp.Header.Get(mesh.ProtocolHeader); got != strconv.Itoa(mesh.Protocol) {
			t.Errorf("%s: the refusal carries protocol %q, want %d", path, got, mesh.Protocol)
		}
	}
}

// Probes carry no header and must keep working: Cloudflare, systemd and the
// startup guard of a coordinator of any age ask them.
func TestProbesAnswerAnyProtocolAndSayTheirOwn(t *testing.T) {
	s := newServed(t)
	for _, path := range []string{mesh.PathHealthz, mesh.PathReadyz} {
		resp, err := http.Get(s.http.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s without the header: HTTP %d, want 200", path, resp.StatusCode)
		}
		if got := resp.Header.Get(mesh.ProtocolHeader); got != strconv.Itoa(mesh.Protocol) {
			t.Errorf("%s: protocol header %q, want %d", path, got, mesh.Protocol)
		}
	}
}
