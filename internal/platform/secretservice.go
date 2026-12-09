package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// ErrNoSecretService reports a machine with no keyring to talk to: no session
// bus, or nothing on it answering org.freedesktop.secrets (a headless box).
var ErrNoSecretService = errors.New("platform: no Secret Service on this machine (no desktop keyring is running)")

// ErrKeyringLocked reports a keyring that needs its owner to unlock it. It is
// never folded into ErrSecretNotFound: a caller that mistook one for the other
// would make a second secret beside the one it could not read.
var ErrKeyringLocked = errors.New("platform: the keyring is locked; unlock it (log in to the desktop session, or open the wallet) and try again")

// ErrSecretNotFound reports that no item carries the attributes asked for.
var ErrSecretNotFound = errors.New("platform: the keyring holds no such secret")

// SecretStore keeps small secrets outside kyomei's own files. SecretService
// is the real one; a test passes an in-memory fake.
type SecretStore interface {
	// Get returns the secret of the one item carrying attrs.
	Get(ctx context.Context, attrs map[string]string) ([]byte, error)
	// Put stores secret under attrs, replacing an item that already has them.
	Put(ctx context.Context, label string, attrs map[string]string, secret []byte) error
	// Delete removes the items carrying attrs; none is not an error.
	Delete(ctx context.Context, attrs map[string]string) error
}

// The freedesktop.org Secret Service API, version 0.2
// (https://specifications.freedesktop.org/secret-service/): the names kyomei
// calls. gnome-keyring, KWallet's ksecretd and oo7 all answer them.
const (
	ssName           = "org.freedesktop.secrets"
	ssPath           = "/org/freedesktop/secrets"
	ssDefaultAlias   = "/org/freedesktop/secrets/aliases/default"
	ssService        = "org.freedesktop.Secret.Service"
	ssCollection     = "org.freedesktop.Secret.Collection"
	ssItem           = "org.freedesktop.Secret.Item"
	ssErrIsLocked    = "org.freedesktop.Secret.Error.IsLocked"
	ssNoPrompt       = dbus.ObjectPath("/")
	ssContentTypeRaw = "application/octet-stream"
)

// secretStruct is the API's Secret: (session, parameters, value, content type).
type secretStruct struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// SecretService is the desktop keyring over the session bus.
//
// It never raises an unlock prompt. kyomei's callers are a timer and a
// long-running service as often as a terminal, and a prompt nobody sees is a
// hang; a locked keyring is reported as ErrKeyringLocked and the caller waits
// or says so. The session it opens is "plain": the secret crosses the user's
// own session bus unencrypted, a local socket only that user can open, which
// is the same boundary the keyring's own unlock relies on.
type SecretService struct {
	// Getenv finds the session bus (DBUS_SESSION_BUS_ADDRESS, then
	// XDG_RUNTIME_DIR/bus, where systemd puts it).
	Getenv func(string) string
}

type ssSession struct {
	conn    *dbus.Conn
	service dbus.BusObject
	path    dbus.ObjectPath
}

func (s *SecretService) open(ctx context.Context) (*ssSession, error) {
	addr := s.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if addr == "" {
		if dir := s.Getenv("XDG_RUNTIME_DIR"); dir != "" {
			if _, err := os.Stat(filepath.Join(dir, "bus")); err == nil {
				addr = "unix:path=" + filepath.Join(dir, "bus")
			}
		}
	}
	if addr == "" {
		return nil, fmt.Errorf("%w: no session bus address", ErrNoSecretService)
	}
	conn, err := dbus.Connect(addr, dbus.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("%w: connecting to the session bus: %v", ErrNoSecretService, err)
	}
	service := conn.Object(ssName, ssPath)
	var output dbus.Variant
	var path dbus.ObjectPath
	if err := service.CallWithContext(ctx, ssService+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &path); err != nil {
		_ = conn.Close()

		return nil, ssError("opening a session", err)
	}

	return &ssSession{conn: conn, service: service, path: path}, nil
}

// ssError maps a bus error to kyomei's three answers, or wraps it.
func ssError(doing string, err error) error {
	var busErr dbus.Error
	if errors.As(err, &busErr) {
		switch {
		case busErr.Name == ssErrIsLocked:
			return ErrKeyringLocked
		case busErr.Name == "org.freedesktop.DBus.Error.ServiceUnknown",
			busErr.Name == "org.freedesktop.DBus.Error.NameHasNoOwner",
			strings.HasPrefix(busErr.Name, "org.freedesktop.DBus.Error.Spawn."):
			return fmt.Errorf("%w: nothing answers %s", ErrNoSecretService, ssName)
		}
	}

	return fmt.Errorf("platform: the Secret Service, %s: %w", doing, err)
}

// search answers the items carrying attrs, and whether some are locked.
func (ss *ssSession) search(ctx context.Context, attrs map[string]string) ([]dbus.ObjectPath, bool, error) {
	var unlocked, locked []dbus.ObjectPath
	if err := ss.service.CallWithContext(ctx, ssService+".SearchItems", 0, attrs).Store(&unlocked, &locked); err != nil {
		return nil, false, ssError("searching", err)
	}

	return unlocked, len(locked) > 0, nil
}

// Get implements SecretStore.
func (s *SecretService) Get(ctx context.Context, attrs map[string]string) ([]byte, error) {
	ss, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ss.conn.Close() }()
	unlocked, locked, err := ss.search(ctx, attrs)
	switch {
	case err != nil:
		return nil, err
	case len(unlocked) == 0 && locked:
		return nil, ErrKeyringLocked
	case len(unlocked) == 0:
		return nil, ErrSecretNotFound
	case len(unlocked) > 1:
		// Put replaces, so two items are somebody else's doing; guessing
		// which one is the member's key would be worse than stopping.
		return nil, fmt.Errorf("platform: the keyring holds %d secrets with the same attributes; remove the extra ones", len(unlocked))
	}
	var secret secretStruct
	if err := ss.conn.Object(ssName, unlocked[0]).CallWithContext(ctx, ssItem+".GetSecret", 0, ss.path).Store(&secret); err != nil {
		return nil, ssError("reading a secret", err)
	}

	return secret.Value, nil
}

// Put implements SecretStore.
func (s *SecretService) Put(ctx context.Context, label string, attrs map[string]string, secret []byte) error {
	ss, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = ss.conn.Close() }()
	// Ask for the default collection to be unlocked without showing anything:
	// an answer that names a prompt means it needs the user.
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := ss.service.CallWithContext(ctx, ssService+".Unlock", 0, []dbus.ObjectPath{ssDefaultAlias}).Store(&unlocked, &prompt); err != nil {
		return ssError("unlocking the default collection", err)
	}
	if prompt != ssNoPrompt {
		return ErrKeyringLocked
	}
	props := map[string]dbus.Variant{
		ssItem + ".Label":      dbus.MakeVariant(label),
		ssItem + ".Attributes": dbus.MakeVariant(attrs),
	}
	value := secretStruct{Session: ss.path, Parameters: []byte{}, Value: secret, ContentType: ssContentTypeRaw}
	var item dbus.ObjectPath
	if err := ss.conn.Object(ssName, ssDefaultAlias).CallWithContext(ctx, ssCollection+".CreateItem", 0, props, value, true).Store(&item, &prompt); err != nil {
		return ssError("storing a secret", err)
	}
	if prompt != ssNoPrompt {
		return ErrKeyringLocked
	}

	return nil
}

// Delete implements SecretStore.
func (s *SecretService) Delete(ctx context.Context, attrs map[string]string) error {
	ss, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = ss.conn.Close() }()
	unlocked, locked, err := ss.search(ctx, attrs)
	if err != nil {
		return err
	}
	if locked {
		return ErrKeyringLocked
	}
	for _, path := range unlocked {
		var prompt dbus.ObjectPath
		if err := ss.conn.Object(ssName, path).CallWithContext(ctx, ssItem+".Delete", 0).Store(&prompt); err != nil {
			return ssError("deleting a secret", err)
		}
		if prompt != ssNoPrompt {
			return ErrKeyringLocked
		}
	}

	return nil
}
