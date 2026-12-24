package sensor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
)

const (
	countVersion = 1

	// openDays is how many days, today included, still take lines once they
	// have been read whole. While a day is open its message ids are
	// remembered, so that a message that is in several lines and files counts
	// once; a copy made later repeats the old times, and its day is closed.
	openDays = 7
	// keepDays is how long the totals stay: as long as a coordinator keeps
	// what a member reports.
	keepDays = mesh.ReportDays

	// passBytes bounds one pass's reading. A machine's transcripts are
	// gigabytes the first time and next to nothing after it.
	passBytes = 64 << 20
	// maxMessages bounds the ids remembered: a week of a very busy machine.
	maxMessages = 200_000
	// maxDayBuckets bounds a day's rows; the models past it are added up.
	maxDayBuckets = 64
	// clockSkew is how far a line's time, or a file's, may be from this clock.
	clockSkew = 5 * time.Minute
)

// Counter adds up the tokens the transcripts of this machine's folders say
// each account used. It keeps where it stopped in each, so a pass reads only
// what is new.
type Counter struct {
	Usage *UsageStore
	// Path is the count file: totals, offsets and hashes, all of which can be
	// made again from the transcripts.
	Path string

	// MaxBytes and MaxMessages bound a pass and the file; zero is the
	// default. Wait is how long to wait for a pass another kyomei is making.
	MaxBytes    int64
	MaxMessages int
	Wait        time.Duration
}

// countFile is the count file's content. No path, id or text is in it: files
// and messages are named by a hash.
type countFile struct {
	Version int                  `json:"version"`
	Files   map[string]*fileMark `json:"files"`
	Days    map[string]*dayCount `json:"days"`
	// Closed is the last day that takes no more lines.
	Closed string `json:"closed"`
}

type dayCount struct {
	Rows []*bucket `json:"rows"`
}

// bucket is what one account used of one model on one day.
type bucket struct {
	Holder string `json:"holder"`
	Model  string `json:"model"`
	mesh.Tokens
	// Seen are the messages counted, while the day is open.
	Seen map[string]mesh.Tokens `json:"seen,omitempty"`
}

// UsageTotal is one row of the count.
type UsageTotal struct {
	Day    string
	Holder string
	Model  string
	mesh.Tokens
}

// read answers the count file; one that is absent, damaged or of another
// kyomei starts over with the days still open.
func (c *Counter) read(now time.Time) *countFile {
	file := &countFile{}
	raw, err := platform.ReadFileIfRegular(c.Path)
	if err != nil || json.Unmarshal(raw, file) != nil || file.Version != countVersion || !file.whole() {
		file = &countFile{Version: countVersion, Closed: day(now.AddDate(0, 0, -openDays))}
	}
	if file.Files == nil {
		file.Files = map[string]*fileMark{}
	}
	if file.Days == nil {
		file.Days = map[string]*dayCount{}
	}

	return file
}

func (f *countFile) whole() bool {
	for _, mark := range f.Files {
		if mark == nil || mark.Offset < 0 {
			return false
		}
	}
	for _, d := range f.Days {
		if d == nil || slices.Contains(d.Rows, nil) {
			return false
		}
	}

	return true
}

func (f *countFile) messages() int {
	n := 0
	for _, d := range f.Days {
		for _, row := range d.Rows {
			n += len(row.Seen)
		}
	}

	return n
}

func day(at time.Time) string { return at.UTC().Format(time.DateOnly) }

// Count makes one pass and answers whether it reached the end of every
// transcript; when not, the next one goes on from there. It does nothing
// while counting is off, or while another kyomei counts.
func (c *Counter) Count(ctx context.Context, now time.Time) (bool, error) {
	usage, err := c.Usage.Read()
	if err != nil || !usage.Enabled {
		return err == nil, err
	}
	done := false
	err = updatePrivate(ctx, c.Path, c.Wait, func() (any, error) {
		// Again, after what may have been a wait: a folder swapped meanwhile
		// must not have its new lines counted for the old account.
		if usage, err = c.Usage.Read(); err != nil || !usage.Enabled {
			return nil, err
		}
		p := newPass(c, usage, now)
		done = p.run(ctx)

		return p.file, nil
	})
	if errors.Is(err, platform.ErrLockTimeout) {
		return false, nil
	}

	return done && err == nil, err
}

// Totals answers what is counted so far, by day, holder and model.
func (c *Counter) Totals() ([]UsageTotal, error) {
	raw, err := platform.ReadFileIfRegular(c.Path)
	if err != nil || raw == nil {
		return nil, err
	}
	var rows []UsageTotal
	for name, d := range c.read(time.Time{}).Days {
		for _, row := range d.Rows {
			rows = append(rows, UsageTotal{Day: name, Holder: row.Holder, Model: row.Model, Tokens: row.Tokens})
		}
	}
	slices.SortFunc(rows, func(a, b UsageTotal) int {
		return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(a.Holder, b.Holder), cmp.Compare(a.Model, b.Model))
	})

	return rows, nil
}

// pass is one run over the transcripts.
type pass struct {
	usage *UsageFile
	file  *countFile
	now   time.Time
	// seen finds the row a message is already counted in.
	seen        map[string]*bucket
	budget      int64
	maxMessages int
}

func newPass(c *Counter, usage *UsageFile, now time.Time) *pass {
	p := &pass{
		usage: usage, file: c.read(now), now: now, seen: map[string]*bucket{},
		budget: cmp.Or(c.MaxBytes, passBytes), maxMessages: cmp.Or(c.MaxMessages, maxMessages),
	}
	for _, d := range p.file.Days {
		for _, row := range d.Rows {
			for id := range row.Seen {
				p.seen[id] = row
			}
		}
	}

	return p
}

func (p *pass) run(ctx context.Context) bool {
	done, found := true, map[string]bool{}
	for _, dir := range slices.Sorted(maps.Keys(p.usage.Held)) {
		// Neither a linked folder nor a linked file is followed: what it leads
		// to is some other folder's.
		_ = filepath.WalkDir(filepath.Join(dir, "projects"), func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil || p.budget <= 0 {
				done = false

				return fs.SkipAll
			}
			if err != nil || !entry.Type().IsRegular() || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			key := shortHash([]byte(path))
			found[key] = true
			if !p.transcript(ctx, dir, path, key, entry) {
				done = false
			}

			return nil
		})
	}
	if done {
		maps.DeleteFunc(p.file.Files, func(key string, _ *fileMark) bool { return !found[key] })
		p.close(day(p.now.AddDate(0, 0, -openDays)))
	}
	oldest := day(p.now.AddDate(0, 0, -(keepDays - 1)))
	maps.DeleteFunc(p.file.Days, func(name string, _ *dayCount) bool { return name < oldest })

	return done
}

// transcript reads what is new in one file, and answers whether that was all
// of it. One that cannot be read holds nothing up.
func (p *pass) transcript(ctx context.Context, dir, path, key string, entry fs.DirEntry) bool {
	info, err := entry.Info()
	if err != nil {
		return true
	}
	mark := p.file.Files[key]
	if mark == nil {
		if info.ModTime().Before(p.usage.Since.Add(-clockSkew)) {
			return true
		}
		mark = &fileMark{}
		p.file.Files[key] = mark
	}
	if mark.Size == info.Size() && mark.Mod == info.ModTime().UnixNano() {
		return true
	}
	whole, err := mark.read(ctx, path, &p.budget, func(line []byte) { p.count(dir, line) })

	return whole || err != nil
}

func (p *pass) count(dir string, line []byte) {
	m, ok := readMessage(line)
	if !ok || m.at.Before(p.usage.Since) || m.at.After(p.now.Add(clockSkew)) || day(m.at) <= p.file.Closed {
		return
	}
	holder, counted := p.usage.HolderAt(dir, m.at)
	if !counted {
		return
	}
	id := shortHash([]byte(m.id))
	row := p.seen[id]
	if row == nil {
		if len(p.seen) >= p.maxMessages {
			// Never reached by people. The oldest day gives its ids up, and
			// takes no more lines: a count that is short, not one that is
			// double.
			p.close(slices.Min(slices.Collect(p.openDays())))
			if day(m.at) <= p.file.Closed {
				return
			}
		}
		row = p.row(day(m.at), holder, m.model)
		p.seen[id] = row
	}
	// The lines of one message repeat its numbers, the first ones with the
	// output so far: the largest of each is the message's.
	was := row.Seen[id]
	now := mesh.Tokens{
		Input: max(was.Input, m.tokens.Input), Output: max(was.Output, m.tokens.Output),
		CacheRead: max(was.CacheRead, m.tokens.CacheRead), CacheWrite: max(was.CacheWrite, m.tokens.CacheWrite),
	}
	row.Seen[id] = now
	row.Tokens = row.Plus(mesh.Tokens{
		Input: now.Input - was.Input, Output: now.Output - was.Output,
		CacheRead: now.CacheRead - was.CacheRead, CacheWrite: now.CacheWrite - was.CacheWrite,
	})
}

// row finds or makes the row of a day; past maxDayBuckets the model's name is
// given up, never the numbers.
func (p *pass) row(name, holder, model string) *bucket {
	d := p.file.Days[name]
	if d == nil {
		d = &dayCount{}
		p.file.Days[name] = d
	}
	find := func(model string) *bucket {
		for _, row := range d.Rows {
			if row.Holder == holder && row.Model == model {
				return row
			}
		}

		return nil
	}
	row := find(model)
	if row == nil && len(d.Rows) >= maxDayBuckets {
		model = mesh.OtherModel
		row = find(model)
	}
	if row == nil {
		row = &bucket{Holder: holder, Model: model}
		d.Rows = append(d.Rows, row)
	}
	if row.Seen == nil {
		row.Seen = map[string]mesh.Tokens{}
	}

	return row
}

// openDays are the days whose messages are still remembered.
func (p *pass) openDays() func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for name, d := range p.file.Days {
			if slices.ContainsFunc(d.Rows, func(row *bucket) bool { return len(row.Seen) > 0 }) && !yield(name) {
				return
			}
		}
	}
}

// close ends every day up to last: its totals stay, its ids go.
func (p *pass) close(last string) {
	if last <= p.file.Closed {
		return
	}
	p.file.Closed = last
	for name, d := range p.file.Days {
		if name > last {
			continue
		}
		for _, row := range d.Rows {
			for id := range row.Seen {
				delete(p.seen, id)
			}
			row.Seen = nil
		}
	}
}
