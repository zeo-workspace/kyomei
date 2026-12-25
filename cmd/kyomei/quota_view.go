package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
)

// barWidth is the cells a window's bar takes; 30 lines the bars of a
// "Fable:" label up with the 5h/7d ones inside 80 columns.
const barWidth = 30

// aheadPoints is how far use must run ahead of time before the view says
// so: a couple of points is noise from the endpoint's rounding.
const aheadPoints = 5

// printQuota is `kyomei quota`'s terminal view: one block per account, then
// the Claude Code processes running on a login kyomei does not deliver.
func (a *app) printQuota(accounts []accountView, active *int, sessions []platform.ClaudeSession, now time.Time, verbose bool) {
	running := map[string][]string{}
	for _, s := range sessions {
		dir := filepath.Clean(s.ConfigDir)
		if !slices.Contains(running[dir], s.WorkDir) {
			running[dir] = append(running[dir], s.WorkDir)
		}
	}
	delivered := map[string]bool{}
	for i, v := range accounts {
		if i > 0 {
			fmt.Fprintln(a.stdout)
		}
		a.printAccount(v, active != nil && *active == v.Number, running, now, verbose)
		for _, d := range v.Deliveries {
			delivered[filepath.Clean(d)] = true
		}
	}

	var outside []string
	for dir, work := range running {
		if !delivered[dir] {
			outside = append(outside, fmt.Sprintf("  ● %s  (%s)", a.tilde(strings.Join(work, ", ")), a.tilde(dir)))
		}
	}
	if len(outside) > 0 {
		slices.Sort(outside)
		fmt.Fprintln(a.stdout, "\nClaude Code running outside kyomei:")
		fmt.Fprintln(a.stdout, strings.Join(outside, "\n"))
	}
	fmt.Fprintln(a.stdout, "\n┃ marks where even use of the window would be now.")
}

func (a *app) printAccount(v accountView, active bool, running map[string][]string, now time.Time, verbose bool) {
	head := []string{fmt.Sprintf("  %d", v.Number)}
	if v.Alias != "" {
		head = append(head, v.Alias)
	}
	head = append(head, orDash(v.Email))
	var tags []string
	if active {
		tags = append(tags, "ACTIVE")
	}
	if label := planLabel(v.Plan); label != "" {
		tags = append(tags, label)
	}
	line := strings.Join(head, "  ")
	if len(tags) > 0 {
		line += "  · " + strings.Join(tags, " · ")
	}
	fmt.Fprintln(a.stdout, line)

	switch {
	case v.NeedsLogin:
		fmt.Fprintf(a.stdout, "     re-login needed — its refresh token was refused; run: kyomei add --email %s\n", orDash(v.Email))
	case v.PoolStatus == "exported":
		fmt.Fprintln(a.stdout, "     exported — it renews in the vault it was moved to, not here")
	case v.CopyBehind:
		fmt.Fprintln(a.stdout, "     renewed by a successor — usable again when its login arrives")
	case v.AccessOnly:
		fmt.Fprintln(a.stdout, "     access only — usable until its token expires, never renewed")
	}
	for _, line := range planLines(v.planStanding, strconv.Itoa(v.Number), now) {
		fmt.Fprintln(a.stdout, "     "+line)
	}

	a.printWindows(v.Usage, now)
	a.printFolders(v.Deliveries, running, verbose)
}

func (a *app) printWindows(u *usageView, now time.Time) {
	if u == nil {
		fmt.Fprintln(a.stdout, "     usage not read yet")

		return
	}
	for i, w := range u.Windows {
		branch := "├"
		if i == len(u.Windows)-1 {
			branch = "└"
		}
		expected := -1.0
		if w.PacePoints != nil {
			expected = w.Percent - *w.PacePoints
		}
		line := fmt.Sprintf("     %s %-7s %s %4.0f%%", branch, windowLabel(w.Name)+":", usageBar(w.Percent, expected, barWidth), w.Percent)
		if w.ResetsAt != nil {
			line += fmt.Sprintf("   resets %-12s  in %s", w.ResetsAt.Local().Format("Jan 2 15:04"), countdown(w.ResetsAt.Sub(now)))
		}
		if w.PacePoints != nil && *w.PacePoints >= aheadPoints && w.Percent < 100 {
			line += "  (ahead of pace)"
		}
		fmt.Fprintln(a.stdout, line)
	}

	if u.PausedAt != nil {
		fmt.Fprintln(a.stdout, "     PAUSED — Claude refuses its login (401), so no folder is moved to it; check the account, or run kyomei add")
	}
	if line := extraLine(u); line != "" {
		fmt.Fprintln(a.stdout, "     "+line)
	}

	var status []string
	if u.ReadAt != nil {
		status = append(status, "read "+countdown(now.Sub(*u.ReadAt))+" ago")
	}
	if u.LastError != "" {
		failed := "last read failed: " + u.LastError
		if u.LastErrorAt != nil {
			failed += " (" + countdown(now.Sub(*u.LastErrorAt)) + " ago)"
		}
		status = append(status, failed)
	}
	if u.NextReadAt != nil && u.NextReadAt.After(now) {
		status = append(status, "next read in "+countdown(u.NextReadAt.Sub(now)))
	}
	if len(status) > 0 {
		fmt.Fprintln(a.stdout, "     "+strings.Join(status, " · "))
	}
}

// extraLine says whether the account may bill past its plan; nothing when it
// is known not to, or was never read.
func extraLine(u *usageView) string {
	switch {
	case u.ReadAt == nil || u.ExtraUsage == string(quota.ExtraOff):
		return ""
	case u.ExtraUsage != string(quota.ExtraOn):
		return "extra usage: not reported — left out of the automatic swap"
	case u.Extra == nil:
		return "extra usage ON — left out of the automatic swap"
	case u.Extra.Unlimited:
		return fmt.Sprintf("extra usage ON, %.2f %s used, no limit — left out of the automatic swap", u.Extra.Used, u.Extra.Currency)
	default:
		return fmt.Sprintf("extra usage ON, %.2f of %.2f %s — left out of the automatic swap", u.Extra.Used, u.Extra.Limit, u.Extra.Currency)
	}
}

// printFolders lists the configuration directories kyomei delivers the
// account to, the ones with a Claude Code running first: a running one by the
// folder it works in, an idle one by folderLabel. verbose adds each
// configuration directory in full.
func (a *app) printFolders(deliveries []string, running map[string][]string, verbose bool) {
	if len(deliveries) == 0 {
		return
	}
	dirs := slices.Clone(deliveries)
	slices.SortFunc(dirs, func(x, y string) int {
		_, rx := running[filepath.Clean(x)]
		_, ry := running[filepath.Clean(y)]
		if rx != ry {
			if rx {
				return -1
			}

			return 1
		}

		return strings.Compare(x, y)
	})
	live := 0
	for _, d := range dirs {
		if _, ok := running[filepath.Clean(d)]; ok {
			live++
		}
	}
	fmt.Fprintf(a.stdout, "     %d folders, %d running\n", len(dirs), live)
	for _, d := range dirs {
		line := "       ○ " + folderLabel(d, a.home)
		if work, ok := running[filepath.Clean(d)]; ok {
			line = "       ● " + a.tilde(strings.Join(work, ", "))
		}
		if verbose {
			line += "  (" + a.tilde(d) + ")"
		}
		fmt.Fprintln(a.stdout, line)
	}
}

// folderLabel names an idle configuration directory briefly. A directory
// called "claude" sits inside the folder that names it -- the per-project
// layout Zeo gives every project (<name>-<hash>/claude) -- so the parent's
// name is the label; anything else is its path, home shortened to ~.
func folderLabel(dir, home string) string {
	dir = filepath.Clean(dir)
	if filepath.Base(dir) == "claude" {
		if parent := filepath.Base(filepath.Dir(dir)); parent != "/" && parent != "." {
			return parent
		}
	}

	return tildeIn(dir, home)
}

// tilde shortens the operator's home to ~ in a path (or a list of them).
func (a *app) tilde(path string) string { return tildeIn(path, a.home) }

func tildeIn(path, home string) string {
	if home == "" || home == "/" {
		return path
	}
	home = filepath.Clean(home)
	if path == home {
		return "~"
	}

	return strings.ReplaceAll(path, home+"/", "~/")
}

// windowLabel is a window's short name: 5h, 7d, or the model's.
func windowLabel(name string) string {
	switch name {
	case quota.FiveHour:
		return "5h"
	case "seven_day":
		return "7d"
	}

	return strings.TrimPrefix(strings.TrimPrefix(name, quota.ModelPrefix), "seven_day_")
}

// planLabel names an account's plan as Anthropic sells it. The tier
// (rateLimitTier) carries the multiplier the subscription type does not;
// an unknown tier is shown raw rather than guessed.
func planLabel(p *planView) string {
	if p == nil {
		return ""
	}
	switch {
	case strings.HasSuffix(p.Tier, "_max_20x"):
		return "Max 20x"
	case strings.HasSuffix(p.Tier, "_max_5x"):
		return "Max 5x"
	case p.Tier != "":
		return p.Tier
	case p.Subscription != "":
		return strings.ToUpper(p.Subscription[:1]) + p.Subscription[1:]
	}

	return ""
}

// usageBar draws percent over width cells: ━ used, ╸ a used half cell, ─
// free, and ┃ at expected -- where even use would stand now; a negative
// expected draws no marker.
func usageBar(percent, expected float64, width int) string {
	cells := make([]rune, width)
	filled := math.Max(0, math.Min(percent, 100)) / 100 * float64(width)
	full := int(filled)
	for i := range cells {
		switch {
		case i < full:
			cells[i] = '━'
		case i == full && filled-float64(full) >= 0.5:
			cells[i] = '╸'
		default:
			cells[i] = '─'
		}
	}
	if expected >= 0 {
		cells[min(width-1, int(math.Min(expected, 100)/100*float64(width)))] = '┃'
	}

	return string(cells)
}

// countdown is a duration in its two largest units, to the minute.
func countdown(d time.Duration) string {
	d = d.Round(time.Minute)
	if d < time.Minute {
		return "<1m"
	}
	days, hours, minutes := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}

	return fmt.Sprintf("%dm", minutes)
}
