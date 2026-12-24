package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/lucascouts/kyomei/internal/sensor"
)

// report_usage.go is a machine's own side of its token counts: the choice to
// count (`kyomei report-usage`), the history of which account each folder held
// -- a transcript does not say which account paid -- and the counting. What a
// member sends of it is in member_report.go, what the operator reads in
// team_usage.go.

// counter reads this machine's transcripts.
func (a *app) counter() *sensor.Counter {
	return &sensor.Counter{Usage: &sensor.UsageStore{Path: a.paths.UsageFile}, Path: a.paths.UsageCountFile}
}

// countedUsage reads the choice and the history. A file that cannot be read
// is off -- nothing is counted or sent on a guess -- and said.
func (a *app) countedUsage(ctx context.Context) (*sensor.UsageFile, error) {
	file, err := a.counter().Usage.Read()
	if err != nil {
		a.log.WarnContext(ctx, "the choice to count usage cannot be read, so nothing is counted", slog.String("error", err.Error()))

		return &sensor.UsageFile{}, err
	}

	return file, nil
}

// reportUsage is `kyomei report-usage [on|off]`. It is off until somebody at
// this machine turns it on: how much a person works is theirs to tell.
func (a *app) reportUsage(ctx context.Context, args []string) error {
	choice, rest := splitRef(args)
	flags := newFlags("report-usage")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, rest, 0); err != nil {
		return err
	}
	member, joined, err := a.readMemberFile()
	if err != nil {
		return err
	}
	store := a.counter().Usage
	file, err := store.Read()
	if err != nil {
		return err
	}
	was := file.EnabledFor(member.MemberID)
	switch choice {
	case "":
	case "on", "off":
		if was == (choice == "on") {
			fmt.Fprintf(a.stderr, "kyomei: report-usage is already %s\n", choice)

			return errNothingToDo
		}
		if err := store.Update(ctx, func(f *sensor.UsageFile) error {
			f.Enabled = choice == "on"
			if !f.Enabled {
				return nil
			}
			// From now on, and for this team: neither what was used before
			// nor another team's folders are part of the choice.
			f.Since, f.For = a.now().UTC(), member.MemberID
			held, err := a.holdings(member.MemberID)
			f.Note(a.now(), held)

			return err
		}); err != nil {
			return err
		}
		if file, err = store.Read(); err != nil {
			return err
		}
	default:
		return usageError{"report-usage takes on or off (nothing: what it is now)"}
	}

	on := file.EnabledFor(member.MemberID)
	if *asJSON {
		view := struct {
			SchemaVersion int        `json:"schemaVersion"`
			ReportUsage   bool       `json:"reportUsage"`
			Since         *time.Time `json:"since,omitempty"`
		}{SchemaVersion: schemaVersion, ReportUsage: on}
		if on {
			view.Since = &file.Since
		}

		return writeJSON(a.stdout, view)
	}
	if on {
		fmt.Fprintf(a.stdout, "on\tsince %s\n", file.Since.UTC().Format(time.RFC3339))
	} else {
		fmt.Fprintln(a.stdout, "off")
	}
	if choice == "on" {
		fmt.Fprintln(a.stderr, "kyomei: counting, from now on, the tokens Claude Code used in the folders kyomei keeps logged in:")
		if joined {
			fmt.Fprintln(a.stderr, "  `pull --watch` tells the coordinator totals per day, account and model, of the team's folders only --")
			fmt.Fprintln(a.stderr, "  never a text, a path, a title or a time of day; your own accounts stay out of it")
		} else {
			fmt.Fprintln(a.stderr, "  `kyomei team usage` shows them here as \"me\"; they leave this machine for nobody")
		}
	}

	return nil
}

// reportUsageLine is the row of `status`.
func reportUsageLine(on bool) string {
	if on {
		return "daily token totals go to the coordinator (kyomei report-usage off)"
	}

	return "not reported (kyomei report-usage on)"
}

// holdings answers which account each folder kyomei writes holds now. A
// member's team folders are in it only under the membership the choice to
// count was made for.
func (a *app) holdings(memberID string) (map[string]string, error) {
	state, err := a.store.Read()
	if err != nil {
		return nil, err
	}
	member, joined, err := a.readMemberFile()
	if err != nil {
		return nil, err
	}
	held := map[string]string{}
	for _, d := range state.Deliveries {
		held[d.ConfigDir] = sensor.OwnHolder(d.Account)
	}
	if !joined {
		return held, nil
	}
	for dir, account := range member.Folders {
		switch own := member.Mixed[dir]; {
		case own != 0:
			held[dir] = sensor.OwnHolder(own)
		case member.MemberID == memberID:
			held[dir] = sensor.TeamHolder(account, memberID)
		default:
			delete(held, dir)
		}
	}

	return held, nil
}

// noteHoldings writes down which account each folder holds, when that
// changed. It runs around every command and in every pass of a watch, and
// does nothing on a machine that does not count its usage.
func (a *app) noteHoldings(ctx context.Context) {
	file, err := a.countedUsage(ctx)
	if err != nil || !file.Enabled {
		return
	}
	held, err := a.holdings(file.For)
	if err == nil && file.Differs(a.now(), held) {
		err = a.counter().Usage.Update(ctx, func(f *sensor.UsageFile) error {
			// Read again under the lock: another kyomei may have noted a
			// later change meanwhile.
			held, err := a.holdings(f.For)
			if err == nil && f.Enabled {
				f.Note(a.now(), held)
			}

			return err
		})
	}
	if err != nil {
		a.log.WarnContext(ctx, "noting which account each folder holds, for the usage count", slog.String("error", err.Error()))
	}
}

// moveHoldings takes the history of a folder that moved along with it, for
// move-dir.
func (a *app) moveHoldings(ctx context.Context, oldDir, newDir string) {
	file, err := a.countedUsage(ctx)
	if err != nil || len(file.Held) == 0 {
		return
	}
	if err := a.counter().Usage.Update(ctx, func(f *sensor.UsageFile) error {
		f.Move(func(dir string) (string, bool) { return rebase(dir, oldDir, newDir) })

		return nil
	}); err != nil {
		a.log.WarnContext(ctx, "moving the usage history of a folder", slog.String("error", err.Error()))
	}
}

// countUsage makes one bounded pass over the transcripts and answers whether
// it got to the end of them.
func (a *app) countUsage(ctx context.Context) bool {
	a.noteHoldings(ctx)
	done, err := a.counter().Count(ctx, a.now())
	if err != nil {
		a.log.WarnContext(ctx, "counting usage", slog.String("error", err.Error()))
	}

	return done || err != nil
}
