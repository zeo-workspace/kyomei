package strategy

import "time"

// Hold keeps dir on its account until a time: no automatic swap moves it, and
// a folder following the active account stays when that one changes. A command
// that names the folder still moves it.
func (f *PlacementFile) Hold(dir string, until time.Time) {
	if f.Holds == nil {
		f.Holds = map[string]time.Time{}
	}
	f.Holds[dir] = until
}

// Unhold ends dir's hold and answers whether it had one, lapsed or not.
func (f *PlacementFile) Unhold(dir string) bool {
	_, had := f.Holds[dir]
	delete(f.Holds, dir)

	return had
}

// HeldUntil is when dir's hold ends, and whether it is on hold at now: an
// entry whose time has passed holds nothing.
func (f *PlacementFile) HeldUntil(dir string, now time.Time) (time.Time, bool) {
	until, ok := f.Holds[dir]

	return until, ok && now.Before(until)
}
