package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/sensor"
)

// What a watch tells the coordinator (mesh.Report): how many Claude Code
// sessions run on each team account here, always, and the daily token totals,
// when this machine turned them on. Nothing about it may cost a member its
// badge: every failure waits for the next pass.
const (
	reportEvery = time.Minute
	countEvery  = 5 * time.Minute
	// An older coordinator does not know the request. It is asked again when
	// it restarts -- its epoch moves -- or after this long.
	reportRetryUnserved = 6 * time.Hour
	reportTimeout       = 10 * time.Second
	// maxReportsPerPass bounds what a watch sends at once after a restart,
	// under the pace a coordinator takes them at.
	maxReportsPerPass = 5
)

// memberReports is what a watch remembers between passes.
type memberReports struct {
	next, nextCount time.Time
	// unserved is the epoch of a coordinator that did not know the request.
	unserved uint64
	// sent is each day as the coordinator last took it. It starts empty: a
	// restarted watch sends every day again, which changes nothing.
	sent map[string]string
	// failing keeps a coordinator that is down to one line in the journal.
	failing bool
}

func (a *app) reportPass(ctx context.Context, client *mesh.Client, state *memberState, r *memberReports) {
	a.noteHoldings(ctx)
	usage, _ := a.countedUsage(ctx)
	counting, now := usage.EnabledFor(state.MemberID), a.now()
	if counting && !now.Before(r.nextCount) && a.countUsage(ctx) {
		r.nextCount = now.Add(countEvery)
	}
	if now.Before(r.next) && (r.unserved == 0 || r.unserved == state.HighestEpoch) {
		return
	}
	r.next, r.unserved = now.Add(reportEvery), 0

	sessions, err := a.teamSessions()
	if err != nil {
		a.log.WarnContext(ctx, "reporting to the coordinator", slog.String("error", err.Error()))

		return
	}
	reports := []mesh.Report{{Sessions: sessions}}
	if counting {
		rows, err := a.counter().Totals()
		if err != nil {
			a.log.WarnContext(ctx, "reporting usage to the coordinator", slog.String("error", err.Error()))
		}
		reports = usageReports(sessions, teamDays(rows, state.MemberID), r.sent)
	}
	for _, report := range reports[:min(len(reports), maxReportsPerPass)] {
		if err := a.sendReport(ctx, client, report); err != nil {
			a.reportFailed(ctx, err, state.HighestEpoch, r)

			return
		}
		r.took(report)
	}
	r.failing = false
}

func (a *app) sendReport(ctx context.Context, client *mesh.Client, report mesh.Report) error {
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	_, err := client.Report(ctx, report)

	return err
}

func (a *app) reportFailed(ctx context.Context, err error, epoch uint64, r *memberReports) {
	level := slog.LevelDebug
	if errors.Is(err, mesh.ErrNotServed) {
		r.next, r.unserved = a.now().Add(reportRetryUnserved), epoch
	} else if !r.failing && ctx.Err() == nil {
		level, r.failing = slog.LevelWarn, true
	}
	a.log.Log(ctx, level, "the coordinator did not take this machine's report", slog.String("error", err.Error()))
}

// took remembers the days of a report the coordinator accepted.
func (r *memberReports) took(report mesh.Report) {
	if report.Usage == nil {
		return
	}
	if r.sent == nil {
		r.sent = map[string]string{}
	}
	for _, d := range report.Usage.Days {
		r.sent[d.Day] = dayText(d)
	}
}

func dayText(d mesh.UsageDay) string {
	raw, _ := json.Marshal(d.Models)

	return string(raw)
}

// teamSessions counts the Claude Code sessions running in each team folder,
// by the team's account it holds.
func (a *app) teamSessions() (map[int]int, error) {
	member, _, err := a.readMemberFile()
	if err != nil {
		return nil, err
	}
	sessions := map[int]int{}
	for _, s := range a.sessions() {
		dir := filepath.Clean(s.ConfigDir)
		// A mixed folder on an account of the member's own is theirs alone.
		if account := member.Folders[dir]; account > 0 && member.Mixed[dir] == 0 {
			sessions[account] = min(sessions[account]+1, mesh.MaxReportSessions)
		}
	}

	return sessions, nil
}

// teamDays are the counted days of one membership, the latest first, each
// within the bounds of a report. This machine's own accounts are left out.
func teamDays(rows []sensor.UsageTotal, memberID string) []mesh.UsageDay {
	byDay := map[string][]mesh.ModelUsage{}
	for _, row := range rows {
		if account, member, ok := sensor.ReadHolder(row.Holder); ok && member != "" && member == memberID {
			byDay[row.Day] = append(byDay[row.Day], mesh.ModelUsage{Account: account, Model: row.Model, Tokens: row.Tokens})
		}
	}
	days := make([]mesh.UsageDay, 0, len(byDay))
	for day, models := range byDay {
		days = append(days, mesh.UsageDay{Day: day, Models: fitDay(models)})
	}
	slices.SortFunc(days, func(a, b mesh.UsageDay) int { return cmp.Compare(b.Day, a.Day) })

	return days
}

// fitDay brings a day within mesh.MaxDayRows: past it, the models an account
// used least are added up as mesh.OtherModel.
func fitDay(rows []mesh.ModelUsage) []mesh.ModelUsage {
	accounts := map[int]bool{}
	for _, row := range rows {
		accounts[row.Account] = true
	}
	bySize(rows)
	if keep := max(0, mesh.MaxDayRows-len(accounts)); len(rows) > mesh.MaxDayRows {
		for i := keep; i < len(rows); i++ {
			rows[i].Model = mesh.OtherModel
		}
		rows = addUp(rows)
		rows = rows[:min(len(rows), mesh.MaxDayRows)]
	}
	for i := range rows {
		t := &rows[i].Tokens
		for _, n := range []*int64{&t.Input, &t.Output, &t.CacheRead, &t.CacheWrite} {
			*n = min(*n, mesh.MaxReportTokens)
		}
	}

	return rows
}

// addUp makes one row of those with the same account and model, the largest
// first.
func addUp(rows []mesh.ModelUsage) []mesh.ModelUsage {
	type key struct {
		account int
		model   string
	}
	at := map[key]int{}
	out := make([]mesh.ModelUsage, 0, len(rows))
	for _, row := range rows {
		k := key{row.Account, row.Model}
		i, seen := at[k]
		if !seen {
			at[k] = len(out)
			out = append(out, row)

			continue
		}
		out[i].Tokens = out[i].Plus(row.Tokens)
	}
	bySize(out)

	return out
}

func bySize(rows []mesh.ModelUsage) {
	slices.SortFunc(rows, func(a, b mesh.ModelUsage) int {
		return cmp.Or(cmp.Compare(b.Total(), a.Total()), cmp.Compare(a.Account, b.Account), cmp.Compare(a.Model, b.Model))
	})
}

// usageReports packs the days that changed since the coordinator took them.
// There is always one report: an empty one still says that this machine
// reports, and how many sessions it runs.
func usageReports(sessions map[int]int, days []mesh.UsageDay, sent map[string]string) []mesh.Report {
	empty := func() mesh.Report {
		return mesh.Report{Sessions: sessions, Usage: &mesh.UsageReport{Days: []mesh.UsageDay{}}}
	}
	reports, rows := []mesh.Report{empty()}, 0
	for _, d := range days {
		if sent[d.Day] == dayText(d) {
			continue
		}
		last := reports[len(reports)-1].Usage
		if rows+len(d.Models) > mesh.MaxReportRows || len(last.Days) == mesh.MaxReportDays {
			reports, rows = append(reports, empty()), 0
			last = reports[len(reports)-1].Usage
		}
		last.Days = append(last.Days, d)
		rows += len(d.Models)
	}

	return reports
}
