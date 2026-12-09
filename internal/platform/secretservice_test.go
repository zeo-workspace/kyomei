package platform

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

// privateBus starts a dbus-daemon of its own and answers its address: the
// tests never touch the session bus, and so never the operator's keyring.
func privateBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon is not installed; the Secret Service client is not exercised on a bus")
	}
	// A socket path is at most 108 bytes, and a build sandbox's temporary
	// directory alone can be longer: the bus gets a short directory of its own.
	dir, err := os.MkdirTemp("/tmp", "kyb")
	if err != nil {
		t.Skipf("no short directory for a bus socket: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1", "--address=unix:dir="+dir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		// A sandbox that lets no bus start is not a defect of the client.
		t.Skipf("dbus-daemon did not start here (%v); the Secret Service client is not exercised on a bus", err)
	}

	return strings.TrimSpace(line)
}

// FakeSecretService stands in for gnome-keyring, KWallet's ksecretd or oo7:
// the parts of org.freedesktop.secrets that kyomei calls, on a private bus.
type FakeSecretService struct {
	conn *dbus.Conn
	mu   sync.Mutex
	// locked makes the default collection and every item need a prompt.
	locked bool
	items  map[dbus.ObjectPath]*fakeSecretItem
	next   int
}

type fakeSecretItem struct {
	owner  *FakeSecretService
	path   dbus.ObjectPath
	label  string
	attrs  map[string]string
	secret []byte
}

const (
	fakeCollection = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
	fakeSession    = dbus.ObjectPath("/org/freedesktop/secrets/session/s1")
	fakePrompt     = dbus.ObjectPath("/org/freedesktop/secrets/prompt/p1")
)

func startFakeSecretService(t *testing.T, addr string) *FakeSecretService {
	t.Helper()
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f := &FakeSecretService{conn: conn, items: map[dbus.ObjectPath]*fakeSecretItem{}}
	if err := conn.Export(f, "/org/freedesktop/secrets", "org.freedesktop.Secret.Service"); err != nil {
		t.Fatal(err)
	}
	if err := conn.Export(fakeDefaultCollection{f}, fakeCollection, "org.freedesktop.Secret.Collection"); err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName("org.freedesktop.secrets", dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("taking the name: %v, %v", reply, err)
	}

	return f
}

func (f *FakeSecretService) OpenSession(algorithm string, _ dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	if algorithm != "plain" {
		return dbus.Variant{}, "/", dbus.NewError("org.freedesktop.DBus.Error.NotSupported", nil)
	}

	return dbus.MakeVariant(""), fakeSession, nil
}

func (f *FakeSecretService) SearchItems(attrs map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := []dbus.ObjectPath{}
	for path, item := range f.items {
		match := true
		for k, v := range attrs {
			match = match && item.attrs[k] == v
		}
		if match {
			found = append(found, path)
		}
	}
	if f.locked {
		return []dbus.ObjectPath{}, found, nil
	}

	return found, []dbus.ObjectPath{}, nil
}

func (f *FakeSecretService) Unlock(objects []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locked {
		// A real service would now wait for the user to answer the prompt.
		return []dbus.ObjectPath{}, fakePrompt, nil
	}

	return objects, "/", nil
}

type fakeDefaultCollection struct{ f *FakeSecretService }

func (c fakeDefaultCollection) CreateItem(props map[string]dbus.Variant, secret secretStruct, replace bool) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	f := c.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.locked {
		return "/", "/", dbus.NewError("org.freedesktop.Secret.Error.IsLocked", nil)
	}
	if secret.Session != fakeSession {
		return "/", "/", dbus.NewError("org.freedesktop.Secret.Error.NoSession", nil)
	}
	attrs, _ := props["org.freedesktop.Secret.Item.Attributes"].Value().(map[string]string)
	label, _ := props["org.freedesktop.Secret.Item.Label"].Value().(string)
	if replace {
		for path, item := range f.items {
			if fmt.Sprint(item.attrs) == fmt.Sprint(attrs) {
				item.label, item.secret = label, secret.Value

				return path, "/", nil
			}
		}
	}
	f.next++
	item := &fakeSecretItem{owner: f, path: dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/secrets/collection/login/%d", f.next)), label: label, attrs: attrs, secret: secret.Value}
	f.items[item.path] = item
	if err := f.conn.Export(item, item.path, "org.freedesktop.Secret.Item"); err != nil {
		return "/", "/", dbus.MakeFailedError(err)
	}

	return item.path, "/", nil
}

func (i *fakeSecretItem) GetSecret(session dbus.ObjectPath) (secretStruct, *dbus.Error) {
	i.owner.mu.Lock()
	defer i.owner.mu.Unlock()
	if i.owner.locked {
		return secretStruct{}, dbus.NewError("org.freedesktop.Secret.Error.IsLocked", nil)
	}

	return secretStruct{Session: session, Parameters: []byte{}, Value: i.secret, ContentType: "application/json"}, nil
}

func (i *fakeSecretItem) Delete() (dbus.ObjectPath, *dbus.Error) {
	i.owner.mu.Lock()
	defer i.owner.mu.Unlock()
	delete(i.owner.items, i.path)

	return "/", nil
}

func secretsOn(addr string) *SecretService {
	return &SecretService{Getenv: func(k string) string {
		if k == "DBUS_SESSION_BUS_ADDRESS" {
			return addr
		}

		return ""
	}}
}

var memberAttrs = map[string]string{"service": "kyomei", "kind": "member", "member": "m1"}

func TestASecretIsStoredReadReplacedAndDeleted(t *testing.T) {
	addr := privateBus(t)
	fake := startFakeSecretService(t, addr)
	s, ctx := secretsOn(addr), context.Background()

	if _, err := s.Get(ctx, memberAttrs); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("get before put: err = %v, want ErrSecretNotFound", err)
	}
	if err := s.Put(ctx, "kyomei team member (example)", memberAttrs, []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, memberAttrs); err != nil || string(got) != `{"v":1}` {
		t.Fatalf("get = %q, %v", got, err)
	}
	// Another member's attributes do not find it.
	if _, err := s.Get(ctx, map[string]string{"service": "kyomei", "kind": "member", "member": "m2"}); !errors.Is(err, ErrSecretNotFound) {
		t.Errorf("another member's lookup: err = %v, want ErrSecretNotFound", err)
	}
	// A second put replaces; it does not pile up items.
	if err := s.Put(ctx, "kyomei team member (example)", memberAttrs, []byte(`{"v":2}`)); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, memberAttrs)
	fake.mu.Lock()
	if string(got) != `{"v":2}` || len(fake.items) != 1 {
		t.Errorf("after a second put: %q in %d item(s), want the new value in one", got, len(fake.items))
	}
	for _, item := range fake.items {
		if item.label != "kyomei team member (example)" {
			t.Errorf("label = %q", item.label)
		}
	}
	fake.mu.Unlock()
	if err := s.Delete(ctx, memberAttrs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, memberAttrs); !errors.Is(err, ErrSecretNotFound) {
		t.Errorf("get after delete: err = %v", err)
	}
	if err := s.Delete(ctx, memberAttrs); err != nil {
		t.Errorf("deleting what is not there: %v", err)
	}
}

// A locked keyring is its own answer: the caller waits for the session to
// unlock it, and must never read it as "no such secret" and make a new one.
func TestALockedKeyringIsNotAMissingSecret(t *testing.T) {
	addr := privateBus(t)
	fake := startFakeSecretService(t, addr)
	s, ctx := secretsOn(addr), context.Background()
	if err := s.Put(ctx, "x", memberAttrs, []byte("secret")); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.locked = true
	fake.mu.Unlock()
	if _, err := s.Get(ctx, memberAttrs); !errors.Is(err, ErrKeyringLocked) {
		t.Errorf("get from a locked keyring: err = %v, want ErrKeyringLocked", err)
	}
	if err := s.Put(ctx, "x", memberAttrs, []byte("other")); !errors.Is(err, ErrKeyringLocked) {
		t.Errorf("put into a locked keyring: err = %v, want ErrKeyringLocked", err)
	}
}

func TestNoBusOrNoServiceIsNoSecretService(t *testing.T) {
	ctx := context.Background()
	if _, err := secretsOn("").Get(ctx, memberAttrs); !errors.Is(err, ErrNoSecretService) {
		t.Errorf("no bus address: err = %v, want ErrNoSecretService", err)
	}
	if _, err := secretsOn("unix:path=/nonexistent/bus").Get(ctx, memberAttrs); !errors.Is(err, ErrNoSecretService) {
		t.Errorf("a dead bus address: err = %v, want ErrNoSecretService", err)
	}
	// A bus with nobody answering org.freedesktop.secrets: a headless machine.
	if err := secretsOn(privateBus(t)).Put(ctx, "x", memberAttrs, []byte("s")); !errors.Is(err, ErrNoSecretService) {
		t.Errorf("a bus without the service: err = %v, want ErrNoSecretService", err)
	}
}

// The same client against the machine's real keyring. Off unless asked for:
// it writes to (and cleans up in) the keyring of whoever runs the tests.
//
//	KYOMEI_LIVE_SECRET_SERVICE=1 go test ./internal/platform/ -run TestLiveSecretService -v
func TestLiveSecretService(t *testing.T) {
	if os.Getenv("KYOMEI_LIVE_SECRET_SERVICE") != "1" {
		t.Skip("set KYOMEI_LIVE_SECRET_SERVICE=1 to run against the session's real keyring")
	}
	s, ctx := &SecretService{Getenv: os.Getenv}, context.Background()
	attrs := map[string]string{"service": "kyomei", "kind": "live-probe", "member": "delete-me"}
	t.Cleanup(func() { _ = s.Delete(ctx, attrs) })
	if err := s.Put(ctx, "kyomei live probe (safe to delete)", attrs, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "kyomei live probe (safe to delete)", attrs, []byte("second")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, attrs); err != nil || string(got) != "second" {
		t.Fatalf("get = %q, %v; want the replaced value", got, err)
	}
	if err := s.Delete(ctx, attrs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, attrs); !errors.Is(err, ErrSecretNotFound) {
		t.Errorf("get after delete: err = %v, want ErrSecretNotFound", err)
	}
}
