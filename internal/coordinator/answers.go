package coordinator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// logRequests writes one line per request: the boundary, not the inside. The
// query is left out -- it carries nothing secret today, and a log that never
// holds one cannot leak one later.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.Log.InfoContext(r.Context(), "request",
			slog.String("method", r.Method), slog.String("path", r.URL.Path),
			slog.Int("protocol", mesh.ProtocolOf(r.Header)),
			slog.Int("status", rec.status), slog.Duration("took", s.Now().Sub(start)))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func writeWire(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeWire(w, status, mesh.ErrorBody{Error: mesh.ErrorDetail{Code: code, Message: message}})
}

// badgeVersion changes whenever any badge the member would receive changes:
// a renewal, an export, a quarantine, a new epoch, a new assignment. It is a
// hash, so it says that something changed and nothing about the tokens. For a
// successor it moves with its copies' versions too: a renewal that failed was
// announced all the same, and a copy that does not have that number is not used.
func badgeVersion(state *vault.State, member vault.Member, epoch uint64) string {
	h := sha256.New()
	fmt.Fprintf(h, "kyomei-badge-version-v1|%d", epoch)
	for _, number := range member.Accounts {
		fmt.Fprintf(h, "|%d", number)
		account, err := state.Resolve(fmt.Sprint(number))
		if err != nil {
			h.Write([]byte(":gone"))

			continue
		}
		fmt.Fprintf(h, ":%s:%t:%t", accessTokenIn(account.OAuth), account.ExportedAt != nil, account.Quarantined || account.Copy.IsBehind())
		if slices.Contains(member.Successor, number) {
			fmt.Fprintf(h, ":%d", account.Copy.Version)
		}
	}

	return hex.EncodeToString(h.Sum(nil))[:16]
}
