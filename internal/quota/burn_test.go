package quota

import (
	"testing"
	"time"
)

func TestRecordMeasuresHowFastAWindowFills(t *testing.T) {
	start := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	reset := start.Add(3 * time.Hour)
	at := func(after time.Duration, percent float64, resets time.Time) Reading {
		return Reading{ReadAt: start.Add(after), Windows: []Window{{Name: FiveHour, Percent: percent, ResetsAt: resets}}}
	}
	for _, c := range []struct {
		name  string
		reads []Reading
		want  float64
	}{
		{"the-first-reading-says-nothing", []Reading{at(0, 50, reset)}, 0},
		{"ten-points-in-six-minutes", []Reading{at(0, 50, reset), at(6*time.Minute, 60, reset)}, 100},
		{"a-reset-that-jitters-is-the-same-window", []Reading{at(0, 50, reset), at(6*time.Minute, 60, reset.Add(time.Second))}, 100},
		{"a-new-window-starts-over", []Reading{at(0, 50, reset), at(6*time.Minute, 60, reset.Add(5*time.Hour))}, 0},
		{"use-that-fell-is-not-negative", []Reading{at(0, 50, reset), at(6*time.Minute, 40, reset)}, 0},
		{"too-far-apart", []Reading{at(0, 10, reset), at(time.Hour, 60, reset)}, 0},
		{"two-in-a-row-keep-the-last-measure", []Reading{at(0, 50, reset), at(6*time.Minute, 60, reset), at(6*time.Minute+5*time.Second, 61, reset)}, 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			cache := &Cache{}
			for _, r := range c.reads {
				cache.Record(1, r, nil, r.ReadAt)
			}
			usage, _ := cache.Of(1)
			if got := usage.Reading.Windows[0].PerHour; got < c.want-0.01 || got > c.want+0.01 {
				t.Errorf("PerHour = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAWindowThatResetsByThenIsEmpty(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	w := Window{Percent: 80, PerHour: 60, ResetsAt: now.Add(15 * time.Minute)}
	if got := w.At(now.Add(10*time.Minute), now); got != 90 {
		t.Errorf("in ten minutes: %v, want 90", got)
	}
	if got := w.At(now.Add(20*time.Minute), now); got != 0 {
		t.Errorf("after the reset: %v, want 0", got)
	}
}
