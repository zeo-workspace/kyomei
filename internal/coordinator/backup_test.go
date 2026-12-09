package coordinator

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

// InMemoryRemote stands in for rclone and the storage behind it.
type InMemoryRemote struct {
	objects map[string][]byte
	puts    int
	// failPut refuses uploads; truncate stores half of what it is given,
	// like a remote that drops a connection and reports success.
	failPut  error
	truncate bool
}

func (r *InMemoryRemote) Put(_ context.Context, _, name string, data []byte) error {
	if r.failPut != nil {
		return r.failPut
	}
	if r.objects == nil {
		r.objects = map[string][]byte{}
	}
	if r.truncate {
		data = data[:len(data)/2]
	}
	r.objects[name] = bytes.Clone(data)
	r.puts++

	return nil
}

func (r *InMemoryRemote) List(context.Context, string) ([]string, error) {
	names := make([]string, 0, len(r.objects))
	for name := range r.objects {
		names = append(names, name)
	}

	return names, nil
}

func (r *InMemoryRemote) Get(_ context.Context, _, name string) ([]byte, error) {
	data, ok := r.objects[name]
	if !ok {
		return nil, errors.New("no such object")
	}

	return data, nil
}

func (r *InMemoryRemote) Delete(_ context.Context, _, name string) error {
	delete(r.objects, name)

	return nil
}

func (r *InMemoryRemote) backups() []string {
	var names []string
	for name := range r.objects {
		if strings.HasPrefix(name, "kyomei-backup-") {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	return names
}

const backupPassphrase = "correct horse battery staple"

// backupFixture is a vault with one account, a configured backup and a clock
// that moves a minute per reading, like one renewal check after another.
type backupFixture struct {
	*fixture
	backup *Backup
	remote *InMemoryRemote
}

func newBackupFixture(t *testing.T, keep int) *backupFixture {
	t.Helper()
	f := newFixture(t)
	if _, _, err := f.keyring.Adopt(context.Background(), f.login(t, "scratch", 8*time.Hour), "work", false); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(f.root, "backup.pass")
	if err := os.WriteFile(pass, []byte(backupPassphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &InMemoryRemote{}
	tick := 0
	b := &Backup{
		Store: f.keyring.Store, File: &BackupStore{Path: filepath.Join(f.root, "data", "backup.json")}, Remote: remote,
		Now: func() time.Time { tick++; return testNow.Add(time.Duration(tick) * time.Minute) },
	}
	if err := b.Configure(context.Background(), BackupConfig{Remote: "fake:kyomei", Keep: keep, PassphraseFile: pass}); err != nil {
		t.Fatal(err)
	}

	return &backupFixture{fixture: f, backup: b, remote: remote}
}

// renew stands in for a renewal: the account's tokens change.
func (f *backupFixture) renew(t *testing.T, fill string) {
	t.Helper()
	if err := f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		st.Accounts[0].OAuth = bytes.ReplaceAll(st.Accounts[0].OAuth, []byte("sk-ant-ort01-"), []byte("sk-ant-ort01-"+fill))

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestABackupIsOffUntilConfigured(t *testing.T) {
	f := newFixture(t)
	b := &Backup{Store: f.keyring.Store, File: &BackupStore{Path: filepath.Join(f.root, "backup.json")}, Remote: &InMemoryRemote{}, Now: time.Now}
	if _, err := b.Run(context.Background(), false); !errors.Is(err, ErrBackupOff) {
		t.Errorf("err = %v, want ErrBackupOff", err)
	}
}

// The reason the backup follows renewals instead of a daily timer: a refresh
// token is single-use, so yesterday's copy restores a dead login.
func TestABackupFollowsEachRenewalAndNothingElse(t *testing.T) {
	f := newBackupFixture(t, 5)
	ctx := context.Background()
	first, err := f.backup.Run(ctx, false)
	if err != nil || first.Skipped || first.Object == "" {
		t.Fatalf("first run = %+v, %v", first, err)
	}
	file := f.remote.objects[first.Object]
	if bytes.Contains(file, []byte("sk-ant-")) {
		t.Fatal("the uploaded backup holds a token in clear")
	}
	bundle, err := vault.OpenBundle([]byte(backupPassphrase), file)
	if err != nil || bundle.Kind != vault.ExportBackup || len(bundle.Accounts) != 1 {
		t.Fatalf("the uploaded backup = %+v, %v", bundle, err)
	}

	again, err := f.backup.Run(ctx, false)
	if err != nil || !again.Skipped || f.remote.puts != 1 {
		t.Errorf("an unchanged vault was backed up again: %+v, %v, %d uploads", again, err, f.remote.puts)
	}
	f.renew(t, "x")
	after, err := f.backup.Run(ctx, false)
	if err != nil || after.Skipped || after.Object == first.Object {
		t.Errorf("after a renewal: %+v, %v", after, err)
	}
	forced, err := f.backup.Run(ctx, true)
	if err != nil || forced.Skipped {
		t.Errorf("a forced run was skipped: %+v, %v", forced, err)
	}
	status, _ := f.backup.File.Read()
	if status.Status.LastBackupAt == nil || status.Status.LastObject != forced.Object || status.Status.LastError != "" {
		t.Errorf("status = %+v", status.Status)
	}
}

func TestOldBackupsArePrunedAndNothingElseIsTouched(t *testing.T) {
	f := newBackupFixture(t, 2)
	f.remote.objects = map[string][]byte{"family-photos.zip": []byte("not ours"), "kyomei-backup-notes.txt": []byte("not ours either")}
	var made []string
	for _, fill := range []string{"", "a", "b", "c"} {
		if fill != "" {
			f.renew(t, fill)
		}
		r, err := f.backup.Run(context.Background(), false)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, r.Object)
	}
	var ours []string
	for _, name := range f.remote.backups() {
		if strings.HasSuffix(name, ".json") {
			ours = append(ours, name)
		}
	}
	if !slices.Equal(ours, made[2:]) {
		t.Errorf("kept %v, want the two newest %v", ours, made[2:])
	}
	for _, foreign := range []string{"family-photos.zip", "kyomei-backup-notes.txt"} {
		if _, ok := f.remote.objects[foreign]; !ok {
			t.Errorf("%s, which kyomei did not write, was deleted", foreign)
		}
	}
}

func TestAFailedBackupIsRecordedAndRetried(t *testing.T) {
	f := newBackupFixture(t, 5)
	ctx := context.Background()
	f.remote.failPut = errors.New("quota exceeded")
	if _, err := f.backup.Run(ctx, false); err == nil {
		t.Fatal("a refused upload reported success")
	}
	file, _ := f.backup.File.Read()
	if !strings.Contains(file.Status.LastError, "quota exceeded") || file.Status.LastBackupAt != nil {
		t.Errorf("status after a failure = %+v", file.Status)
	}
	f.remote.failPut = nil
	r, err := f.backup.Run(ctx, false)
	if err != nil || r.Skipped {
		t.Fatalf("the retry = %+v, %v", r, err)
	}
	if file, _ = f.backup.File.Read(); file.Status.LastError != "" {
		t.Errorf("the error outlived a success: %+v", file.Status)
	}
}

// An upload the remote accepted but did not keep whole is not a backup.
func TestABackupIsReadBackBeforeItCounts(t *testing.T) {
	f := newBackupFixture(t, 5)
	f.remote.truncate = true
	if _, err := f.backup.Run(context.Background(), false); err == nil {
		t.Fatal("a truncated upload counted as a backup")
	}
	if file, _ := f.backup.File.Read(); file.Status.LastBackupAt != nil {
		t.Error("a truncated upload was recorded as the last backup")
	}
}

func TestAPassphraseFileOthersCanReadIsRefused(t *testing.T) {
	f := newBackupFixture(t, 5)
	file, _ := f.backup.File.Read()
	if err := os.Chmod(file.Config.PassphraseFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.backup.Run(context.Background(), false); err == nil || f.remote.puts != 0 {
		t.Errorf("a world-readable passphrase file was used: %v, %d uploads", err, f.remote.puts)
	}
}

// A backup never restored proves nothing (ROADMAP 3.3): the drill downloads
// the newest one, opens it, restores it into a scratch vault and dates it.
func TestTheDrillRestoresTheNewestBackupAndDatesIt(t *testing.T) {
	f := newBackupFixture(t, 5)
	ctx := context.Background()
	if _, err := f.backup.Drill(ctx); err == nil {
		t.Error("a drill with no backup succeeded")
	}
	made, err := f.backup.Run(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	drill, err := f.backup.Drill(ctx)
	if err != nil || drill.Object != made.Object || drill.Accounts != 1 || !drill.Current {
		t.Fatalf("drill = %+v, %v", drill, err)
	}
	if file, _ := f.backup.File.Read(); file.Status.LastDrillAt == nil || file.Status.LastDrillObject != made.Object {
		t.Errorf("the drill was not dated: %+v", file.Status)
	}
	// The vault moved on: the newest backup opens, and is behind.
	f.renew(t, "x")
	if drill, err = f.backup.Drill(ctx); err != nil || drill.Current {
		t.Errorf("drill of a backup behind the vault = %+v, %v; want Current false", drill, err)
	}
	// A passphrase that does not open it is the failure the drill exists for.
	file, _ := f.backup.File.Read()
	_ = os.WriteFile(file.Config.PassphraseFile, []byte("a different passphrase\n"), 0o600)
	before := *file.Status.LastDrillAt
	if _, err := f.backup.Drill(ctx); !errors.Is(err, vault.ErrWrongPassphrase) {
		t.Errorf("err = %v, want ErrWrongPassphrase", err)
	}
	if file, _ = f.backup.File.Read(); !file.Status.LastDrillAt.Equal(before) {
		t.Error("a failed drill moved the drill date")
	}
}

func TestTheRenewalCheckBacksUpWhatChanged(t *testing.T) {
	s := newServed(t)
	pass := filepath.Join(s.f.root, "backup.pass")
	_ = os.WriteFile(pass, []byte(backupPassphrase+"\n"), 0o600)
	remote := &InMemoryRemote{}
	s.server.Backup = &Backup{Store: s.f.keyring.Store, File: &BackupStore{Path: filepath.Join(s.f.root, "backup.json")}, Remote: remote, Now: time.Now}
	// Off: the check must not fail or upload.
	s.server.CheckOnce(context.Background())
	if remote.puts != 0 {
		t.Fatal("an unconfigured backup uploaded")
	}
	if err := s.server.Backup.Configure(context.Background(), BackupConfig{Remote: "fake:kyomei", Keep: 3, PassphraseFile: pass}); err != nil {
		t.Fatal(err)
	}
	s.server.CheckOnce(context.Background())
	s.server.CheckOnce(context.Background())
	if remote.puts != 1 {
		t.Errorf("two checks of an unchanged vault made %d uploads, want 1", remote.puts)
	}
	s.approve(t, 1)
	s.server.CheckOnce(context.Background())
	if remote.puts != 2 {
		t.Errorf("a new member did not trigger a backup: %d uploads", remote.puts)
	}
}
