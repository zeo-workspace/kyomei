//go:build unix

package sensor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOnlyRegularFilesUnderTheFolderAreRead(t *testing.T) {
	r := newCountRig(t)
	at := noon.Add(time.Minute)
	r.write("p/a.jsonl", answer("m1", "x", at, 1, 1))
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outside, []byte(answer("m2", "x", at, 1000, 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, r.file("p/link.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), r.file("linked")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(r.file("p/pipe.jsonl"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.want("2026-12-24 t1/m x 1/1")
}
