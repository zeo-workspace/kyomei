package sensor

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestADayClosesOnceItIsReadWhole(t *testing.T) {
	r := newCountRig(t)
	r.write("p/a.jsonl", answer("m1", "x", noon.Add(time.Minute), 1, 1))
	r.want("2026-12-24 t1/m x 1/1")

	r.now = r.now.AddDate(0, 0, openDays)
	r.write("p/b.jsonl", answer("late", "x", noon.Add(time.Minute), 50, 50), answer("m2", "x", r.now, 2, 2))
	r.want("2026-12-24 t1/m x 51/51", r.now.Format(time.DateOnly)+" t1/m x 2/2")
	// Read whole, the first day is closed: a copy of the conversation made
	// from now on finds none of its messages remembered, and adds nothing.
	r.write("p/copy.jsonl", answer("m1", "x", noon.Add(time.Minute), 1, 1))
	r.want("2026-12-24 t1/m x 51/51", r.now.Format(time.DateOnly)+" t1/m x 2/2")

	r.now = r.now.AddDate(0, 0, keepDays)
	r.write("p/c.jsonl", answer("m3", "x", r.now, 3, 3))
	r.want(r.now.Format(time.DateOnly) + " t1/m x 3/3")
}

func TestTheCountStaysBounded(t *testing.T) {
	r := newCountRig(t)
	r.c.MaxMessages = 50
	var lines []string
	for i := range 200 {
		lines = append(lines, answer(fmt.Sprint("m", i), fmt.Sprint("model-", i), noon.Add(time.Minute), 1, 1))
	}
	r.write("p/a.jsonl", lines...)
	r.pass()
	file := r.c.read(r.now)
	if n := file.messages(); n > r.c.MaxMessages {
		t.Errorf("%d messages remembered, at most %d", n, r.c.MaxMessages)
	}

	r = newCountRig(t)
	r.write("p/a.jsonl", lines...)
	r.pass()
	rows, err := r.c.Totals()
	if err != nil || len(rows) > maxDayBuckets+1 {
		t.Fatalf("%d rows in a day, %v", len(rows), err)
	}
	var sum int64
	for _, row := range rows {
		sum += row.Input
	}
	if sum != 200 {
		t.Errorf("the models past the bound were lost: %d of 200", sum)
	}
}

func TestAPassWithNothingNewWritesNothing(t *testing.T) {
	r := newCountRig(t)
	r.write("p/a.jsonl", answer("m1", "x", noon.Add(time.Minute), 1, 1))
	r.pass()
	before, err := os.Stat(r.c.Path)
	if err != nil {
		t.Fatal(err)
	}
	r.pass()
	if after, err := os.Stat(r.c.Path); err != nil || !os.SameFile(before, after) {
		t.Errorf("the count was written again: %v", err)
	}
}

// What was counted can be counted again, from the transcripts.
func TestADamagedCountStartsOver(t *testing.T) {
	r := newCountRig(t)
	r.write("p/a.jsonl", answer("m1", "x", noon.Add(time.Minute), 1, 1))
	for _, damage := range []string{"{", `{"version":99}`, `{"version":1,"files":{"a":null},"days":{"2026-12-24":null}}`} {
		if err := os.WriteFile(r.c.Path, []byte(damage), 0o600); err != nil {
			t.Fatal(err)
		}
		r.want("2026-12-24 t1/m x 1/1")
	}
	if info, err := os.Stat(r.c.Path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
}

// Nothing of a conversation is kept: not its ids, not where it is.
func TestTheCountNamesNoConversation(t *testing.T) {
	r := newCountRig(t)
	r.write("secret-project/session-name.jsonl", answer("msg_visible_id", "x", noon.Add(time.Minute), 1, 1))
	r.pass()
	raw, err := os.ReadFile(r.c.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"secret-project", "session-name", "msg_visible_id", "synthetic", r.dir} {
		if strings.Contains(string(raw), private) {
			t.Errorf("the count file says %q", private)
		}
	}
}

func TestNothingIsReadWhileCountingIsOff(t *testing.T) {
	r := newCountRig(t)
	r.write("p/a.jsonl", answer("m1", "x", noon.Add(time.Minute), 1, 1))
	r.history(func(f *UsageFile) { f.Enabled = false })
	if done, err := r.c.Count(context.Background(), r.now); err != nil || !done {
		t.Errorf("off: %v, %v", done, err)
	}
	if _, err := os.Stat(r.c.Path); !os.IsNotExist(err) {
		t.Errorf("a count was written: %v", err)
	}
}
