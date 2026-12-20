package main

// policy_health.go: what keeps a swap policy from doing what its owner
// thinks (0.9.2). Measured on the first team member's machine on 2026-12-17:
// a folder following the active account also had a policy of its own, so the
// policy swapped it and the binding put it back (twice in an hour); the host
// had none, so the active account never moved; ten policies sat on folders no
// account was delivered to, their pools naming accounts removed days before;
// and `policy --list` said "account 0" for every team folder.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// hostConfigDir is the host's own Claude Code folder, "" when there is none.
func (a *app) hostConfigDir() string {
	host, err := platform.ResolveTarget("", a.getenv, a.home)
	if err != nil {
		return ""
	}

	return host.ConfigDir
}

// followers are the folders bound to follow the active account. The host
// cannot be one (refuseHostConfig): it *is* the active account. An unreadable
// placement file names none -- `kyomei list` reports it.
func (a *app) followers() map[string]bool {
	out := map[string]bool{}
	placement, err := a.placement().Read()
	if err != nil {
		return out
	}
	host := a.hostConfigDir()
	for dir, b := range placement.Bindings {
		if b.Ref == strategy.RefActive && dir != host {
			out[dir] = true
		}
	}

	return out
}

// refusePolicyOnFollower: a folder following the active account changes
// account when the active one does (followHostSwap). A policy of its own
// would move it away, and the next redelivery would move it back.
func (a *app) refusePolicyOnFollower(dir string) error {
	configDir, err := a.configDir(dir)
	if err != nil || !a.followers()[configDir] {
		return nil //nolint:nilerr // an unresolvable folder is the policy's own error to report
	}
	host := a.hostConfigDir()

	return fmt.Errorf("%s follows the active account, so it changes account when the active one does; "+
		"set the policy on the active account's folder: kyomei policy --config-dir %s ... "+
		"(or give this folder an account of its own first: kyomei bind --config-dir %s REF)", configDir, host, configDir)
}

// dropFollowerPolicy removes the policy of a folder just bound to follow the
// active account, and says so.
func (a *app) dropFollowerPolicy(ctx context.Context, configDir string) error {
	if a.keyring.Policies == nil {
		return nil
	}
	file, err := a.keyring.Policies.Read()
	if err != nil {
		return err
	}
	if _, ok := file.Dirs[configDir]; !ok {
		return nil
	}
	if err := a.keyring.ClearPolicy(ctx, configDir); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "kyomei: dropped %s's own swap policy: it now changes account with the active one (kyomei policy --config-dir %s sets when that swaps)\n", configDir, a.hostConfigDir())

	return nil
}

// policyHealth is what `policy --list` and `status` know about the policies.
type policyHealth struct {
	policies  *strategy.PolicyFile
	state     *vault.State
	member    memberState
	joined    bool
	followers map[string]bool
	host      string
	held      map[string]time.Time
}

func (a *app) readPolicyHealth() (*policyHealth, error) {
	h := &policyHealth{policies: &strategy.PolicyFile{}, followers: a.followers(), host: a.hostConfigDir(), held: a.heldFolders()}
	if a.keyring.Policies != nil {
		file, err := a.keyring.Policies.Read()
		if err != nil {
			return nil, err
		}
		h.policies = file
	}
	state, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	h.state = state
	if h.member, h.joined, err = a.readMemberFile(); err != nil {
		return nil, err
	}

	return h, nil
}

// slot is the account dir holds as a reference: "t4" for a team folder,
// "4" for an own delivery, "-" when kyomei delivers nothing there.
func (h *policyHealth) slot(dir string) string {
	if own := h.member.Mixed[dir]; own != 0 {
		return strconv.Itoa(own)
	}
	if team, ok := h.member.Folders[dir]; ok {
		return "t" + strconv.Itoa(team)
	}
	for _, d := range h.state.Deliveries {
		if d.ConfigDir == dir {
			return strconv.Itoa(d.Account)
		}
	}

	return "-"
}

// gonePool is the pool entries that name no account this folder could take.
func (h *policyHealth) gonePool(dir string, pool []int) []int {
	_, team := h.member.Folders[dir]
	var gone []int
	for _, n := range pool {
		var known bool
		if team {
			known = slices.ContainsFunc(h.member.Team, func(t teamAccount) bool { return t.Number == n })
		} else {
			known = slices.ContainsFunc(h.state.Accounts, func(acct vault.Account) bool { return acct.Number == n })
		}
		if !known {
			gone = append(gone, n)
		}
	}

	return gone
}

// notes are a policy's problems, short, for `policy --list`.
func (h *policyHealth) notes(dir string, p strategy.Policy) []string {
	var out []string
	if h.followers[dir] {
		out = append(out, "ignored: follows the active account")
	}
	if until, held := h.held[dir]; held {
		out = append(out, "on hold until "+until.Local().Format(holdTimeLayout))
	}
	if h.slot(dir) == "-" {
		out = append(out, "does nothing: no account is delivered here")
	}
	if gone := h.gonePool(dir, p.Pool); len(gone) > 0 {
		out = append(out, "pool names gone accounts "+joinInts(gone))
	}

	return out
}

// notices are what `status` says beside the folders: not failures (it does
// not exit 1 for them), each with the command that settles it.
func (a *app) policyNotices(h *policyHealth) []string {
	var out []string
	if _, team := h.member.Folders[h.host]; team && h.host != "" {
		if _, ok := h.policies.Dirs[h.host]; !ok {
			out = append(out, fmt.Sprintf("the active account (%s) never swaps: %s has no policy, so it and every folder following it stay on %s when it is full -- kyomei policy --config-dir %s --five-hour 90 --weekly 90",
				h.slot(h.host), h.host, h.slot(h.host), h.host))
		}
	}
	dirs := make([]string, 0, len(h.policies.Dirs))
	for dir := range h.policies.Dirs {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		switch {
		case h.followers[dir]:
			out = append(out, fmt.Sprintf("%s follows the active account, so its own policy is ignored -- kyomei policy --config-dir %s --off", dir, dir))
		case h.slot(dir) == "-":
			out = append(out, fmt.Sprintf("%s does nothing: kyomei delivers no account there -- to have it follow the active account: kyomei bind --config-dir %s --active, then kyomei deliver --config-dir %s; or drop it: kyomei policy --config-dir %s --off",
				dir, dir, dir, dir))
		}
		if gone := h.gonePool(dir, h.policies.Dirs[dir].Policy.Pool); len(gone) > 0 && !h.followers[dir] {
			out = append(out, fmt.Sprintf("the pool of %s names accounts that are gone (%s) -- kyomei policy --config-dir %s --pool all", dir, joinInts(gone), dir))
		}
	}
	out = append(out, a.orphanBindingNotices(h)...)

	return out
}

// orphanBindingNotices: a folder bound to an account that is gone keeps
// whatever it last held, and nothing renews or swaps it.
func (a *app) orphanBindingNotices(h *policyHealth) []string {
	placement, err := a.placement().Read()
	if err != nil {
		return nil
	}
	all := a.accounts(h.state)
	dirs := make([]string, 0, len(placement.Bindings))
	for dir := range placement.Bindings {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	var out []string
	for _, dir := range dirs {
		b := placement.Bindings[dir]
		if !isAccountBinding(b) {
			continue
		}
		if _, ok := find(all, b); ok {
			continue
		}
		out = append(out, fmt.Sprintf("%s is bound to account %s, which is gone -- kyomei bind --config-dir %s --active (or another account)", dir, b.Ref, dir))
	}

	return out
}

func joinInts(numbers []int) string {
	parts := make([]string, len(numbers))
	for i, n := range numbers {
		parts[i] = strconv.Itoa(n)
	}

	return strings.Join(parts, ",")
}
