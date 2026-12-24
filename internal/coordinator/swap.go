package coordinator

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// SwapResult is one policy directory's part of an AutoSwap run.
type SwapResult struct {
	ConfigDir string `json:"configDir"`
	From      int    `json:"from,omitempty"`
	To        int    `json:"to,omitempty"`
	Swapped   bool   `json:"swapped"`
	Exhausted bool   `json:"exhausted,omitempty"`
	// Held says what kept the accounts with room out (strategy.HeldExtraUsage).
	Held    string  `json:"held,omitempty"`
	Reason  string  `json:"reason"`
	Window  string  `json:"window,omitempty"`
	Percent float64 `json:"percent,omitempty"`
	Error   string  `json:"error,omitempty"`
	// Notify is set on the run that found a directory exhausted for the
	// first time in an episode: the one run that should tell a human.
	Notify bool `json:"notify,omitempty"`
}

// AutoSwap moves every policy directory whose account is over a threshold to
// the account strategy.Decide picks, in place: the badge is rewritten under
// Claude Code's locks, as `deliver` does, and a running session uses it on its
// next request (inplace-swap-probe, 2026-12-03). Nothing restarts.
func (k *Keyring) AutoSwap(ctx context.Context) ([]SwapResult, error) {
	if k.Policies == nil || k.QuotaStore == nil {
		return nil, errors.New("coordinator: no policy or quota store configured")
	}
	policies, err := k.Policies.Read()
	if err != nil {
		return nil, err
	}
	if len(policies.Dirs) == 0 {
		return nil, nil
	}
	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	cache, err := k.QuotaStore.Read()
	if err != nil {
		return nil, err
	}
	now := k.Renewal.Now()

	byDir := k.sessionsByDir()
	candidates := candidatesOf(state, cache, k.disabled(state), k.withReported(onAccounts(state, byDir)))
	deliveredTo := map[string]int{}
	for _, d := range state.Deliveries {
		deliveredTo[d.ConfigDir] = d.Account
	}

	dirs := make([]string, 0, len(policies.Dirs))
	for dir := range policies.Dirs {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)

	// A folder whose locks are held is decided again on the next run; it does
	// not delay the swap of the folders after it.
	ctx = platform.WithBriefLocks(ctx)
	followers, held := k.followers(), k.onHold()
	results := make([]SwapResult, 0, len(dirs))
	for _, dir := range dirs {
		entry := policies.Dirs[dir]
		// A folder following the active account moves when the host's does
		// (the CLI's followHostSwap); a policy of its own fought that binding
		// on 2026-12-17, swapping the folder away and back within the hour.
		if followers[dir] {
			results = append(results, SwapResult{ConfigDir: dir, Reason: "follows-active"})

			continue
		}
		if held(dir) {
			results = append(results, SwapResult{ConfigDir: dir, Reason: "on-hold"})

			continue
		}
		current, ok := deliveredTo[dir]
		if !ok {
			results = append(results, SwapResult{ConfigDir: dir, Reason: "not-delivered"})

			continue
		}
		decision := strategy.Decide(entry.Policy, current, candidates, now, entry.LastSwapAt)
		result := k.apply(ctx, dir, current, decision, entry)
		if result.Swapped {
			// The next folder sees where this one's sessions went: several
			// leaving one account in one run spread instead of all landing on
			// the same one.
			moveSessions(candidates, current, result.To, byDir[filepath.Clean(dir)])
		}
		results = append(results, result)
	}

	return results, k.recordSwaps(ctx, results)
}

// moveSessions counts sessions on their new account.
func moveSessions(candidates []strategy.Candidate, from, to, sessions int) {
	for i := range candidates {
		switch candidates[i].Account {
		case from:
			candidates[i].Sessions -= sessions
		case to:
			candidates[i].Sessions += sessions
		}
	}
}

// apply carries out one decision.
func (k *Keyring) apply(ctx context.Context, dir string, current int, d strategy.Decision, entry strategy.DirPolicy) SwapResult {
	result := SwapResult{
		ConfigDir: dir, From: current, Reason: d.Reason, Window: d.Window, Percent: d.Percent, Exhausted: d.Exhausted, Held: d.Held,
	}
	// configDir: the journal has to say which folder moved, with twelve of
	// them under one policy (2026-12-06).
	attrs := []slog.Attr{slog.String("configDir", dir), slog.String("window", d.Window), slog.Float64("percent", d.Percent)}
	switch {
	case d.Swap:
		result.To = d.To
		if _, err := k.Deliver(ctx, strconv.Itoa(d.To), dir); err != nil {
			result.Error = err.Error()
			k.emit(ctx, observability.EventQuotaSwap, current, append(attrs, slog.Int("to", d.To), slog.String("outcome", "failed"))...)

			return result
		}
		result.Swapped = true
		k.emit(ctx, observability.EventQuotaSwap, current, append(attrs, slog.Int("to", d.To), slog.String("outcome", "swapped"))...)
	case d.Exhausted:
		if entry.ExhaustedAt.IsZero() {
			result.Notify = true
			if d.Held != "" {
				attrs = append(attrs, slog.String("held", d.Held))
			}
			k.emit(ctx, observability.EventQuotaExhausted, current, attrs...)
		}
	}

	return result
}

// Candidates is this machine's own accounts as a swap decision sees them,
// with their last usage reading: what a member's mixed folder weighs against
// the team's accounts.
func (k *Keyring) Candidates() ([]strategy.Candidate, error) {
	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	cache := &quota.Cache{}
	if k.QuotaStore != nil {
		if cache, err = k.QuotaStore.Read(); err != nil {
			return nil, err
		}
	}

	return candidatesOf(state, cache, k.disabled(state), k.liveSessions(state)), nil
}

// disabled is the slots held out of the automatic choices, each checked
// against the identity it was disabled with: a slot a later login took is not.
// An unreadable placement file holds nothing out -- a swap is not stopped by
// it; `kyomei list` is where it is reported, on stderr.
func (k *Keyring) disabled(state *vault.State) map[int]bool {
	out := map[int]bool{}
	if k.Placement == nil {
		return out
	}
	placement, err := k.Placement.Read()
	if err != nil {
		return out
	}
	for _, a := range state.Accounts {
		if entry, ok := placement.DisabledEntry(strconv.Itoa(a.Number)); ok && entry.Identifies(a.AccountUUID, a.Email) {
			out[a.Number] = true
		}
	}

	return out
}

// followers are the folders bound to follow the active account.
func (k *Keyring) followers() map[string]bool {
	out := map[string]bool{}
	if k.Placement == nil {
		return out
	}
	placement, err := k.Placement.Read()
	if err != nil {
		return out
	}
	for dir, b := range placement.Bindings {
		if b.Ref == strategy.RefActive {
			out[dir] = true
		}
	}

	return out
}

// onHold answers whether a folder is on hold now (`kyomei hold`). An unreadable
// placement file holds none, as it disables none.
func (k *Keyring) onHold() func(dir string) bool {
	placement := &strategy.PlacementFile{}
	if k.Placement != nil {
		if read, err := k.Placement.Read(); err == nil {
			placement = read
		}
	}
	now := k.Renewal.Now()

	return func(dir string) bool {
		_, held := placement.HeldUntil(dir, now)

		return held
	}
}

// candidatesOf is every vault account as the strategy sees it.
func candidatesOf(state *vault.State, cache *quota.Cache, disabled map[int]bool, sessions map[int]int) []strategy.Candidate {
	candidates := make([]strategy.Candidate, 0, len(state.Accounts))
	for _, a := range state.Accounts {
		c := strategy.Candidate{Account: a.Number, Eligible: !a.Quarantined && a.ExportedAt == nil && !disabled[a.Number], Sessions: sessions[a.Number]}
		if plan := credential.ReadPlan(a.OAuth); plan != (credential.Plan{}) {
			c.Plan = plan.Subscription + "/" + plan.Tier
		}
		if usage, ok := cache.Of(a.Number); ok {
			c.Reading = usage.Reading
			// Its login is refused: no directory is moved there on its own.
			c.Eligible = c.Eligible && !usage.Paused()
		}
		candidates = append(candidates, c)
	}

	return candidates
}

// DeliverChoice is Deliver for a caller that names the account a directory
// should have -- `kyomei deliver`, which an agent start runs with the
// settings' account -- rather than the one a decision already picked. When
// the directory has a policy the delivery is decided by strategy.Choose: an
// asked account that is over the directory's threshold is not written; the
// directory keeps the account a swap gave it, or moves to the one with the
// most room. Delivered then names both and why.
//
// Without a policy, a quota store, or a fresh reading of the asked account,
// it is Deliver: nothing is known that could redirect it.
func (k *Keyring) DeliverChoice(ctx context.Context, ref, configDir string) (Delivered, error) {
	dir, err := cleanDir(configDir)
	if err != nil {
		return Delivered{}, err
	}
	asked, current, choice, entry, ok := k.choose(ref, dir)
	if !ok || choice.Account == asked {
		return k.Deliver(ctx, ref, configDir)
	}
	delivered, err := k.Deliver(ctx, strconv.Itoa(choice.Account), configDir)
	if err != nil {
		return delivered, err
	}
	delivered.Requested = asked
	delivered.Redirect = &Redirect{Reason: choice.Reason, Window: choice.Window, Percent: choice.Percent}
	k.emit(ctx, observability.EventQuotaSwap, asked,
		slog.String("configDir", dir), slog.String("window", choice.Window), slog.Float64("percent", choice.Percent),
		slog.Int("to", choice.Account), slog.String("outcome", choice.Reason+"-at-delivery"))
	if choice.Account == current {
		return delivered, nil // kept: no swap happened, so the cooldown's clock stays
	}
	now := k.Renewal.Now()
	err = k.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		if _, still := f.Dirs[dir]; still {
			entry.LastSwapAt, entry.LastSwapTo = now, choice.Account
			entry.ClearExhausted()
			f.Dirs[dir] = entry
		}

		return nil
	})

	return delivered, err
}

// choose reads what strategy.Choose needs for a delivery of ref into dir. ok
// is false when the delivery cannot be decided: no policy for dir, no stores,
// an account that does not resolve (Deliver reports that), or a read error.
func (k *Keyring) choose(ref, dir string) (asked, current int, choice strategy.Choice, entry strategy.DirPolicy, ok bool) {
	if k.Policies == nil || k.QuotaStore == nil {
		return 0, 0, strategy.Choice{}, entry, false
	}
	policies, err := k.Policies.Read()
	if err != nil {
		return 0, 0, strategy.Choice{}, entry, false
	}
	entry, has := policies.Dirs[dir]
	if !has {
		return 0, 0, strategy.Choice{}, entry, false
	}
	state, err := k.Store.Read()
	if err != nil {
		return 0, 0, strategy.Choice{}, entry, false
	}
	account, err := state.Resolve(ref)
	if err != nil {
		return 0, 0, strategy.Choice{}, entry, false
	}
	cache, err := k.QuotaStore.Read()
	if err != nil {
		return 0, 0, strategy.Choice{}, entry, false
	}
	for _, d := range state.Deliveries {
		if d.ConfigDir == dir {
			current = d.Account
		}
	}
	choice = strategy.Choose(entry.Policy, account.Number, current, candidatesOf(state, cache, k.disabled(state), k.liveSessions(state)), k.Renewal.Now())
	if choice.Account != account.Number && choice.Account != current && current != 0 && k.onHold()(dir) {
		// On hold, a delivery does not pick a third account: the folder
		// stays on the one it has.
		choice.Account, choice.Reason = current, strategy.ReasonKept
	}

	return account.Number, current, choice, entry, true
}

// RecordSwaps is recordSwaps for a member machine, which decides a team
// folder's swap itself and keeps the same record of it.
func (k *Keyring) RecordSwaps(ctx context.Context, results []SwapResult) error {
	if k.Policies == nil || len(results) == 0 {
		return nil
	}

	return k.recordSwaps(ctx, results)
}

// recordSwaps writes what the runs changed: a swap's time and target, and the
// start or end of an exhausted episode.
func (k *Keyring) recordSwaps(ctx context.Context, results []SwapResult) error {
	now := k.Renewal.Now()

	return k.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		for _, r := range results {
			entry, ok := f.Dirs[r.ConfigDir]
			if !ok {
				continue // its policy was removed meanwhile
			}
			switch {
			case r.Swapped:
				entry.LastSwapAt, entry.LastSwapTo = now, r.To
				entry.ClearExhausted()
			case r.Exhausted:
				if entry.ExhaustedAt.IsZero() {
					entry.ExhaustedAt, entry.ExhaustedWindow = now, r.Window
				}
				entry.ExhaustedHeld = r.Held
			case r.Reason == strategy.ReasonUnder:
				entry.ClearExhausted()
			}
			f.Dirs[r.ConfigDir] = entry
		}

		return nil
	})
}

// TickResult is what one Tick did.
type TickResult struct {
	Redelivered int           `json:"redelivered"`
	Polled      []QuotaPolled `json:"polled"`
	Swaps       []SwapResult  `json:"swaps"`
	// Failures are the turns Claude Code reported as ended by their account
	// since the last run (`kyomei claude-settings --report-failures=on`).
	Failures []SessionFailure `json:"failures,omitempty"`
}

// Tick is the timer's one run: take the failures sessions reported, rewrite
// badges about to expire, read the due accounts' usage, then swap the policy directories that are over. Each step
// runs even if an earlier one failed; their errors come back joined.
func (k *Keyring) Tick(ctx context.Context) (TickResult, error) {
	var result TickResult
	var errs []error
	failures, err := k.collectFailures(ctx)
	result.Failures = failures
	errs = append(errs, err)
	written, err := k.Redeliver(ctx)
	result.Redelivered = written
	errs = append(errs, err)
	if k.Quota != nil && k.QuotaStore != nil {
		polled, err := k.PollQuota(ctx, false)
		result.Polled = polled
		errs = append(errs, err)
	}
	if k.Policies != nil && k.QuotaStore != nil {
		swaps, err := k.AutoSwap(ctx)
		result.Swaps = swaps
		errs = append(errs, err)
	}

	return result, errors.Join(errs...)
}

// SetPolicy gives config dir its swap policy.
func (k *Keyring) SetPolicy(ctx context.Context, configDir string, p strategy.Policy) error {
	dir, err := cleanDir(configDir)
	if err != nil {
		return err
	}

	return k.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		f.Set(dir, p)

		return nil
	})
}

// ClearPolicy removes config dir's policy; the directory stays on its account.
func (k *Keyring) ClearPolicy(ctx context.Context, configDir string) error {
	dir, err := cleanDir(configDir)
	if err != nil {
		return err
	}

	return k.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		delete(f.Dirs, dir)

		return nil
	})
}
