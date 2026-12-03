package credential

import "testing"

func TestReadPlanNamesTheSubscriptionAndTier(t *testing.T) {
	block := []byte(`{"accessToken":"a","subscriptionType":"max","rateLimitTier":"default_claude_max_20x"}`)
	if got := ReadPlan(block); got.Subscription != "max" || got.Tier != "default_claude_max_20x" {
		t.Errorf("plan = %+v", got)
	}
	if got := ReadPlan([]byte(`{"accessToken":"a"}`)); got != (Plan{}) {
		t.Errorf("a block without a plan = %+v", got)
	}
	if got := ReadPlan([]byte(`nope`)); got != (Plan{}) {
		t.Errorf("an unreadable block = %+v", got)
	}
}
