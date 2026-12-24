package sensor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func TestALineBelongsToWhatTheFolderHeldThen(t *testing.T) {
	var f UsageFile
	for hour, current := range []map[string]string{
		{"/a": "t1", "/b": "3"},
		{"/a": "t2", "/b": "3"},
		{"/b": "3"}, // /a went back to its owner
		{"/a": "t1", "/b": "3"},
	} {
		at := noon.Add(time.Duration(hour) * time.Hour)
		f.LookedAt = at // as the watch does, every minute or so
		f.Note(at, current)
	}

	for _, c := range []struct {
		dir     string
		after   time.Duration
		holder  string
		counted bool
	}{
		{"/a", 0, "t1", true},
		{"/a", 59 * time.Minute, "t1", true},
		{"/a", time.Hour, "t2", true},
		{"/a", 150 * time.Minute, "", false},
		{"/a", 4 * time.Hour, "t1", true},
		{"/b", 4 * time.Hour, "3", true},
	} {
		if holder, counted := f.HolderAt(c.dir, noon.Add(c.after)); holder != c.holder || counted != c.counted {
			t.Errorf("%s at +%s = %q, %v; want %q, %v", c.dir, c.after, holder, counted, c.holder, c.counted)
		}
	}
	if len(f.Held["/b"]) != 1 {
		t.Errorf("a folder that never changed has %d entries", len(f.Held["/b"]))
	}
	now := noon.Add(3 * time.Hour)
	for want, current := range map[bool][]map[string]string{
		false: {{"/a": "t1", "/b": "3"}},
		true:  {{"/a": "t2", "/b": "3"}, {"/a": "t1"}, {"/a": "t1", "/b": "3", "/c": "3"}},
	} {
		for _, c := range current {
			if f.Differs(now, c) != want {
				t.Errorf("Differs(%v) = %v", c, !want)
			}
		}
	}
	if !f.Differs(now.Add(lookEvery), map[string]string{"/a": "t1", "/b": "3"}) {
		t.Error("a look is not written down when the last one is old")
	}
}

// What a folder's owner did before handing it to kyomei is no account's here.
func TestBeforeTheFirstEntryNothingIsCounted(t *testing.T) {
	var f UsageFile
	f.Note(noon, map[string]string{"/a": "t1/m"})
	for _, dir := range []string{"/a", "/never"} {
		if holder, counted := f.HolderAt(dir, noon.Add(-time.Second)); counted {
			t.Errorf("%s = %q, counted", dir, holder)
		}
	}
}

// Looks are minutes apart while kyomei runs. A change found after hours was
// made by an older kyomei, at a moment nobody knows.
func TestAChangeNobodySawLeavesTheAccountUnknown(t *testing.T) {
	for _, c := range []struct{ name, before, after, between string }{
		{"within a team", "t1/m", "t2/m", "t0/m"},
		{"this machine's own", "1", "2", "0"},
		{"from the team to an own account", "t1/m", "2", "0"},
		{"from an own account to the team", "2", "t1/m", "0"},
		{"to another team", "t1/m", "t1/other", "0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var f UsageFile
			f.Note(noon, map[string]string{"/a": c.before})
			f.Note(noon.Add(5*time.Hour), map[string]string{"/a": c.after})
			if holder, counted := f.HolderAt("/a", noon.Add(time.Hour)); holder != c.between || !counted {
				t.Errorf("in between = %q, %v; want %q", holder, counted, c.between)
			}
			if holder, _ := f.HolderAt("/a", noon.Add(5*time.Hour)); holder != c.after {
				t.Errorf("after = %q, want %q", holder, c.after)
			}
		})
	}
	// Looked at a moment ago: the change is the one just made.
	var f UsageFile
	f.Note(noon, map[string]string{"/a": "1"})
	f.Note(noon.Add(5*time.Hour), map[string]string{"/a": "1"})
	f.Note(noon.Add(5*time.Hour+time.Second), map[string]string{"/a": "2"})
	if holder, _ := f.HolderAt("/a", noon.Add(4*time.Hour)); holder != "1" {
		t.Errorf("four hours in = %q, want 1", holder)
	}
}

func TestTheHistoryStaysSmallAndKeepsWhatItStillNeeds(t *testing.T) {
	var f UsageFile
	for i := range 40 {
		holder := map[bool]string{true: "t1", false: "t2"}[i%2 == 0]
		f.LookedAt = noon.AddDate(0, 0, i)
		f.Note(f.LookedAt, map[string]string{"/a": holder, "/gone": holder})
	}
	last := noon.AddDate(0, 0, 40)
	f.Note(last, map[string]string{"/a": "t1"})
	if n := len(f.Held["/a"]); n > historyDays+2 {
		t.Errorf("%d entries after forty days, want those of the last %d", n, historyDays)
	}
	if holder, _ := f.HolderAt("/a", last.AddDate(0, 0, -historyDays)); holder != "t1" && holder != "t2" {
		t.Errorf("the oldest day still counted is %q", holder)
	}
	f.Note(last.AddDate(0, 0, historyDays+1), map[string]string{"/a": "t1"})
	if _, ok := f.Held["/gone"]; ok {
		t.Error("a folder released before the oldest day still counted is remembered")
	}
}

// A clock set back must not put an entry before the one it follows.
func TestAClockSetBackKeepsTheOrder(t *testing.T) {
	var f UsageFile
	f.Note(noon, map[string]string{"/a": "t1"})
	f.Note(noon.Add(-time.Hour), map[string]string{"/a": "t2"})
	if holder, _ := f.HolderAt("/a", noon); holder != "t2" {
		t.Errorf("held now = %q, want t2", holder)
	}
}

func TestAFolderThatMovedTakesItsHistory(t *testing.T) {
	var f UsageFile
	f.Note(noon, map[string]string{"/old/a": "t1", "/older": "t2"})
	f.Move(func(dir string) (string, bool) {
		if dir == "/old/a" {
			return "/new/a", true
		}

		return "", false
	})
	if holder, _ := f.HolderAt("/new/a", noon); holder != "t1" || len(f.Held["/old/a"]) != 0 || len(f.Held["/older"]) != 1 {
		t.Errorf("after the move: %+v", f.Held)
	}
}

func TestTheUsageFileIsPrivateAndOffUntilSaidOtherwise(t *testing.T) {
	store := &UsageStore{Path: filepath.Join(t.TempDir(), "data", "usage.json")}
	file, err := store.Read()
	if err != nil || file.Enabled {
		t.Fatalf("with no file: %+v, %v", file, err)
	}
	if err := store.Update(context.Background(), func(f *UsageFile) error {
		f.Enabled, f.Since = true, noon

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if file, err = store.Read(); err != nil || !file.Enabled || !file.Since.Equal(noon) {
		t.Errorf("read back %+v, %v", file, err)
	}
	if info, err := os.Stat(store.Path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	// Damaged, it is not taken for a yes, nor written over.
	if err := os.WriteFile(store.Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(); err == nil {
		t.Error("a damaged file was read")
	}
}
