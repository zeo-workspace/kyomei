package coordinator

import (
	"bytes"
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

// signAnswers signs every answer with the coordinator's key, over the nonce
// the request carried (mesh.SignAnswer). A member that joined by invite
// checks it; one that did not ignores the header. The answer is buffered to
// be signed whole -- the largest is a member's badges, a few kilobytes.
func (s *Server) signAnswers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, nonce := s.signKey.Load(), r.Header.Get(mesh.NonceHeader)
		if key == nil || nonce == "" {
			next.ServeHTTP(w, r)

			return
		}
		buf := &answerBuffer{header: w.Header(), status: http.StatusOK}
		next.ServeHTTP(buf, r)
		s.showDelegation(w.Header())
		mesh.SignAnswer(w.Header(), *key, buf.status, nonce, buf.body.Bytes())
		w.WriteHeader(buf.status)
		_, _ = w.Write(buf.body.Bytes())
	})
}

// answerBuffer holds a handler's answer until it can be signed.
type answerBuffer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *answerBuffer) Header() http.Header         { return b.header }
func (b *answerBuffer) WriteHeader(status int)      { b.status = status }
func (b *answerBuffer) Write(p []byte) (int, error) { return b.body.Write(p) }
