package coordinator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Two folders with live sessions leave one full account in the same run: each
// lands on its own account, though both would have picked the same one alone.
func TestFoldersLeavingTogetherSpread(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	ctx := context.Background()
	third := rig.login(t, "three", 8*time.Hour)
	writeJSON(t, filepath.Join(third, ".claude.json"), map[string]any{
		"oauthAccount": map[string]any{"accountUuid": "acct-three", "emailAddress": "three@example.invalid"},
	})
	if _, _, err := rig.keyring.Adopt(ctx, third, "three", false); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(rig.root, "project2", "claude")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.keyring.Deliver(ctx, "1", other); err != nil {
		t.Fatal(err)
	}
	if err := rig.keyring.SetPolicy(ctx, other, strategy.Policy{FiveHour: 90}); err != nil {
		t.Fatal(err)
	}
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	rig.usage(t, 3, 20)
	rig.keyring.Sessions = func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 1, ConfigDir: rig.dir}, {PID: 2, ConfigDir: other}}
	}

	results, err := rig.keyring.AutoSwap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	to := map[int]int{}
	for _, r := range results {
		if !r.Swapped {
			t.Fatalf("not swapped: %+v", r)
		}
		to[r.To]++
	}
	if fmt.Sprint(to) != "map[2:1 3:1]" {
		t.Errorf("accounts taken = %v, want one folder each on 2 and 3", to)
	}
}

// The sessions on the members' machines count as this machine's own do.
func TestReportedSessionsWeighOnTheirAccount(t *testing.T) {
	r := newReporting(t)
	r.update(t, func(st *vault.State) error {
		st.RecordDelivery("/proj/claude", 1)

		return nil
	})
	r.f.keyring.Sessions = func() []platform.ClaudeSession {
		return []platform.ClaudeSession{{PID: 1, ConfigDir: "/proj/claude"}}
	}
	r.f.keyring.Renewal.Now = func() time.Time { return r.now }
	send(t, r.member, mesh.Report{Sessions: map[int]int{1: 3}})

	candidates, err := r.f.keyring.Candidates()
	if err != nil {
		t.Fatal(err)
	}
	if candidates[0].Sessions != 4 || candidates[1].Sessions != 0 {
		t.Errorf("sessions on the accounts = %d and %d, want 4 and 0", candidates[0].Sessions, candidates[1].Sessions)
	}
}
