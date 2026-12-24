package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/sensor"
	"github.com/lucascouts/kyomei/internal/vault"
)

// `team usage` says how many tokens each person used, by account and model. It
// is what their machines chose to report (`kyomei report-usage`), so it is no
// bill and no limit: a person whose machines say nothing is "not reported",
// never zero.

// countPasses bounds how long the command itself reads transcripts.
const countPasses = 10

type teamUsageView struct {
	SchemaVersion int `json:"schemaVersion"`
	Days          int `json:"days"`
	// From and To are UTC days, both included.
	From   string        `json:"from"`
	To     string        `json:"to"`
	People []personUsage `json:"people"`
	// Accounts and Models add up what was reported, nothing else.
	Accounts []accountUsage `json:"accounts"`
	Models   []modelTotal   `json:"models"`
}

type personUsage struct {
	Person string `json:"person"`
	// Machines are the person's now; Reporting how many of them report usage.
	Machines  int  `json:"machines"`
	Reporting int  `json:"reporting"`
	Reported  bool `json:"reported"`
	// Total is absent when nothing was reported.
	Total *mesh.Tokens      `json:"total,omitempty"`
	Usage []mesh.ModelUsage `json:"usage"`
}

type accountUsage struct {
	// Account 0 is what a machine could not attribute.
	Account int    `json:"account"`
	Email   string `json:"email,omitempty"`
	mesh.Tokens
}

type modelTotal struct {
	Model string `json:"model"`
	mesh.Tokens
}

func (a *app) teamUsage(ctx context.Context, args []string) error {
	flags := newFlags("team usage")
	days := flags.Int("days", 7, "how many days, today included (UTC)")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	if *days < 1 || *days > mesh.ReportDays {
		return usageError{fmt.Sprintf("team usage: --days goes from 1 to %d", mesh.ReportDays)}
	}
	today := a.now().UTC()
	view := teamUsageView{
		SchemaVersion: schemaVersion, Days: *days,
		From: today.AddDate(0, 0, 1-*days).Format(time.DateOnly), To: today.Format(time.DateOnly),
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	people, err := a.reportedPeople(state, view.From)
	if err != nil {
		return err
	}
	me, err := a.ownUsage(ctx, view.From)
	if err != nil {
		return err
	}
	if len(people) == 0 && !me.Reported {
		fmt.Fprintln(a.stderr, "kyomei: nobody joined this machine, and it does not count its own usage (kyomei report-usage on)")

		return errNothingToDo
	}
	view.sum(append([]personUsage{me}, people...), state)
	if *asJSON {
		return writeJSON(a.stdout, view)
	}

	view.print(a.stdout)

	return nil
}

// reportedPeople is what the members' machines said since from, one entry per
// machine: those here now, and those revoked that used something.
func (a *app) reportedPeople(state *vault.State, from string) ([]personUsage, error) {
	file, err := a.keyring.Reports.Read()
	if err != nil {
		return nil, err
	}
	since := func(days map[string][]mesh.ModelUsage) []mesh.ModelUsage {
		var rows []mesh.ModelUsage
		for day, models := range days {
			if day >= from {
				rows = append(rows, models...)
			}
		}

		return rows
	}
	var machines []personUsage
	for _, m := range state.Members {
		if m.Pending {
			continue
		}
		reports := file.Members[m.ID]
		delete(file.Members, m.ID)
		machine := personUsage{Person: m.PersonName(), Machines: 1, Usage: since(reports.Days)}
		if reports.Reporting {
			machine.Reporting = 1
		}
		machine.Reported = reports.Reporting || len(machine.Usage) > 0
		machines = append(machines, machine)
	}
	for _, reports := range file.Members {
		if rows := since(reports.Days); len(rows) > 0 {
			machines = append(machines, personUsage{Person: reports.Person, Reported: true, Usage: rows})
		}
	}

	return machines, nil
}

// ownUsage is this machine's own folders, on its own accounts, counted here
// and now. A team's folder on this machine is that team's coordinator's to
// hear of.
func (a *app) ownUsage(ctx context.Context, from string) (personUsage, error) {
	me := personUsage{Person: vault.PersonMe, Machines: 1}
	if file, err := a.countedUsage(ctx); err != nil || !file.Enabled {
		return me, nil
	}
	me.Reported, me.Reporting = true, 1
	done := false
	for i := 0; i < countPasses && !done; i++ {
		done = a.countUsage(ctx)
	}
	if !done {
		fmt.Fprintln(a.stderr, "kyomei: this machine's transcripts are still being read, so \"me\" is short; run it again")
	}
	totals, err := a.counter().Totals()
	for _, row := range totals {
		if account, team, ok := sensor.ReadHolder(row.Holder); ok && team == "" && row.Day >= from {
			me.Usage = append(me.Usage, mesh.ModelUsage{Account: account, Model: row.Model, Tokens: row.Tokens})
		}
	}

	return me, err
}

// sum puts each person's machines together, and adds up accounts and models.
func (v *teamUsageView) sum(machines []personUsage, state *vault.State) {
	at := map[string]int{}
	var all []mesh.ModelUsage
	v.People, v.Accounts, v.Models = []personUsage{}, []accountUsage{}, []modelTotal{}
	for _, m := range machines {
		i, seen := at[m.Person]
		if !seen {
			i = len(v.People)
			at[m.Person] = i
			v.People = append(v.People, personUsage{Person: m.Person})
		}
		p := &v.People[i]
		p.Machines += m.Machines
		p.Reporting += m.Reporting
		p.Reported = p.Reported || m.Reported
		p.Usage = append(p.Usage, m.Usage...)
		all = append(all, m.Usage...)
	}
	for i := range v.People {
		p := &v.People[i]
		p.Usage = addUp(p.Usage)
		if p.Reported {
			p.Total = &mesh.Tokens{}
			for _, row := range p.Usage {
				*p.Total = p.Total.Plus(row.Tokens)
			}
		}
	}
	slices.SortFunc(v.People, func(a, b personUsage) int {
		return cmp.Or(cmp.Compare(b.size(), a.size()), cmp.Compare(a.Person, b.Person))
	})

	for _, row := range addUp(withModel(all, "")) {
		account := accountUsage{Account: row.Account, Tokens: row.Tokens}
		if known, err := state.Resolve(strconv.Itoa(row.Account)); err == nil {
			account.Email = known.Email
		}
		v.Accounts = append(v.Accounts, account)
	}
	for _, row := range addUp(withAccount(all, 0)) {
		v.Models = append(v.Models, modelTotal{Model: row.Model, Tokens: row.Tokens})
	}
}

// size orders people: those who reported by how much, then the others.
func (p personUsage) size() int64 {
	if p.Total == nil {
		return -1
	}

	return p.Total.Total()
}

func withModel(rows []mesh.ModelUsage, model string) []mesh.ModelUsage {
	out := slices.Clone(rows)
	for i := range out {
		out[i].Model = model
	}

	return out
}

func withAccount(rows []mesh.ModelUsage, account int) []mesh.ModelUsage {
	out := slices.Clone(rows)
	for i := range out {
		out[i].Account = account
	}

	return out
}

// usageLine is a line of the table; without tokens it is a heading.
type usageLine struct {
	name   string
	tokens *mesh.Tokens
}

func (v *teamUsageView) print(out io.Writer) {
	lines := []usageLine{}
	for _, p := range v.People {
		if !p.Reported {
			lines = append(lines, usageLine{name: p.Person + ": not reported"})

			continue
		}
		name := p.Person
		if p.Reporting < p.Machines {
			name += fmt.Sprintf(" (%d of %d machines report)", p.Reporting, p.Machines)
		}
		lines = append(lines, usageLine{name, p.Total})
		for _, row := range p.Usage {
			lines = append(lines, usageLine{"  " + reportedAccountName(row.Account) + "  " + row.Model, &row.Tokens})
		}
	}
	if len(v.Accounts) > 0 {
		lines = append(lines, usageLine{}, usageLine{name: "per account"})
	}
	for _, account := range v.Accounts {
		lines = append(lines, usageLine{strings.TrimRight("  "+reportedAccountName(account.Account)+"  "+account.Email, " "), &account.Tokens})
	}
	if len(v.Models) > 0 {
		lines = append(lines, usageLine{}, usageLine{name: "per model"})
	}
	for _, model := range v.Models {
		lines = append(lines, usageLine{"  " + model.Model, &model.Tokens})
	}

	heading := fmt.Sprintf("tokens, %s to %s (UTC)", v.From, v.To)
	width := len(heading)
	for _, l := range lines {
		width = max(width, utf8.RuneCountInString(l.name))
	}
	row := func(name, input, output, cacheRead, cacheWrite string) {
		fmt.Fprintf(out, "%-*s  %8s  %8s  %10s  %11s\n", width, name, input, output, cacheRead, cacheWrite)
	}
	row(heading, "input", "output", "cache read", "cache write")
	for _, l := range lines {
		if l.tokens == nil {
			fmt.Fprintln(out, l.name)

			continue
		}
		t := l.tokens
		row(l.name, shortCount(t.Input), shortCount(t.Output), shortCount(t.CacheRead), shortCount(t.CacheWrite))
	}
}

func reportedAccountName(number int) string {
	if number == mesh.UnknownAccount {
		return "unknown account"
	}

	return "account " + strconv.Itoa(number)
}

// shortCount writes a count the way people say it: 950, 12.3k, 4.5M, 1.2G.
func shortCount(n int64) string {
	unit, value := "", float64(n)
	for _, next := range []string{"k", "M", "G", "T"} {
		if value < 999.95 {
			break
		}
		unit, value = next, value/1000
	}
	if unit == "" {
		return strconv.FormatInt(n, 10)
	}

	return strings.TrimSuffix(strconv.FormatFloat(value, 'f', 1, 64), ".0") + unit
}
