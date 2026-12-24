package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
)

// The reasons a LoginNotice gives, as they travel on zeo-systray's socket.
const (
	// ReasonRefused: the refresh token was refused for good (quarantine);
	// only a fresh `kyomei add` of the account brings it back.
	ReasonRefused = "refused"
	// ReasonRenewalFailing: renewals keep failing for a reason that may pass
	// and the access token has under half an hour left.
	ReasonRenewalFailing = "renewal_failing"
	// ReasonSetupTokenExpiring: a long-lived setup token (ROADMAP 3.13) is in its last month. It
	// cannot be renewed, only replaced by a new one.
	ReasonSetupTokenExpiring = "setup_token_expiring"
	// ReasonAccessRefused: a freshly renewed access token is refused (401), so
	// kyomei stopped choosing the account on its own. A tray that does not
	// know it reads it as refused.
	ReasonAccessRefused = "access_refused"
	// ReasonLoginExpiring: the login itself -- the refresh token, not the hours
	// of an access token -- ends within days, and only a new login replaces
	// it. A tray that does not know it reads it as refused.
	ReasonLoginExpiring = "login_expiring"
	// ReasonAccountBlocked: a session was told the account is on hold, unpaid or
	// barred by its organization. A tray that does not know it reads it as
	// refused.
	ReasonAccountBlocked = "account_blocked"
)

// traySocketName is zeo-systray's datagram socket under $XDG_RUNTIME_DIR
// (zeo-systray src/protocol.rs, SOCKET_NAME).
const traySocketName = "zeo-systray.sock"

// LoginNotice tells the operator that one account needs attention. It names
// the account by slot number and alias only: never an e-mail, an account id
// or a token, because it leaves kyomei for a desktop bus or another process.
type LoginNotice struct {
	Account int
	Alias   string
	Reason  string
}

// Notifier tells the operator's desktop about a LoginNotice and answers
// which channel took it.
type Notifier interface {
	NotifyNeedsLogin(ctx context.Context, notice LoginNotice) (string, error)
}

// DesktopNotifier sends a notice to zeo-systray's socket when one listens,
// and otherwise runs notify-send. Either field empty skips that channel.
type DesktopNotifier struct {
	Socket     string
	NotifySend string
}

// NewDesktopNotifier locates the tray's socket under XDG_RUNTIME_DIR, which
// is per-user and 0700. Without it there is no socket at all -- never a
// fallback to a world-readable directory.
func NewDesktopNotifier(getenv func(string) string) *DesktopNotifier {
	n := &DesktopNotifier{NotifySend: "notify-send"}
	if dir := getenv("XDG_RUNTIME_DIR"); dir != "" {
		n.Socket = filepath.Join(dir, traySocketName)
	}

	return n
}

// NotifyNeedsLogin tries the tray, then notify-send, and reports every
// channel's failure only when none took the notice.
func (n *DesktopNotifier) NotifyNeedsLogin(ctx context.Context, notice LoginNotice) (string, error) {
	var errs []error
	if n.Socket != "" {
		err := n.sendToTray(ctx, notice)
		if err == nil {
			return "tray", nil
		}
		errs = append(errs, err)
	}
	if n.NotifySend != "" {
		err := n.runNotifySend(ctx, notice)
		if err == nil {
			return "notify-send", nil
		}
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return "", errors.New("platform: no notification channel configured")
	}

	return "", errors.Join(errs...)
}

// trayNotice is the datagram: a variant of zeo-systray's untagged Datagram
// enum, told apart by its one top-level field, account_needs_login.
type trayNotice struct {
	AccountNeedsLogin trayAccount `json:"account_needs_login"`
}

type trayAccount struct {
	Number int     `json:"number"`
	Alias  *string `json:"alias"`
	Reason string  `json:"reason"`
}

func (n *DesktopNotifier) sendToTray(ctx context.Context, notice LoginNotice) error {
	payload, err := json.Marshal(trayNotice{AccountNeedsLogin: trayAccount{
		Number: notice.Account,
		Alias:  safeAlias(notice.Alias),
		Reason: notice.Reason,
	}})
	if err != nil {
		return fmt.Errorf("platform: encoding the tray notice: %w", err)
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unixgram", n.Socket)
	if err != nil {
		return fmt.Errorf("platform: reaching zeo-systray at %s: %w", n.Socket, err)
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetWriteDeadline(deadline); err != nil {
			return fmt.Errorf("platform: bounding the write to %s: %w", n.Socket, err)
		}
	}
	if _, err := conn.Write(payload); err != nil {
		return fmt.Errorf("platform: writing to zeo-systray at %s: %w", n.Socket, err)
	}

	return nil
}

// runNotifySend runs notify-send with an argument list -- never through a
// shell -- so an alias reaches it as one literal argument. The summary always
// starts with "Claude", so no alias can be read as an option.
func (n *DesktopNotifier) runNotifySend(ctx context.Context, notice LoginNotice) error {
	summary, body := noticeText(notice)
	cmd := exec.CommandContext(ctx, n.NotifySend, "--app-name=kyomei", "--urgency=critical", summary, body)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("platform: running %s: %w (%d bytes of output)", n.NotifySend, err, len(out))
	}

	return nil
}

func noticeText(notice LoginNotice) (string, string) {
	name := fmt.Sprintf("Claude account %d", notice.Account)
	if alias := safeAlias(notice.Alias); alias != nil {
		name += " (" + *alias + ")"
	}
	if notice.Reason == ReasonSetupTokenExpiring {
		return name + " expires soon",
			"Its one-year setup token ends within 30 days and cannot be renewed. Mint a new one with claude setup-token and add it with: kyomei add --setup-token"
	}
	if notice.Reason == ReasonLoginExpiring {
		return name + " needs a new login soon",
			"Its login ends within three days; after that nothing renews it. Log in again before then with: kyomei add"
	}
	if notice.Reason == ReasonAccessRefused {
		return name + " is paused",
			"Claude refuses this account even with a new token, so no folder is moved to it. Check the account at claude.ai, or log in again with: kyomei add"
	}
	if notice.Reason == ReasonAccountBlocked {
		return name + " was turned down by Claude",
			"A session was told this account is on hold, has a billing problem, or is barred by its organization. Only its owner can solve that, at claude.ai; until then keep it out of the swap with: kyomei disable"
	}
	if notice.Reason == ReasonRenewalFailing {
		return name + " cannot renew",
			"Renewing it keeps failing and its token expires within 30 minutes. Check the network, or log in again with: kyomei add"
	}

	return name + " needs login", "Its login was refused. Log in again with: kyomei add"
}

// safeAlias drops an alias that looks like an e-mail address: an alias is
// free text, and a notice must never carry one.
func safeAlias(alias string) *string {
	if alias == "" || strings.Contains(alias, "@") {
		return nil
	}

	return &alias
}
