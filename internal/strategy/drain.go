package strategy

import (
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// poolHorizon is how far a forecast looks: one week, after which every window
// has started over at least once and the speed measured now says little.
const poolHorizon = 7 * 24 * time.Hour

// poolWindows are the windows a forecast fills. A model's own limit is not one:
// it stops that model, not the account.
var poolWindows = []string{quota.FiveHour, weekly}

// drain plays a pool forward: the whole demand on one account at a time, in the
// automatic swap's order, moving on when a window is full. Its accounts are
// copies whose windows gain the demand while they are in use.
type drain struct {
	accounts []Candidate
	end      time.Time
}

func newDrain(members []Candidate, demand []WindowDemand, now time.Time) *drain {
	d := &drain{end: now.Add(poolHorizon)}
	for _, c := range members {
		r := &quota.Reading{ReadAt: now}
		for _, name := range poolWindows {
			w := quota.Window{Name: name}
			if read := c.Reading.Window(name); read != nil {
				w.Percent, w.ResetsAt = min(read.At(now, c.Reading.ReadAt), 100), read.ResetsAt
			}
			for _, speed := range demand {
				if speed.Name == name {
					w.PerHour = speed.PerHour
				}
			}
			r.Windows = append(r.Windows, w)
		}
		if !c.EndsAt.After(now) {
			c.EndsAt = time.Time{} // a date that has passed says nothing
		}
		c.Reading = r
		d.accounts = append(d.accounts, c)
	}

	return d
}

// run answers when no account has room, or false when one always has within
// the horizon. It ends: every turn of the loop fills a window or ends a plan,
// and a window fills once between two resets.
func (d *drain) run(at time.Time) (time.Time, bool) {
	for at.Before(d.end) {
		c, room := d.next(at)
		if !room {
			return at, true
		}
		at = d.use(c, at)
	}

	return time.Time{}, false
}

// next is the account the automatic swap would move to at a time: pick's own
// choice, under a policy that moves on when a window is full. Extra usage is
// not asked about: who may bill was settled before.
func (d *drain) next(at time.Time) (*Candidate, bool) {
	for i := range d.accounts {
		settle(&d.accounts[i], at)
	}
	untilFull := Policy{FiveHour: 100, Weekly: 100, AllowExtraUsage: true}
	best, found, _ := untilFull.pick(0, "", 100, d.accounts, at)
	for i := range d.accounts {
		if found && d.accounts[i].Account == best.Account {
			return &d.accounts[i], true
		}
	}

	return nil, false
}

// use puts the demand on c from a time until one of its windows is full, its
// plan ends or the horizon does, and answers when that is.
func (d *drain) use(c *Candidate, at time.Time) time.Time {
	for at.Before(d.end) {
		settle(c, at)
		if c.Ended {
			break
		}
		until := d.end
		if !c.EndsAt.IsZero() && c.EndsAt.Before(until) {
			until = c.EndsAt
		}
		var filled *quota.Window
		for i := range c.Reading.Windows {
			w := &c.Reading.Windows[i]
			if w.ResetsAt.IsZero() && w.Percent == 0 {
				w.ResetsAt = at.Add(w.Length()) // it starts with its first use
			}
			if !w.ResetsAt.IsZero() && !w.ResetsAt.After(until) {
				until, filled = w.ResetsAt, nil
			}
			// Compared in hours: a slow window's time to fill can be more
			// than a Duration holds.
			if left := (100 - w.Percent) / w.PerHour; w.PerHour > 0 && left < until.Sub(at).Hours() {
				until, filled = at.Add(time.Duration(left*float64(time.Hour))), w
			}
		}
		for i := range c.Reading.Windows {
			w := &c.Reading.Windows[i]
			w.Percent = min(w.Percent+w.PerHour*until.Sub(at).Hours(), 100)
		}
		at = until
		if filled != nil {
			filled.Percent = 100 // not a rounding short of it, which would never move on

			break
		}
	}

	return at
}

// settle brings an account to a time: a window past its reset is empty and
// waits for its next use, and a plan past its date is over.
func settle(c *Candidate, at time.Time) {
	c.Reading.ReadAt = at
	c.Ended = !c.EndsAt.IsZero() && !at.Before(c.EndsAt)
	for i := range c.Reading.Windows {
		w := &c.Reading.Windows[i]
		if !w.ResetsAt.IsZero() && !at.Before(w.ResetsAt) {
			w.Percent, w.ResetsAt = 0, time.Time{}
		}
	}
}

// roomAgain is when the first account has room, for a time at which none has:
// once every full window of it has reset. An account whose plan is over by
// then, or with a full window whose reset is not known, does not count.
func (d *drain) roomAgain(at time.Time) time.Time {
	first := time.Time{}
	for _, c := range d.accounts {
		room, known := at, !c.Ended
		for _, w := range c.Reading.Windows {
			if w.Percent < 100 {
				continue
			}
			known = known && !w.ResetsAt.IsZero()
			if w.ResetsAt.After(room) {
				room = w.ResetsAt
			}
		}
		if !known || (!c.EndsAt.IsZero() && !room.Before(c.EndsAt)) {
			continue
		}
		if first.IsZero() || room.Before(first) {
			first = room
		}
	}

	return first
}
