package coordinator

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/strategy"
)

// Both the asked account and the one the folder holds are full, a third has
// room: an agent start moves the folder there, unless it is on hold.
func TestADeliveryDoesNotPickAThirdAccountForAFolderOnHold(t *testing.T) {
	for _, held := range []bool{false, true} {
		rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
		ctx := context.Background()
		if _, _, err := rig.keyring.Adopt(ctx, rig.loginAs(t, "three", "acct-three", "t", 8*time.Hour), "", false); err != nil {
			t.Fatal(err)
		}
		rig.usage(t, 1, 95)
		rig.usage(t, 2, 96)
		rig.usage(t, 3, 10)
		rig.keyring.Placement = &strategy.PlacementStore{Path: filepath.Join(rig.root, "data", "placement.json")}
		want := 3
		if held {
			want = 1
			if err := rig.keyring.Placement.Update(ctx, func(f *strategy.PlacementFile) error {
				f.Hold(rig.dir, testNow.Add(time.Hour))

				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		delivered, err := rig.keyring.DeliverChoice(ctx, "2", rig.dir)
		if err != nil {
			t.Fatal(err)
		}
		if delivered.Account != want {
			t.Errorf("held %v: delivered account %d, want %d", held, delivered.Account, want)
		}
	}
}
