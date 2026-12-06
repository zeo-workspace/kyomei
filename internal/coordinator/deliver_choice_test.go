package coordinator

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// The measured defect (2026-12-06): the swap moved a folder off the account
// its settings name, and the next agent start -- `kyomei deliver <settings'
// account>` -- put it back within the minute.
func TestDeliverChoiceDoesNotUndoASwapWhenAnAgentStarts(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	events := &bytes.Buffer{}
	rig.keyring.Events = observability.NewEmitter(events, slog.LevelDebug)
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	if _, err := rig.keyring.AutoSwap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := rig.deliveredTo(t); got != 2 {
		t.Fatalf("premise: the swap left the folder on %d, want 2", got)
	}
	events.Reset()

	delivered, err := rig.keyring.DeliverChoice(context.Background(), "1", rig.dir)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 2 || delivered.Requested != 1 {
		t.Errorf("delivered account %d for a request of %d, want 2 for 1", delivered.Account, delivered.Requested)
	}
	if r := delivered.Redirect; r == nil || r.Reason != strategy.ReasonKept || r.Percent != 95 {
		t.Errorf("redirect = %+v, want kept at 95", delivered.Redirect)
	}
	if got := rig.deliveredTo(t); got != 2 {
		t.Errorf("the folder is on account %d, want it still on 2", got)
	}
	line := events.String()
	if !strings.Contains(line, `"event":"quota-swap"`) || !strings.Contains(line, `"configDir":"`+rig.dir+`"`) ||
		!strings.Contains(line, `"outcome":"kept-at-delivery"`) {
		t.Errorf("journal = %s, want a quota-swap line naming the folder and kept-at-delivery", line)
	}
}

// A choice made by hand holds until the account reaches the threshold, and a
// folder returns to its settings' account once that one has room again.
func TestDeliverChoiceWritesTheAskedAccountWhileItIsUnderItsThreshold(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	if _, err := rig.keyring.AutoSwap(context.Background()); err != nil {
		t.Fatal(err)
	}
	rig.usage(t, 1, 20) // account 1's window started over

	delivered, err := rig.keyring.DeliverChoice(context.Background(), "1", rig.dir)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 1 || delivered.Redirect != nil || delivered.Requested != 0 {
		t.Errorf("delivered = %+v, want account 1 and no redirect", delivered)
	}
	if got := rig.deliveredTo(t); got != 1 {
		t.Errorf("the folder is on account %d, want 1", got)
	}
}

// Asked for the account the folder already holds, which is over: the delivery
// does what the next tick would, and records it as the swap it is.
func TestDeliverChoiceMovesAFolderWhoseAskedAccountIsOverAndRecordsTheSwap(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)

	delivered, err := rig.keyring.DeliverChoice(context.Background(), "1", rig.dir)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 2 || delivered.Redirect == nil || delivered.Redirect.Reason != strategy.ReasonOver {
		t.Errorf("delivered = %+v (redirect %+v), want account 2, reason over", delivered, delivered.Redirect)
	}
	policies, _ := rig.keyring.Policies.Read()
	if entry := policies.Dirs[rig.dir]; !entry.LastSwapAt.Equal(testNow) || entry.LastSwapTo != 2 {
		t.Errorf("policy state = %+v, want the swap recorded", entry)
	}
}

// Nothing has the room: the asked account is written, and it is not called a
// redirect (the tick raises the exhausted warning).
func TestDeliverChoiceWritesAnExhaustedAccountWhenNoOtherHasRoom(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 93)

	delivered, err := rig.keyring.DeliverChoice(context.Background(), "1", rig.dir)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 1 || delivered.Redirect != nil {
		t.Errorf("delivered = %+v, want account 1 and no redirect", delivered)
	}
}

// Without a policy a delivery is exactly Deliver, whatever the readings say.
func TestDeliverChoiceWithoutAPolicyIsAPlainDelivery(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	if err := rig.keyring.ClearPolicy(context.Background(), rig.dir); err != nil {
		t.Fatal(err)
	}

	delivered, err := rig.keyring.DeliverChoice(context.Background(), "1", rig.dir)
	if err != nil {
		t.Fatal(err)
	}
	if delivered.Account != 1 || delivered.Redirect != nil {
		t.Errorf("delivered = %+v, want account 1 and no redirect", delivered)
	}
}

// The tick's own swap names the folder in the journal too.
func TestAutoSwapNamesTheFolderInTheJournal(t *testing.T) {
	rig := newSwapRig(t, strategy.Policy{FiveHour: 90})
	events := &bytes.Buffer{}
	rig.keyring.Events = observability.NewEmitter(events, slog.LevelDebug)
	rig.usage(t, 1, 95)
	rig.usage(t, 2, 10)
	if _, err := rig.keyring.AutoSwap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if line := events.String(); !strings.Contains(line, `"configDir":"`+rig.dir+`"`) {
		t.Errorf("journal = %s, want the quota-swap line to name %s", line, rig.dir)
	}
}
