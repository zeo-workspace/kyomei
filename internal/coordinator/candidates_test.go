package coordinator

import (
	"testing"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// What a successor renewed is not this machine's to hand out until the new
// login arrives, and `quota` says so when it leaves the account out.
func TestACopyThatIsBehindIsNoCandidate(t *testing.T) {
	state := &vault.State{Accounts: []vault.Account{
		{Number: 1, Copy: vault.CopyState{Version: 3, Behind: 4}},
		{Number: 2, Copy: vault.CopyState{Version: 4, Behind: 4}},
	}}
	got := candidatesOf(state, &quota.Cache{}, &strategy.PlacementFile{}, nil)
	if got[0].Eligible || got[0].Out != strategy.OutBehind {
		t.Errorf("the account a successor renewed = %+v", got[0])
	}
	if !got[1].Eligible || got[1].Out != "" {
		t.Errorf("the account whose copy is current = %+v", got[1])
	}
}
