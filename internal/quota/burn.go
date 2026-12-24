package quota

import "time"

// How far apart two readings may be for the use between them to say how fast a
// window is filling. Closer, one rounded point reads as a sprint; further, it
// describes an hour that is over.
const (
	burnMin = time.Minute
	burnMax = 30 * time.Minute
	// sameReset is how much a window's reset may move between two reads and
	// still be the same window: the endpoint's times carry a jitter.
	sameReset = 10 * time.Minute
)

// measureBurn fills each window's PerHour from the reading before it. A window
// with nothing to compare with keeps 0, which no early swap acts on.
func (r *Reading) measureBurn(prev *Reading) {
	if prev == nil {
		return
	}
	apart := r.ReadAt.Sub(prev.ReadAt)
	for i := range r.Windows {
		w := &r.Windows[i]
		before := prev.Window(w.Name)
		if before == nil || w.ResetsAt.Sub(before.ResetsAt).Abs() > sameReset {
			continue
		}
		switch {
		case apart >= 0 && apart < burnMin:
			// A --refresh typed twice: what was known still holds.
			w.PerHour = before.PerHour
		case apart >= burnMin && apart <= burnMax:
			w.PerHour = max(w.Percent-before.Percent, 0) / apart.Hours()
		}
	}
}

// At is the window's use at a later time if it keeps filling as fast as
// between the last two readings, readAt being the last one's time. A window
// that resets by then is empty again.
func (w Window) At(when, readAt time.Time) float64 {
	if !w.ResetsAt.IsZero() && !when.Before(w.ResetsAt) {
		return 0
	}

	return w.Percent + w.PerHour*max(when.Sub(readAt), 0).Hours()
}
