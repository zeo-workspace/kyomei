package platform

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// The real rclone against its local backend: a directory is a remote like any
// other to it, so this exercises the exact commands a cloud remote gets.
func TestRcloneStoresListsReadsAndDeletes(t *testing.T) {
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Skip("rclone is not installed; the commands kyomei runs through it are not exercised")
	}
	t.Setenv("RCLONE_CONFIG", filepath.Join(t.TempDir(), "rclone.conf"))
	remote := filepath.Join(t.TempDir(), "backups", "kyomei")
	r := &Rclone{Command: "rclone"}
	ctx := context.Background()

	// A remote directory that does not exist yet lists as empty.
	if names, err := r.List(ctx, remote); err != nil || len(names) != 0 {
		t.Fatalf("list of a missing directory = %v, %v", names, err)
	}
	if err := r.Put(ctx, remote, "one.json", []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := r.Put(ctx, remote, "two.json", []byte("second")); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(remote, "a-directory"), 0o755)
	names, err := r.List(ctx, remote)
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{"one.json", "two.json"}) {
		t.Fatalf("list = %v, %v; want the two files and not the directory", names, err)
	}
	got, err := r.Get(ctx, remote, "two.json")
	if err != nil || !bytes.Equal(got, []byte("second")) {
		t.Fatalf("get = %q, %v", got, err)
	}
	if err := r.Delete(ctx, remote, "one.json"); err != nil {
		t.Fatal(err)
	}
	if names, _ := r.List(ctx, remote); !slices.Equal(names, []string{"two.json"}) {
		t.Errorf("after delete, list = %v", names)
	}
	if _, err := r.Get(ctx, remote, "one.json"); err == nil {
		t.Error("reading a deleted object succeeded")
	}
}

func TestARemoteThatLooksLikeAFlagIsRefused(t *testing.T) {
	for _, bad := range []string{"", "-rf", "--config=/tmp/x", " "} {
		if ValidRemote(bad) == nil {
			t.Errorf("remote %q accepted", bad)
		}
	}
	for _, good := range []string{"gdrive:kyomei", "b2:bucket/kyomei", "/mnt/backup/kyomei"} {
		if err := ValidRemote(good); err != nil {
			t.Errorf("remote %q refused: %v", good, err)
		}
	}
}
