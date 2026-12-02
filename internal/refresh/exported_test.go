package refresh

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

// An exported account's refresh token belongs to another vault: renewing it
// here would consume that vault's token. Upstream must not even be called.
func TestAnExportedAccountIsNeverRenewed(t *testing.T) {
	store := seeded(t, testNow.Add(-time.Minute))
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.MarkExported(1, testNow)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	renewer := &RotatingRenewer{}
	r := &Renewal{Store: store, Renewer: renewer, Now: func() time.Time { return testNow }}

	_, err := r.EnsureFresh(context.Background(), "1", time.Hour)
	if !errors.Is(err, vault.ErrExported) {
		t.Fatalf("err = %v, want ErrExported", err)
	}
	if renewer.calls.Load() != 0 {
		t.Error("an exported account reached the token endpoint")
	}
}

// Even a fresh access token is not handed out once the account was exported:
// its deliveries were dropped with the export, and a new one would recreate
// a directory the timer then fails to renew every hour.
func TestAnExportedAccountWithAFreshTokenIsRefusedToo(t *testing.T) {
	store := seeded(t, testNow.Add(5*time.Hour))
	_ = store.Update(context.Background(), func(st *vault.State) error {
		st.MarkExported(1, testNow)

		return nil
	})
	r := &Renewal{Store: store, Renewer: &RotatingRenewer{}, Now: func() time.Time { return testNow }}
	if _, err := r.EnsureFresh(context.Background(), "1", time.Hour); !errors.Is(err, vault.ErrExported) {
		t.Fatalf("err = %v, want ErrExported", err)
	}
}
