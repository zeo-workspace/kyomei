package coordinator

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// SwapResult is one policy directory's part of an AutoSwap run.
type SwapResult struct {
	ConfigDir string  `json:"configDir"`
	From      int     `json:"from,omitempty"`
	To        int     `json:"to,omitempty"`
	Swapped   bool    `json:"swapped"`
	Exhausted bool    `json:"exhausted,omitempty"`
	Reason    string  `json:"reason"`
	Window    string  `json:"window,omitempty"`
	Percent   float64 `json:"percent,omitempty"`
	Error     string  `json:"error,omitempty"`
	// Notify is set on the run that found a directory exhausted for the
	// first time in an episode: the one run that should tell a human.
	Notify bool `json:"notify,omitempty"`
}

// AutoSwap moves every policy directory whose account is over a threshold to
// the account with the most headroom, in place: the badge is rewritten under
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

	candidates := make([]strategy.Candidate, 0, len(state.Accounts))
	for _, a := range state.Accounts {
		c := strategy.Candidate{Account: a.Number, Eligible: !a.Quarantined && a.ExportedAt == nil}
		if usage, ok := cache.Of(a.Number); ok {
			c.Reading = usage.Reading
		}
		candidates = append(candidates, c)
	}
	deliveredTo := map[string]int{}
	for _, d := range state.Deliveries {
		deliveredTo[d.ConfigDir] = d.Account
	}

	dirs := make([]string, 0, len(policies.Dirs))
	for dir := range policies.Dirs {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)

	results := make([]SwapResult, 0, len(dirs))
	for _, dir := range dirs {
		entry := policies.Dirs[dir]
		current, ok := deliveredTo[dir]
		if !ok {
			results = append(results, SwapResult{ConfigDir: dir, Reason: "not-delivered"})

			continue
		}
		decision := strategy.Decide(entry.Policy, current, candidates, now, entry.LastSwapAt)
		results = append(results, k.apply(ctx, dir, current, decision, entry))
	}

	return results, k.recordSwaps(ctx, results)
}

// apply carries out one decision.
func (k *Keyring) apply(ctx context.Context, dir string, current int, d strategy.Decision, entry strategy.DirPolicy) SwapResult {
	result := SwapResult{
		ConfigDir: dir, From: current, Reason: d.Reason, Window: d.Window, Percent: d.Percent, Exhausted: d.Exhausted,
	}
	attrs := []slog.Attr{slog.String("window", d.Window), slog.Float64("percent", d.Percent)}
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
			k.emit(ctx, observability.EventQuotaExhausted, current, attrs...)
		}
	}

	return result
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
				entry.ExhaustedAt, entry.ExhaustedWindow = zeroTime, ""
			case r.Exhausted:
				if entry.ExhaustedAt.IsZero() {
					entry.ExhaustedAt, entry.ExhaustedWindow = now, r.Window
				}
			case r.Reason == strategy.ReasonUnder:
				entry.ExhaustedAt, entry.ExhaustedWindow = zeroTime, ""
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
}

// Tick is the timer's one run: rewrite badges about to expire, read the due
// accounts' usage, then swap the policy directories that are over. Each step
// runs even if an earlier one failed; their errors come back joined.
func (k *Keyring) Tick(ctx context.Context) (TickResult, error) {
	var result TickResult
	var errs []error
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

var zeroTime time.Time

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
