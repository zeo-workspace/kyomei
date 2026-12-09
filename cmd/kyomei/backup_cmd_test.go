package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lucascouts/kyomei/internal/vault"
)

// InMemoryBackups stands in for rclone and the storage behind it, shared by
// every CLI run of one test the way a real remote is.
type InMemoryBackups struct {
	objects map[string][]byte
}

func (r *InMemoryBackups) Put(_ context.Context, _, name string, data []byte) error {
	r.objects[name] = bytes.Clone(data)

	return nil
}

func (r *InMemoryBackups) List(context.Context, string) ([]string, error) {
	var names []string
	for name := range r.objects {
		names = append(names, name)
	}
	slices.Sort(names)

	return names, nil
}

func (r *InMemoryBackups) Get(_ context.Context, _, name string) ([]byte, error) {
	data, ok := r.objects[name]
	if !ok {
		return nil, errors.New("no such object")
	}

	return data, nil
}

func (r *InMemoryBackups) Delete(_ context.Context, _, name string) error {
	delete(r.objects, name)

	return nil
}

// The whole life of a backup through the CLI, ending where it matters: the
// machine is gone, and a new one restores the accounts, the member and an
// epoch the member will accept.
func TestBackupSetupRunDrillAndRestoreOnANewMachine(t *testing.T) {
	store := useVault(t, t.TempDir())
	if err := store.Update(context.Background(), func(st *vault.State) error {
		st.Upsert(vault.Account{AccountUUID: "a", Alias: "work", Email: "a@example.invalid", OAuth: cliOAuth("a"), Identity: cliIdentity("a", "a@example.invalid")})
		st.Epoch = 9
		st.Members = []vault.Member{{ID: "m-nei", Name: "nei", Code: "AAA-BBB", SignPub: []byte("s"), EncPub: []byte("e"), Accounts: []int{1}}}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pass := passphraseFile(t)
	remote := &InMemoryBackups{objects: map[string][]byte{}}
	cli := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := runWith(context.Background(), args, &stdout, &stderr, deps{backupRemote: remote})

		return code, stdout.String(), stderr.String()
	}

	if code, _, stderr := cli("backup"); code != exitError || !strings.Contains(stderr, "backup setup") {
		t.Errorf("backup before setup exit %d, want 1 naming the setup: %s", code, stderr)
	}
	code, stdout, stderr := cli("backup", "setup", "--to", "fake:kyomei", "--passphrase-file", pass, "--keep", "3")
	if code != exitActed || len(remote.objects) != 1 {
		t.Fatalf("setup exit %d with %d objects: %s", code, len(remote.objects), stderr)
	}
	object := strings.TrimSpace(stdout)
	if _, ok := remote.objects[object]; !ok {
		t.Fatalf("setup printed %q, which is not on the remote", object)
	}
	if !strings.Contains(stderr, "passphrase") {
		t.Errorf("setup does not tell the operator to keep the passphrase off this machine: %s", stderr)
	}
	if code, _, _ := cli("backup"); code != exitNothing {
		t.Errorf("backup of an unchanged vault exit %d, want 2", code)
	}
	if code, _, _ := cli("backup", "--force"); code != exitActed {
		t.Errorf("backup --force exit %d, want 0", code)
	}

	var status backupStatusView
	_, stdout, _ = cli("backup", "status", "--json")
	if err := json.Unmarshal([]byte(stdout), &status); err != nil || !status.Configured || status.Remote != "fake:kyomei" ||
		status.Keep != 3 || status.LastBackupAt == nil || !status.Current || status.LastDrillAt != nil {
		t.Fatalf("status = %s (%v)", stdout, err)
	}
	if code, _, stderr := cli("backup", "drill"); code != exitActed {
		t.Fatalf("drill exit %d: %s", code, stderr)
	}
	_, stdout, _ = cli("backup", "status", "--json")
	if _ = json.Unmarshal([]byte(stdout), &status); status.LastDrillAt == nil {
		t.Errorf("status after a drill has no drill date: %s", stdout)
	}

	// The machine is lost. All that is left is the remote and the passphrase.
	names, _ := remote.List(context.Background(), "")
	file := filepath.Join(t.TempDir(), "newest.json")
	if err := os.WriteFile(file, remote.objects[names[len(names)-1]], 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := useVault(t, t.TempDir())
	code, stdout, stderr = cli("restore", file, "--passphrase-file", pass)
	if code != exitActed || stdout != "1\tadded\ta@example.invalid\n" {
		t.Fatalf("restore exit %d, stdout %q: %s", code, stdout, stderr)
	}
	state, err := fresh.Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.Epoch != 9 {
		t.Errorf("epoch on the new machine = %d, want 9: its members refuse anything lower", state.Epoch)
	}
	if nei := state.FindMember("m-nei"); nei == nil || !slices.Equal(nei.Accounts, []int{1}) {
		t.Errorf("the member on the new machine = %+v", nei)
	}
	if !state.Accounts[0].HasRefreshToken() {
		t.Error("the restored account cannot renew")
	}

	if code, _, _ := cli("backup", "off"); code != exitNothing {
		t.Errorf("backup off on a machine with no backup configured exit %d, want 2", code)
	}
}

func TestBackupOffStopsIt(t *testing.T) {
	useVault(t, t.TempDir())
	remote := &InMemoryBackups{objects: map[string][]byte{}}
	cli := func(args ...string) int {
		var stdout, stderr bytes.Buffer

		return runWith(context.Background(), args, &stdout, &stderr, deps{backupRemote: remote})
	}
	if code := cli("backup", "setup", "--to", "fake:kyomei", "--passphrase-file", passphraseFile(t)); code != exitActed {
		t.Fatalf("setup exit %d", code)
	}
	if code := cli("backup", "off"); code != exitActed {
		t.Errorf("off exit %d, want 0", code)
	}
	if code := cli("backup", "--force"); code != exitError {
		t.Errorf("backup after off exit %d, want 1", code)
	}
}
