package sensor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
)

// A transcript is one JSON object per line, appended to while a session runs.
// Four things are read of a line that carries a usage block: the message's id,
// its model, the line's time and the usage numbers. Everything else -- the
// conversation, the paths, the titles -- is skipped by the decoder and never
// kept. (Shape read from the keys of a transcript of Claude Code 2.1, not its
// values, 2026-12-24.)

const (
	// maxLine is past any line worth decoding: an answer's line holds one
	// block of its text. The long ones carry pasted files and images.
	maxLine = 8 << 20
	// maxMessageTokens is per number: ten times the largest context there is.
	maxMessageTokens = 10_000_000
	// tailLen is how much text before a file's offset says it is still the
	// same file.
	tailLen = 64
)

// message is what is read of a line.
type message struct {
	id     string
	model  string
	at     time.Time
	tokens mesh.Tokens
}

// readMessage reads one line. ok is false for every line that says no usage,
// or says it in a way Claude Code does not.
func readMessage(line []byte) (m message, ok bool) {
	if !bytes.Contains(line, []byte(`"usage"`)) {
		return message{}, false
	}
	var entry struct {
		Timestamp time.Time `json:"timestamp"`
		Message   struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage struct {
				Input      int64 `json:"input_tokens"`
				Output     int64 `json:"output_tokens"`
				CacheRead  int64 `json:"cache_read_input_tokens"`
				CacheWrite int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &entry) != nil || entry.Message.ID == "" || entry.Timestamp.IsZero() {
		return message{}, false
	}
	u := entry.Message.Usage
	for _, n := range []int64{u.Input, u.Output, u.CacheRead, u.CacheWrite} {
		if n < 0 || n > maxMessageTokens {
			return message{}, false
		}
	}
	m = message{
		id: entry.Message.ID, model: entry.Message.Model, at: entry.Timestamp.UTC(),
		tokens: mesh.Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite},
	}
	if !mesh.ValidModelName(m.model) {
		m.model = mesh.OtherModel
	}

	return m, m.tokens.Total() > 0
}

// fileMark is how far one transcript has been read.
type fileMark struct {
	Offset int64 `json:"offset"`
	// Size and Mod are the file's when it was last read to its end: the same
	// ones mean there is nothing new, without opening it.
	Size int64 `json:"size"`
	Mod  int64 `json:"mod"`
	// Tail is a hash of the bytes just before Offset. Others there mean the
	// file was replaced, not appended to.
	Tail string `json:"tail,omitempty"`
	// Skipping: Offset is inside a line over maxLine.
	Skipping bool `json:"skipping,omitempty"`
}

// read goes on from the mark, giving each whole line to each, and answers
// whether it reached the end within budget. A last line without its end is
// left for the next time.
func (m *fileMark) read(ctx context.Context, path string, budget *int64, each func([]byte)) (bool, error) {
	file, err := platform.OpenRegular(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() < m.Offset || m.Tail != tailBefore(file, m.Offset) {
		*m = fileMark{}
	}
	if _, err := file.Seek(m.Offset, io.SeekStart); err != nil {
		return false, err
	}
	defer func() { m.Tail = tailBefore(file, m.Offset) }()

	in := bufio.NewReaderSize(file, 64<<10)
	var line []byte
	for *budget > 0 && ctx.Err() == nil {
		part, err := in.ReadSlice('\n')
		*budget -= int64(len(part))
		line = append(line, part...)
		if m.Skipping {
			// The rest of a line too long to take: passed over as it comes.
			m.Offset += int64(len(line))
			m.Skipping, line = err != nil, line[:0]
		}
		if err != nil && len(line) > maxLine {
			m.Offset, m.Skipping = m.Offset+int64(len(line)), true
			line = line[:0]
		}
		switch {
		case err == nil:
			if len(line) > 0 {
				each(line)
				m.Offset += int64(len(line))
				line = line[:0]
			}
		case errors.Is(err, bufio.ErrBufferFull):
			// More of the same line is coming.
		case errors.Is(err, io.EOF):
			m.Size, m.Mod = info.Size(), info.ModTime().UnixNano()

			return true, nil
		default:
			return false, err
		}
	}

	return false, nil
}

// tailBefore is the mark's fingerprint of what comes before offset; empty at
// the start of the file, or when it cannot be read.
func tailBefore(file *os.File, offset int64) string {
	from := max(0, offset-tailLen)
	tail := make([]byte, offset-from)
	if n, err := file.ReadAt(tail, from); n == 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return ""
	}

	return shortHash(tail)
}

// shortHash stands for a path or an id that must not be kept: enough of a
// SHA-256 that a machine's messages do not collide.
func shortHash(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:8])
}
