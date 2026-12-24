package strategy

import (
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// EarlyLead is how far ahead an early swap looks. Usage is read every three to
// five minutes: a window that several agents fill can go from under its
// threshold to full between two reads, and this is two of them.
const EarlyLead = 10 * time.Minute

// filling returns the watched window that will be full within EarlyLead at its
// current speed, the fullest by then first, with its use now. Never for a
// policy without Early.
func (p Policy) filling(r *quota.Reading, now time.Time) (string, float64, bool) {
	if !p.Early {
		return "", 0, false
	}
	name, percent, most := "", 0.0, 0.0
	for _, w := range r.Windows {
		if p.threshold(w.Name) == 0 || w.PerHour <= 0 {
			continue
		}
		if then := w.At(now.Add(EarlyLead), r.ReadAt); then >= 100 && then > most {
			name, percent, most = w.Name, w.Percent, then
		}
	}

	return name, percent, name != ""
}

// leaving answers whether a directory on the account r describes would be
// moved off it, so none is moved to it either.
func (p Policy) leaving(r *quota.Reading, now time.Time) bool {
	if _, _, over := p.over(r); over {
		return true
	}
	_, _, filling := p.filling(r, now)

	return filling
}
