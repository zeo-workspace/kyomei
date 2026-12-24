package main

// resets_cmd.go: `kyomei resets` shows the accounts' banked usage-limit
// resets, and `kyomei resets use` spends one. Only a person typing the second
// spends anything: no timer, policy or daemon leads there.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

type resetGrantView struct {
	ID          string             `json:"id"`
	Label       string             `json:"label,omitempty"`
	Left        int                `json:"left"`
	Total       int                `json:"total"`
	StartsAt    *time.Time         `json:"startsAt,omitempty"`
	EndsAt      *time.Time         `json:"endsAt,omitempty"`
	Clears      []string           `json:"clears"`
	PercentUsed map[string]float64 `json:"percentUsed,omitempty"`
	UsableNow   bool               `json:"usableNow"`
	// Next marks the grant Anthropic puts first; it may refuse another.
	Next bool `json:"next,omitempty"`
	// WhyNot is a code of quota's fixed vocabulary, Detail the same for a
	// person; both absent when it can be used.
	WhyNot string `json:"whyNot,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type pendingResetView struct {
	Grant  string    `json:"grant"`
	SentAt time.Time `json:"sentAt"`
}

type accountResetsView struct {
	Number           int               `json:"number"`
	Alias            string            `json:"alias,omitempty"`
	Email            string            `json:"email,omitempty"`
	Ineligible       bool              `json:"ineligible,omitempty"`
	IneligibleReason string            `json:"ineligibleReason,omitempty"`
	AtLimit          bool              `json:"atLimit"`
	CooldownUntil    *time.Time        `json:"cooldownUntil,omitempty"`
	Grants           []resetGrantView  `json:"grants"`
	Pending          *pendingResetView `json:"pending,omitempty"`
	// Skipped and Error say why there is no list, as in `quota --json`.
	Skipped string `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
}

type resetSpentView struct {
	SchemaVersion int    `json:"schemaVersion"`
	Account       int    `json:"account"`
	Grant         string `json:"grant"`
	Outcome       string `json:"outcome"`
	Reason        string `json:"reason,omitempty"`
	// Definite is false while it is not known whether a reset was used.
	Definite      bool       `json:"definite"`
	Sent          bool       `json:"sent"`
	Resent        bool       `json:"resent"`
	RequestedAt   time.Time  `json:"requestedAt"`
	Cleared       []string   `json:"cleared,omitempty"`
	Left          *int       `json:"left,omitempty"`
	CooldownUntil *time.Time `json:"cooldownUntil,omitempty"`
}

// resets is `kyomei resets [REF] [--json]` and `kyomei resets use ...`.
func (a *app) resets(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	if ref == "use" {
		return a.useReset(ctx, rest)
	}
	fs := newFlags("resets")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, rest, 0); err != nil {
		return err
	}
	listed, err := a.keyring.ListResets(ctx, ref)
	if err != nil {
		return err
	}

	views, now := make([]accountResetsView, 0, len(listed)), a.now()
	banked, unread, asked := false, false, false
	for _, one := range listed {
		view := describeResets(one, now)
		views = append(views, view)
		asked = asked || view.Skipped == ""
		banked = banked || len(view.Grants) > 0 || view.Pending != nil
		unread = unread || view.Error != "" || view.Skipped == "token" || view.Skipped == "backing-off"
	}
	if *asJSON {
		if err := writeJSON(a.stdout, struct {
			SchemaVersion int                 `json:"schemaVersion"`
			Accounts      []accountResetsView `json:"accounts"`
		}{schemaVersion, views}); err != nil {
			return err
		}
	} else {
		a.printResets(views)
	}
	switch {
	case banked:
		return nil
	case unread:
		return errors.New("no banked limit reset found, and not every account could be read")
	case asked:
		fmt.Fprintln(a.stderr, "kyomei:", noneOffered)
	case len(views) == 0:
		fmt.Fprintln(a.stderr, "kyomei: no accounts yet; add one with `kyomei add`")
	}

	return errNothingToDo
}

// noneOffered is what finding no reset may mean: see quota's reset_client.go.
const noneOffered = "Anthropic listed no banked limit reset to kyomei. It is reported to list them only to Claude Code " +
	"itself, so this is no proof that there is none: /limit-reset, in Claude Code on the account, says for sure"

// describeResets is one account's view: the grants that still hold a reset.
func describeResets(one coordinator.AccountResets, now time.Time) accountResetsView {
	view := accountResetsView{
		Number: one.Account.Number, Alias: one.Account.Alias, Email: one.Account.Email,
		Ineligible: one.Status.Ineligible, IneligibleReason: one.Status.IneligibleReason, AtLimit: one.Status.AtLimit,
		Grants: []resetGrantView{}, Skipped: one.Skipped, Error: one.Error,
	}
	if now.Before(one.Status.CooldownUntil) {
		view.CooldownUntil = timePtr(one.Status.CooldownUntil)
	}
	if one.Pending != nil {
		view.Pending = &pendingResetView{Grant: one.Pending.GrantID, SentAt: one.Pending.SentAt}
	}
	for _, g := range one.Status.Grants {
		if g.Left <= 0 {
			continue
		}
		clears := g.Clears
		if clears == nil {
			clears = []string{}
		}
		why := one.Status.WhyNot(g, now)
		view.Grants = append(view.Grants, resetGrantView{
			Next: g.ID == one.Status.Next, ID: g.ID, Label: g.Label, Left: g.Left, Total: g.Total, StartsAt: timePtr(g.StartsAt), EndsAt: timePtr(g.EndsAt),
			Clears: clears, PercentUsed: g.PercentUsed, UsableNow: why == "", WhyNot: why, Detail: one.Status.Explain(g, now),
		})
	}

	return view
}

func (a *app) printResets(views []accountResetsView) {
	for _, v := range views {
		for _, g := range v.Grants {
			until, state := "-", "usable now"
			if g.EndsAt != nil {
				until = "until " + g.EndsAt.Local().Format(holdTimeLayout)
			}
			if !g.UsableNow {
				state = g.Detail
			}
			if g.Next && len(v.Grants) > 1 {
				state += " (Anthropic's next)"
			}
			fmt.Fprintf(a.stdout, "%d\t%s\t%s\t%s\t%s\t%d left\t%s\t%s\t%s\n",
				v.Number, orDash(v.Alias), orDash(v.Email), g.ID, orDash(g.Label), g.Left, until, orDash(resetWindows(g.Clears)), state)
		}
		switch {
		case v.Skipped != "":
			fmt.Fprintf(a.stderr, "kyomei: account %d was not asked: %s\n", v.Number, v.Skipped)
		case v.Error != "":
			fmt.Fprintf(a.stderr, "kyomei: account %d: its limit resets could not be read: %s\n", v.Number, v.Error)
		case v.Ineligible:
			fmt.Fprintf(a.stderr, "kyomei: account %d is not eligible for limit resets (%s)\n", v.Number, orDash(v.IneligibleReason))
		}
		if v.Pending != nil {
			fmt.Fprintf(a.stderr, "kyomei: account %d: it is not known whether the request of %s used %s; `kyomei resets use %d` settles it\n",
				v.Number, v.Pending.SentAt.Local().Format(holdTimeLayout), v.Pending.Grant, v.Number)
		}
	}
}

// useReset is `kyomei resets use REF [GRANT] [--yes] [--json]`.
func (a *app) useReset(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	grant, rest := splitRef(rest)
	fs := newFlags("resets use")
	yes := fs.Bool("yes", false, "do not ask")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{"resets use needs REF"}
	}
	confirm := func(coordinator.ResetPlan) error { return nil }
	if !*yes {
		// Before anything is asked of the server: without somebody to ask,
		// there is nothing to do with its answer.
		terminal, err := a.terminal()
		if err != nil {
			return fmt.Errorf("no terminal to ask on; --yes uses a reset without asking: %w", err)
		}
		defer func() { _ = terminal.Close() }()
		confirm = func(plan coordinator.ResetPlan) error { return askYes(ctx, terminal, resetQuestion(plan)) }
	}

	spent, err := a.keyring.SpendReset(ctx, ref, grant, confirm)
	switch {
	case errors.Is(err, coordinator.ErrNoResets):
		fmt.Fprintln(a.stderr, "kyomei:", noneOffered)

		return errNothingToDo
	case errors.Is(err, errDeclined):
		fmt.Fprintln(a.stderr, "kyomei:", err)

		return errNothingToDo
	case err != nil:
		return err
	}
	if *asJSON {
		if err := writeJSON(a.stdout, resetSpentView{
			SchemaVersion: schemaVersion, Account: spent.Account, Grant: spent.GrantID, Outcome: string(spent.Outcome), Reason: spent.Reason,
			Definite: spent.Definite, Sent: spent.Sent, Resent: spent.Resent, RequestedAt: spent.SentAt,
			Cleared: spent.Cleared, Left: spent.Left, CooldownUntil: timePtr(spent.CooldownUntil),
		}); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(a.stdout, "%d\t%s\t%s\n", spent.Account, spent.GrantID, spent.Outcome)
	}

	return a.reportReset(spent)
}

// reportReset says what came of a use, and answers its exit code: 0 a reset
// was used, 2 it had been used before, 3 refused, 1 not known.
func (a *app) reportReset(spent coordinator.ResetSpent) error {
	if spent.Record != nil {
		fmt.Fprintf(a.stderr, "kyomei: the request is settled, but %s still lists it: %v\n", a.paths.ResetsFile, spent.Record)
	}
	if spent.Usage != nil && (spent.Usage.Error != "" || spent.Usage.Skipped != "") {
		fmt.Fprintf(a.stderr, "kyomei: account %d's usage could not be read again (%s): until the next read, the automatic swap sees the old one\n",
			spent.Account, spent.Usage.Error+spent.Usage.Skipped)
	}
	hint := ""
	if spent.Reason == "http-401" {
		hint = fmt.Sprintf("; the account's token was refused: `kyomei renew %d` gets a new one", spent.Account)
	}
	switch {
	case !spent.Definite:
		return fmt.Errorf("it is not known whether a limit reset of account %d was used (%s)%s\n"+
			"  the request for %s is kept: `kyomei resets use %d` sends the same one again, which should not use a second reset\n"+
			"  `kyomei quota --refresh --all` shows whether the windows emptied; to give up on the request, remove %s",
			spent.Account, orDash(spent.Reason), hint, spent.GrantID, spent.Account, a.paths.ResetsFile)
	case spent.Outcome == quota.OutcomeReset:
		fmt.Fprintf(a.stderr, "kyomei: used %s on account %d%s\n", spent.GrantID, spent.Account, resetEffect(spent))

		return nil
	case spent.Outcome == quota.OutcomeAlreadyUsed:
		text := "that reset had already been used; nothing more was"
		if !spent.Sent {
			text = "a reset of it was already used since the request of " + spent.SentAt.Local().Format(holdTimeLayout) +
				", by that request or elsewhere: it now holds fewer; nothing was sent"
		}
		fmt.Fprintf(a.stderr, "kyomei: %s on account %d: %s\n", spent.GrantID, spent.Account, text)

		return errNothingToDo
	}
	text := map[quota.ResetOutcome]string{
		quota.OutcomeNotLimited: "the account is not at a limit it covers",
		quota.OutcomeCooldown:   "the account's resets are cooling down",
		quota.OutcomeIneligible: "the account is not eligible",
	}[spent.Outcome]
	if text == "" {
		text = "Anthropic answered " + string(spent.Outcome)
	}
	if spent.Reason != "" {
		text += " (" + spent.Reason + ")"
	}
	if !spent.CooldownUntil.IsZero() {
		text += ", until " + spent.CooldownUntil.Local().Format(holdTimeLayout)
	}
	used := "nothing was used"
	if spent.Resent {
		used = "nothing was used this time, and the first request was never confirmed: `kyomei resets` shows what is left"
	}

	return fmt.Errorf("%w: %s on account %d: %s; %s%s", coordinator.ErrResetRefused, spent.GrantID, spent.Account, text, used, hint)
}

// resetEffect is what the server said the reset did.
func resetEffect(spent coordinator.ResetSpent) string {
	text := ""
	if len(spent.Cleared) > 0 {
		text = ": " + resetWindows(spent.Cleared) + " start over"
	}
	if spent.Left != nil {
		text += fmt.Sprintf(", %d left on it", *spent.Left)
	}

	return text
}

// resetQuestion is what the operator says yes to.
func resetQuestion(plan coordinator.ResetPlan) string {
	name := accountName(plan.Account)
	if p := plan.Pending; p != nil {
		now := "it is not listed any more"
		if plan.Listed {
			now = fmt.Sprintf("%d now", plan.Grant.Left)
		}

		return fmt.Sprintf("%s: it is not known whether the request of %s used the limit reset %s (%d left then, %s).\n"+
			"Send the same request again? It cannot be undone. [y/N] ", name, p.SentAt.Local().Format(holdTimeLayout), p.GrantID, p.Left, now)
	}
	label, clears := "", resetWindows(plan.Grant.Clears)
	if plan.Grant.Label != "" {
		label = fmt.Sprintf(" (%q)", plan.Grant.Label)
	}
	if clears == "" {
		clears = "no window that Anthropic names"
	}
	warning := ""
	if !plan.Status.AtLimit {
		warning = "\nThe account is not at a limit now"
		if window, left, ok := mostRoom(plan.Grant); ok {
			warning += fmt.Sprintf(": its %s window still has %.0f%% left", resetWindows([]string{window}), left)
		}
		warning += "."
	}

	return fmt.Sprintf("Use the banked limit reset %s%s of %s? It empties %s now, leaves %d on it, and cannot be undone.%s [y/N] ",
		plan.Grant.ID, label, name, clears, plan.Grant.Left-1, warning)
}

func accountName(account vault.Account) string {
	name := "account " + strconv.Itoa(account.Number)
	if known := strings.Trim(account.Alias+", "+account.Email, ", "); known != "" {
		name += " (" + known + ")"
	}

	return name
}

// mostRoom is the window g empties that has the most left: what using it now
// throws away.
func mostRoom(g quota.ResetGrant) (string, float64, bool) {
	name, left, found := "", 0.0, false
	for _, window := range g.Clears {
		used, known := g.PercentUsed[window]
		if room := 100 - used; known && (!found || room > left) {
			name, left, found = window, room, true
		}
	}

	return name, left, found
}

// resetWindows names the windows a reset empties the way `kyomei quota` does.
// The key of Fable's weekly window appears in no usage reading, which calls it
// by the model's name.
func resetWindows(names []string) string {
	labels := make([]string, 0, len(names))
	for _, name := range names {
		if name == "seven_day_overage_included" {
			labels = append(labels, "Fable")

			continue
		}
		labels = append(labels, windowLabel(name))
	}

	return strings.Join(labels, ", ")
}

// errDeclined is an operator who did not say yes.
var errDeclined = errors.New("nothing was sent")

// openTerminal is the terminal kyomei runs on, whatever its stdin and stdout
// are redirected to.
func openTerminal() (io.ReadWriteCloser, error) { return os.OpenFile("/dev/tty", os.O_RDWR, 0) }

// askYes shows question and answers nil only to a yes. An interruption ends
// the wait: the read itself does not see it.
func askYes(ctx context.Context, terminal io.ReadWriter, question string) error {
	if _, err := io.WriteString(terminal, question); err != nil {
		return fmt.Errorf("asking on the terminal: %w", err)
	}
	typed := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(terminal).ReadString('\n')
		typed <- line
	}()
	select {
	case <-ctx.Done():
		return errDeclined
	case line := <-typed:
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return nil
		}

		return errDeclined
	}
}
