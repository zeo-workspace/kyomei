package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A coordinator that retired this build: the member stops (exit 3) with the
// coordinator's own sentence, and `pull --watch` ends instead of asking again
// every minute for an answer that only an upgrade changes.
func TestPullStopsWhenTheCoordinatorRetiredThisBuild(t *testing.T) {
	root := t.TempDir()
	store := useVault(t, filepath.Join(root, "coordinator"))
	memberFile := filepath.Join(root, "member", "member.json")
	t.Setenv("KYOMEI_MEMBER", memberFile)
	server := &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: store, Renewal: &refresh.Renewal{Store: store, Renewer: refuseRenewal{}, Now: time.Now}},
		Now:     time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
	_, _ = server.TakeRole(context.Background())
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	_, stdout, _ := runCLI("join", ts.URL, "--name", "ana")
	runCLI("team", "approve", strings.TrimSpace(stdout), "--accounts", "1")

	newer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(mesh.ProtocolHeader, "9")
		w.WriteHeader(http.StatusUpgradeRequired)
		_ = json.NewEncoder(w).Encode(mesh.ErrorBody{Error: mesh.ErrorDetail{Code: mesh.CodeUpgradeRequired, Message: "upgrade kyomei to 9.0.0 or newer"}})
	}))
	defer newer.Close()
	raw, _ := os.ReadFile(memberFile)
	var state memberState
	_ = json.Unmarshal(raw, &state)
	state.URL = newer.URL
	raw, _ = json.Marshal(state)
	_ = os.WriteFile(memberFile, raw, 0o600)
	_ = store.Update(context.Background(), func(*vault.State) error { return nil })

	jail := filepath.Join(root, "jail")
	if code, _, stderr := runCLI("pull", "--config-dir", jail); code != exitBlocked || !strings.Contains(stderr, "upgrade kyomei to 9.0.0 or newer") {
		t.Errorf("pull exit %d, want 3 with the coordinator's sentence: %s", code, stderr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if code, _, stderr := runCLIWith(ctx, "pull", "--watch", "--config-dir", jail); code != exitBlocked || ctx.Err() != nil {
		t.Errorf("pull --watch exit %d (deadline: %v), want 3 at once: %s", code, ctx.Err(), stderr)
	}
}
