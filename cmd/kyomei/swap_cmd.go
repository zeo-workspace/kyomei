package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// modelFlags collects repeated --model NAME=PERCENT.
type modelFlags map[string]float64

func (m modelFlags) String() string { return fmt.Sprint(map[string]float64(m)) }

func (m modelFlags) Set(v string) error {
	name, raw, ok := strings.Cut(v, "=")
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return fmt.Errorf("--model wants NAME=PERCENT, got %q", v)
	}
	percent, err := parsePercent(raw)
	if err != nil {
		return err
	}
	m[name] = percent

	return nil
}

func parsePercent(raw string) (float64, error) {
	percent, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(percent) || percent < 0 || percent > 100 {
		return 0, fmt.Errorf("a threshold is a percent from 0 to 100 (0 leaves the window unwatched), got %q", raw)
	}

	return percent, nil
}

type policyDirView struct {
	ConfigDir string          `json:"configDir"`
	Policy    strategy.Policy `json:"policy"`
	Account   int             `json:"account,omitempty"`
	// Slot is the account the folder holds as a reference: "t4" for a team
	// folder, "4" for an own one, "-" when kyomei delivers nothing there.
	Slot string `json:"slot"`
	// Notes say what keeps the policy from acting (policy_health.go).
	Notes           []string   `json:"notes,omitempty"`
	LastSwapAt      *time.Time `json:"lastSwapAt,omitempty"`
	LastSwapTo      int        `json:"lastSwapTo,omitempty"`
	ExhaustedAt     *time.Time `json:"exhaustedAt,omitempty"`
	ExhaustedWindow string     `json:"exhaustedWindow,omitempty"`
	// ExhaustedHeld is "extra-usage" when the accounts with room were left
	// out because they may bill past their plan.
	ExhaustedHeld string `json:"exhaustedHeld,omitempty"`
}

type policyListView struct {
	SchemaVersion int             `json:"schemaVersion"`
	Dirs          []policyDirView `json:"dirs"`
}

// policy sets, shows or clears the automatic swap policy of a config dir, or
// lists every policy with what the swap loop remembers of it.
func (a *app) policy(ctx context.Context, args []string) error {
	fs := newFlags("policy")
	dir := fs.String("config-dir", "", "the Claude Code configuration directory the policy is for")
	list := fs.Bool("list", false, "list every policy")
	off := fs.Bool("off", false, "remove the directory's policy: it stays on its account")
	fiveHour := fs.String("five-hour", "", "swap when the 5-hour window reaches this percent")
	weekly := fs.String("weekly", "", "swap when the weekly window reaches this percent")
	pool := fs.String("pool", "", "the accounts the directory may move to (REF,REF,...; \"all\" for every one)")
	allowExtra := fs.Bool("allow-extra-usage", false, "may also move to an account with paid extra usage on, or not known to be off")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	models := modelFlags{}
	fs.Var(models, "model", "swap when a model's weekly window reaches PERCENT (NAME=PERCENT, repeatable)")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	if *list {
		return a.listPolicies(*asJSON)
	}
	if *dir == "" {
		return usageError{"policy needs --config-dir DIR, or --list"}
	}
	if err := refuseZeoProjectRoot(*dir); err != nil {
		return err
	}
	if *off {
		return a.keyring.ClearPolicy(ctx, *dir)
	}

	extraSet := false
	fs.Visit(func(f *flag.Flag) { extraSet = extraSet || f.Name == "allow-extra-usage" })
	setting := *fiveHour != "" || *weekly != "" || *pool != "" || len(models) > 0
	if !setting && !extraSet {
		return a.listPolicies(*asJSON, *dir)
	}
	if err := a.refusePolicyOnFollower(*dir); err != nil {
		return err
	}
	if !setting {
		return a.allowExtraUsage(ctx, *dir, *allowExtra)
	}
	p := strategy.Policy{Models: map[string]float64(models), AllowExtraUsage: *allowExtra}
	if !extraSet {
		// A caller that sets thresholds and does not know the flag (Zeo) must
		// not take back what the operator allowed.
		var err error
		if p.AllowExtraUsage, err = a.extraUsageAllowed(*dir); err != nil {
			return err
		}
	}
	if len(p.Models) == 0 {
		p.Models = nil
	}
	var err error
	if *fiveHour != "" {
		if p.FiveHour, err = parsePercent(*fiveHour); err != nil {
			return usageError{err.Error()}
		}
	}
	if *weekly != "" {
		if p.Weekly, err = parsePercent(*weekly); err != nil {
			return usageError{err.Error()}
		}
	}
	// A team folder moves among the team's accounts, by the coordinator's
	// readings (team_swap.go); a local one among the vault's.
	if isTeam, team := a.teamFolder(*dir); isTeam {
		var mixed bool
		if p.Pool, mixed, err = teamPool(*pool, team); err != nil {
			return err
		}
		target, err := a.pullTarget(*dir)
		if err != nil {
			return err
		}
		if err := a.setMixed(ctx, target.ConfigDir, mixed); err != nil {
			return err
		}
		switch {
		case mixed:
			fmt.Fprintln(a.stderr, "kyomei: this folder may now move to one of your own accounts when the team's are full: that spends your own quota to cover the team's. Your own accounts' usage is read by `kyomei tick` (kyomei-redeliver.timer); one with no recent reading is never chosen")
		case len(team) < 2:
			fmt.Fprintln(a.stderr, "kyomei: this member receives one team account: there is nothing to swap to until the operator assigns another")
		}

		return a.keyring.SetPolicy(ctx, target.ConfigDir, p)
	}
	if strings.Contains(*pool, "team") || strings.Contains(*pool, "own") {
		return fmt.Errorf("%s is not a team folder; `kyomei pull --config-dir` makes it one", *dir)
	}
	if p.Pool, err = a.resolvePool(*pool); err != nil {
		return err
	}

	return a.keyring.SetPolicy(ctx, *dir, p)
}

// allowExtraUsage changes that one choice of dir's policy.
func (a *app) allowExtraUsage(ctx context.Context, dir string, allow bool) error {
	configDir, err := a.configDir(dir)
	if err != nil {
		return err
	}

	return a.keyring.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		entry, ok := f.Dirs[configDir]
		if !ok {
			return usageError{"--allow-extra-usage needs a policy: give a threshold too (--five-hour, --weekly or --model)"}
		}
		entry.Policy.AllowExtraUsage = allow
		f.Dirs[configDir] = entry

		return nil
	})
}

func (a *app) extraUsageAllowed(dir string) (bool, error) {
	configDir, err := a.configDir(dir)
	if err != nil {
		return false, err
	}
	file, err := a.keyring.Policies.Read()
	if err != nil {
		return false, err
	}

	return file.Dirs[configDir].Policy.AllowExtraUsage, nil
}

// resolvePool turns REF,REF into account numbers; "" and "all" are every
// account (an empty pool).
func (a *app) resolvePool(raw string) ([]int, error) {
	if raw == "" || raw == "all" {
		return nil, nil
	}
	state, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	var numbers []int
	for _, ref := range strings.Split(raw, ",") {
		account, err := state.Resolve(strings.TrimSpace(ref))
		if err != nil {
			return nil, usageError{fmt.Sprintf("--pool: %v", err)}
		}
		if !slices.Contains(numbers, account.Number) {
			numbers = append(numbers, account.Number)
		}
	}

	return numbers, nil
}

func (a *app) listPolicies(asJSON bool, only ...string) error {
	h, err := a.readPolicyHealth()
	if err != nil {
		return err
	}
	deliveredTo := map[string]int{}
	for _, d := range h.state.Deliveries {
		deliveredTo[d.ConfigDir] = d.Account
	}
	view := policyListView{SchemaVersion: schemaVersion, Dirs: []policyDirView{}}
	for dir, entry := range h.policies.Dirs {
		if len(only) > 0 && !slices.Contains(only, dir) {
			continue
		}
		view.Dirs = append(view.Dirs, policyDirView{
			ConfigDir: dir, Policy: entry.Policy, Account: deliveredTo[dir],
			Slot: h.slot(dir), Notes: h.notes(dir, entry.Policy),
			LastSwapAt: timePtr(entry.LastSwapAt), LastSwapTo: entry.LastSwapTo,
			ExhaustedAt: timePtr(entry.ExhaustedAt), ExhaustedWindow: entry.ExhaustedWindow, ExhaustedHeld: entry.ExhaustedHeld,
		})
	}
	slices.SortFunc(view.Dirs, func(x, y policyDirView) int { return strings.Compare(x.ConfigDir, y.ConfigDir) })

	if asJSON {
		return writeJSON(a.stdout, view)
	}
	if len(view.Dirs) == 0 {
		return errNothingToDo
	}
	for _, d := range view.Dirs {
		line := fmt.Sprintf("%s\t%s\t%s", d.ConfigDir, d.Slot, policyLine(d))
		if len(d.Notes) > 0 {
			line += "\t(" + strings.Join(d.Notes, "; ") + ")"
		}
		fmt.Fprintln(a.stdout, line)
	}

	return nil
}

func policyLine(d policyDirView) string {
	var parts []string
	if d.Policy.FiveHour > 0 {
		parts = append(parts, fmt.Sprintf("5h %.0f%%", d.Policy.FiveHour))
	}
	if d.Policy.Weekly > 0 {
		parts = append(parts, fmt.Sprintf("7d %.0f%%", d.Policy.Weekly))
	}
	models := make([]string, 0, len(d.Policy.Models))
	for name, percent := range d.Policy.Models {
		models = append(models, fmt.Sprintf("%s %.0f%%", name, percent))
	}
	slices.Sort(models)
	parts = append(parts, models...)
	if len(d.Policy.Pool) > 0 {
		parts = append(parts, fmt.Sprintf("pool %v", d.Policy.Pool))
	}
	if d.Policy.AllowExtraUsage {
		parts = append(parts, "extra usage allowed")
	}
	if d.ExhaustedAt != nil {
		exhausted := "EXHAUSTED (" + d.ExhaustedWindow + ")"
		if d.ExhaustedHeld == strategy.HeldExtraUsage {
			exhausted += ": the accounts with room have paid extra usage on, or not known to be off (--allow-extra-usage lets it move there)"
		}
		parts = append(parts, exhausted)
	}

	return strings.Join(parts, " · ")
}

// tick is the timer's run: redeliver, read the due accounts, swap.
func (a *app) tick(ctx context.Context, args []string) error {
	fs := newFlags("tick")
	asJSON := fs.Bool("json", false, "print what the run did as JSON")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	result, err := a.keyring.Tick(ctx)
	a.followHostSwap(ctx, result.Swaps)
	a.endHolds(ctx)
	a.noticeExpiringLogins(ctx)
	a.noticePausedAccounts(ctx)
	a.backupAfterTick(ctx)
	if *asJSON {
		if werr := writeJSON(a.stdout, result); werr != nil {
			return werr
		}
	}
	if err != nil {
		return err
	}
	read := 0
	for _, p := range result.Polled {
		if p.Read {
			read++
		}
	}
	swapped := 0
	for _, s := range result.Swaps {
		if s.Swapped {
			swapped++
		}
	}
	if result.Redelivered == 0 && read == 0 && swapped == 0 {
		return errNothingToDo
	}
	if !*asJSON {
		fmt.Fprintf(a.stdout, "redelivered %d · read %d · swapped %d\n", result.Redelivered, read, swapped)
	}

	return nil
}

// followHostSwap moves the folders following the active account when an
// automatic swap moved the host. The host's account is the active one, so its
// followers go with it, as they do after a `switch`
// (docs/ACTIVE-AUTO-SWAP-PROPOSAL.md C1). In 0.9.0 the swap moved the host
// alone, and the followers stayed on the account that had filled.
func (a *app) followHostSwap(ctx context.Context, swaps []coordinator.SwapResult) {
	host, err := a.pullTarget("")
	if err != nil {
		return
	}
	for _, s := range swaps {
		if s.Swapped && s.ConfigDir == host.ConfigDir {
			a.redeliverFollowers(ctx)

			return
		}
	}
}
