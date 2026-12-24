package sensor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
)

// answer is a synthetic transcript line: one content block of the assistant
// message id. Its text says "usage", as a conversation about usage does.
func answer(id, model string, at time.Time, input, output int64) string {
	idJSON, _ := json.Marshal(id)
	modelJSON, _ := json.Marshal(model)

	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"cwd":"/synthetic","message":{"id":%s,"type":"message","role":"assistant","model":%s,"content":[{"type":"text","text":"synthetic \"usage\" text"}],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":10,"cache_creation_input_tokens":1,"service_tier":"standard"}}}`+"\n",
		at.UTC().Format("2006-01-02T15:04:05.000Z"), idJSON, modelJSON, input, output)
}

// countRig is one folder a kyomei holds, and the counter over it.
type countRig struct {
	t   *testing.T
	dir string
	c   *Counter
	now time.Time
}

func newCountRig(t *testing.T) *countRig {
	t.Helper()
	root := t.TempDir()
	r := &countRig{t: t, dir: filepath.Join(root, "folder"), now: noon.Add(time.Hour)}
	r.c = &Counter{Usage: &UsageStore{Path: filepath.Join(root, "usage.json")}, Path: filepath.Join(root, "count.json")}
	r.history(func(f *UsageFile) {
		f.Enabled, f.Since = true, noon
		f.Note(noon, map[string]string{r.dir: "t1/m"})
	})

	return r
}

func (r *countRig) history(fn func(*UsageFile)) {
	r.t.Helper()
	if err := r.c.Usage.Update(context.Background(), func(f *UsageFile) error {
		fn(f)

		return nil
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *countRig) file(name string) string { return filepath.Join(r.dir, "projects", name) }

func (r *countRig) write(name string, lines ...string) {
	r.t.Helper()
	path := r.file(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.touch(name)
}

func (r *countRig) add(name, text string) {
	r.t.Helper()
	file, err := os.OpenFile(r.file(name), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := file.WriteString(text); err != nil {
		r.t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		r.t.Fatal(err)
	}
	r.touch(name)
}

// touch gives the file the rig's clock, a little later each time.
func (r *countRig) touch(name string) {
	r.t.Helper()
	r.now = r.now.Add(time.Second)
	if err := os.Chtimes(r.file(name), r.now, r.now); err != nil {
		r.t.Fatal(err)
	}
}

func (r *countRig) pass() bool {
	r.t.Helper()
	done, err := r.c.Count(context.Background(), r.now)
	if err != nil {
		r.t.Fatal(err)
	}

	return done
}

// totals is what was counted, one "day holder model in/out" per row.
func (r *countRig) totals() string {
	r.t.Helper()
	rows, err := r.c.Totals()
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, row := range rows {
		out = append(out, fmt.Sprintf("%s %s %s %d/%d", row.Day, row.Holder, row.Model, row.Input, row.Output))
	}

	return strings.Join(out, "\n")
}

func (r *countRig) want(want ...string) {
	r.t.Helper()
	if !r.pass() {
		r.t.Error("the pass did not reach the end")
	}
	if got := r.totals(); got != strings.Join(want, "\n") {
		r.t.Errorf("counted:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestEachMessageIsCountedOnceWhereverItAppears(t *testing.T) {
	r := newCountRig(t)
	at := noon.Add(time.Minute)
	r.write("p/one.jsonl",
		`{"type":"user","message":{"role":"user","content":"usage"}}`+"\n",
		answer("msg_1", "claude-opus-5-6", at, 100, 1), // the first block: the output so far
		answer("msg_1", "claude-opus-5-6", at.Add(time.Second), 100, 50),
		answer("msg_2", "claude-haiku-5-5", at, 7, 3))
	// A fork copies the conversation; a sub-agent's file lies deeper.
	r.write("p/fork.jsonl", answer("msg_1", "claude-opus-5-6", at, 100, 50), answer("msg_3", "claude-opus-5-6", at, 1, 1))
	r.write("p/one/subagents/agent.jsonl", answer("msg_4", "claude-opus-5-6", at, 1, 1))
	r.write("p/notes.txt", answer("msg_5", "claude-opus-5-6", at, 1000, 1000))
	r.want("2026-12-24 t1/m claude-haiku-5-5 7/3", "2026-12-24 t1/m claude-opus-5-6 102/52")
	rows, _ := r.c.Totals()
	if last := rows[len(rows)-1].Tokens; last != (mesh.Tokens{Input: 102, Output: 52, CacheRead: 30, CacheWrite: 3}) {
		t.Errorf("the four numbers = %+v", last)
	}
	r.want("2026-12-24 t1/m claude-haiku-5-5 7/3", "2026-12-24 t1/m claude-opus-5-6 102/52") // again: the same
}

func TestAPassTakesOnlyWhatIsNewAndWhole(t *testing.T) {
	r := newCountRig(t)
	at := noon.Add(time.Minute)
	r.write("p/a.jsonl", answer("m1", "x", at, 1, 1))
	r.want("2026-12-24 t1/m x 1/1")
	next := answer("m2", "x", at, 10, 10)
	r.add("p/a.jsonl", next[:40]) // a line still being written
	r.want("2026-12-24 t1/m x 1/1")
	r.add("p/a.jsonl", next[40:])
	r.want("2026-12-24 t1/m x 11/11")
	if mark := r.mark(); mark.Offset != int64(len(answer("m1", "x", at, 1, 1))+len(next)) {
		t.Errorf("offset = %d", mark.Offset)
	}
}

func (r *countRig) mark() fileMark {
	r.t.Helper()
	file := r.c.read(r.now)
	if len(file.Files) != 1 {
		r.t.Fatalf("%d files remembered, want 1", len(file.Files))
	}
	for _, mark := range file.Files {
		return *mark
	}

	return fileMark{}
}

func TestATruncatedOrReplacedFileIsReadAgainAndCountedOnce(t *testing.T) {
	r := newCountRig(t)
	at := noon.Add(time.Minute)
	r.write("p/a.jsonl", answer("m1", "x", at, 1, 1), answer("m2", "x", at, 2, 2))
	r.want("2026-12-24 t1/m x 3/3")
	r.write("p/a.jsonl", answer("m1", "x", at, 1, 1)) // shorter
	r.want("2026-12-24 t1/m x 3/3")
	r.write("p/a.jsonl", answer("m1", "x", at, 1, 1), answer("m3", "x", at, 4, 4), answer("m4", "x", at, 8, 8)) // longer, another file
	r.want("2026-12-24 t1/m x 15/15")
	if err := os.Remove(r.file("p/a.jsonl")); err != nil {
		t.Fatal(err)
	}
	r.want("2026-12-24 t1/m x 15/15")
	if n := len(r.c.read(r.now).Files); n != 0 {
		t.Errorf("%d files remembered after the only one went", n)
	}
}

func TestLinesGoToWhatTheFolderHeldWhenTheyWereWritten(t *testing.T) {
	r := newCountRig(t)
	r.history(func(f *UsageFile) {
		for minutes, holder := range map[int]string{10: "t2/m"} {
			f.LookedAt = noon.Add(time.Duration(minutes) * time.Minute)
			f.Note(f.LookedAt, map[string]string{r.dir: holder})
		}
		f.LookedAt = noon.Add(20 * time.Minute)
		f.Note(f.LookedAt, nil) // given back to its owner
	})
	r.write("p/a.jsonl",
		answer("before the choice", "x", noon.Add(-time.Minute), 1000, 1000),
		answer("m1", "x", noon.Add(5*time.Minute), 1, 1),
		answer("m2", "x", noon.Add(15*time.Minute), 2, 2),
		answer("m3", "x", noon.Add(25*time.Minute), 4, 4))
	r.want("2026-12-24 t1/m x 1/1", "2026-12-24 t2/m x 2/2")
}

// A file's time comes from the kernel's coarse clock, a few milliseconds
// behind the one that wrote Since; a file finished long before is not opened.
func TestAFileWrittenAsTheChoiceWasMadeIsRead(t *testing.T) {
	r := newCountRig(t)
	r.write("p/a.jsonl", answer("m1", "x", noon.Add(time.Millisecond), 1, 1))
	r.write("p/old.jsonl", answer("m2", "x", noon.Add(time.Millisecond), 1000, 1000))
	for name, at := range map[string]time.Time{"p/a.jsonl": noon.Add(-4 * time.Millisecond), "p/old.jsonl": noon.Add(-time.Hour)} {
		if err := os.Chtimes(r.file(name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	r.want("2026-12-24 t1/m x 1/1")
}

func TestAHostileLineIsSkippedAndTheNextOneIsNot(t *testing.T) {
	at := noon.Add(time.Minute)
	good := answer("good", "x", at, 5, 5)
	usage := func(numbers string) string {
		return `{"timestamp":"2026-12-24T12:01:00Z","message":{"id":"bad","model":"x","usage":{` + numbers + `}}}` + "\n"
	}
	for name, line := range map[string]string{
		"not JSON":           `{"usage"` + "\n",
		"empty":              "\n\n\n",
		"binary":             "\x00\xff\"usage\"\x00\n",
		"deeply nested":      `{"usage":` + strings.Repeat("[", 200_000) + "\n",
		"negative":           usage(`"input_tokens":-5,"output_tokens":5`),
		"past any answer":    usage(`"input_tokens":9000000000000000000`),
		"past an integer":    usage(`"input_tokens":1e400`),
		"a string":           usage(`"input_tokens":"5"`),
		"nothing used":       usage(`"input_tokens":0`),
		"no id":              strings.Replace(usage(`"input_tokens":5`), `"id":"bad"`, `"id":""`, 1),
		"no time":            strings.Replace(usage(`"input_tokens":5`), "2026-12-24T12:01:00Z", "", 1),
		"tomorrow":           answer("bad", "x", noon.AddDate(0, 0, 1), 5, 5),
		"past the line size": `{"usage":"` + strings.Repeat("x", maxLine+100) + `"}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := newCountRig(t)
			r.write("p/a.jsonl", line, good)
			r.want("2026-12-24 t1/m x 5/5")
		})
	}
	t.Run("a model that cannot be printed", func(t *testing.T) {
		r := newCountRig(t)
		r.write("p/a.jsonl", answer("m1", "\x1b[31mred", at, 5, 5), answer("m2", strings.Repeat("x", 500), at, 1, 1))
		r.want("2026-12-24 t1/m other 6/6")
	})
}

// A line without an end is not read again on every pass once it is past any
// real line.
func TestAnEndlessLineIsLeftBehind(t *testing.T) {
	r := newCountRig(t)
	r.write("p/a.jsonl", answer("m1", "x", noon.Add(time.Minute), 1, 1), strings.Repeat("x", maxLine+10))
	r.want("2026-12-24 t1/m x 1/1")
	if mark := r.mark(); !mark.Skipping || mark.Offset < maxLine {
		t.Errorf("the mark after it: %+v", mark)
	}
	r.add("p/a.jsonl", "still the same line, \"usage\"\n"+answer("m2", "x", noon.Add(time.Minute), 2, 2))
	r.want("2026-12-24 t1/m x 3/3")
}

func TestAPassIsBoundedAndTheNextGoesOn(t *testing.T) {
	r := newCountRig(t)
	var lines []string
	for i := range 100 {
		lines = append(lines, answer(fmt.Sprint("m", i), "x", noon.Add(time.Minute), 1, 1))
	}
	r.write("p/a.jsonl", lines...)
	r.c.MaxBytes = int64(len(lines[0]) * 40)
	passes := 1
	for ; !r.pass(); passes++ {
		if passes > 10 {
			t.Fatal("the passes do not get to the end")
		}
	}
	if passes < 3 {
		t.Errorf("%d passes for 100 lines, 40 at a time", passes)
	}
	r.want("2026-12-24 t1/m x 100/100")

	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	r.add("p/a.jsonl", answer("new", "x", noon.Add(time.Minute), 1, 1))
	if done, _ := r.c.Count(stopped, r.now); done {
		t.Error("a pass told to stop says it got to the end")
	}
	r.want("2026-12-24 t1/m x 101/101")
}
