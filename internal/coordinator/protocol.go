package coordinator

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/lucascouts/kyomei/internal/mesh"
)

// requireProtocol states this coordinator's protocol on every answer and
// refuses a member below mesh.MinProtocol under /v1/, before its signature or
// its membership is looked at: an old build is not trusted to be told
// anything but "upgrade". The probes answer a caller of any age -- Cloudflare,
// systemd and another coordinator's startup guard send no header.
func requireProtocol(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(mesh.ProtocolHeader, strconv.Itoa(mesh.Protocol))
		if got := mesh.ProtocolOf(r.Header); strings.HasPrefix(r.URL.Path, "/v1/") && got < mesh.MinProtocol {
			writeError(w, http.StatusUpgradeRequired, mesh.CodeUpgradeRequired, fmt.Sprintf(
				"this coordinator accepts kyomei protocol %d or newer and this machine speaks %d: upgrade kyomei to %s or newer",
				mesh.MinProtocol, got, mesh.MinProtocolRelease))

			return
		}
		next.ServeHTTP(w, r)
	})
}
