package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// SlowRenewer has the token at once and answers after a while.
type SlowRenewer struct{ asked chan struct{} }

func (s SlowRenewer) Renew(context.Context, string) (refresh.Grant, error) {
	close(s.asked)
	time.Sleep(300 * time.Millisecond)

	return refresh.Grant{
		AccessToken: "sk-ant-oat01-" + strings.Repeat("9", 95), RefreshToken: "sk-ant-ort01-" + strings.Repeat("9", 95),
		ExpiresAt: time.Now().Add(8 * time.Hour),
	}, nil
}

// kyomeid told to stop in the middle of a renewal: the answer is the only login
// that is left, and the process stays for it.
func TestAStopWaitsForTheRenewalUnderWay(t *testing.T) {
	root := t.TempDir()
	store := vault.New(platform.Paths{VaultFile: filepath.Join(root, "v.json"), KeyFile: filepath.Join(root, "k")})
	oauth, err := json.Marshal(map[string]any{
		"accessToken": "sk-ant-oat01-" + strings.Repeat("0", 95), "refreshToken": "sk-ant-ort01-" + strings.Repeat("0", 95), "expiresAt": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "u", OAuth: oauth})

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	renewer := SlowRenewer{asked: make(chan struct{})}
	server := &coordinator.Server{
		Keyring: &coordinator.Keyring{Store: store, Home: root, Renewal: &refresh.Renewal{Store: store, Renewer: renewer, Now: time.Now}},
		Now:     time.Now, Log: slog.New(slog.NewJSONHandler(io.Discard, nil)), Holder: "here",
	}
	ctx, stop := context.WithCancel(context.Background())
	go func() { _, _ = server.Keyring.Renewal.EnsureFresh(ctx, "1", time.Hour) }()
	<-renewer.asked
	stop()
	leave(server, server.Log)
	state, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(state.Accounts[0].OAuth), "sk-ant-ort01-9") {
		t.Error("the process would have ended without the new login")
	}
}
