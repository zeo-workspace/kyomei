package sensor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

// The failures of Claude Code's StopFailure hook that say something about the
// account. The others (a server error, an unknown model, a full output) are
// about the request, and kyomei can do nothing with them.
const (
	RateLimit     = "rate_limit"
	AuthFailed    = "authentication_failed"
	OrgNotAllowed = "oauth_org_not_allowed"
	AccountOnHold = "account_on_hold"
	BillingError  = "billing_error"
)

const (
	markerName      = "kyomei-failure.json"
	maxHookInput    = 8 << 20 // the last assistant message travels in it
	maxMarker       = 1 << 10
	stopFailureName = "StopFailure"
)

// AccountFailures are those failures, in the order the hook's matcher lists
// them.
var AccountFailures = []string{RateLimit, AuthFailed, OrgNotAllowed, AccountOnHold, BillingError}

// NeedsHuman answers whether a failure is one no swap or renewal repairs: only
// the account's owner can.
func NeedsHuman(kind string) bool {
	return kind == OrgNotAllowed || kind == AccountOnHold || kind == BillingError
}

// Failure is a session's turn that ended because of its account.
type Failure struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
}

// RecordStopFailure reads the StopFailure hook's input and leaves a marker in
// the session's configuration directory for the next tick. The directory,
// rather than kyomei's own state, because it is the one place a jailed session
// can write that kyomei also reads. Only the failure's name and the time are
// kept: the input also carries the conversation's last message.
func RecordStopFailure(input io.Reader, configDir string, now time.Time) error {
	raw, err := io.ReadAll(io.LimitReader(input, maxHookInput+1))
	if err != nil {
		return fmt.Errorf("sensor: reading the hook's input: %w", err)
	}
	if len(raw) > maxHookInput {
		return errors.New("sensor: the hook's input is too large")
	}
	var event struct {
		Name  string `json:"hook_event_name"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &event) != nil {
		// Without the decoder's message, which can quote the input.
		return errors.New("sensor: the hook's input is not the JSON Claude Code sends")
	}
	if event.Name != stopFailureName || !slices.Contains(AccountFailures, event.Error) {
		return nil
	}
	marker, err := json.Marshal(Failure{Kind: event.Error, At: now.UTC()})
	if err != nil {
		return fmt.Errorf("sensor: encoding the marker: %w", err)
	}

	return platform.WriteFileAtomic(filepath.Join(configDir, markerName), marker, 0o600)
}

// TakeFailure reads the marker in configDir and removes it. It is untrusted
// input: anything but a small regular file naming a known failure at a time not
// after now answers false.
func TakeFailure(configDir string, now time.Time) (Failure, bool) {
	path := filepath.Join(configDir, markerName)
	raw, err := platform.ReadSmallFile(path, maxMarker)
	if err == nil && raw == nil {
		return Failure{}, false
	}
	if platform.RemoveFile(path) != nil || err != nil {
		// One that cannot be removed would be read again on every tick.
		return Failure{}, false
	}
	var failure Failure
	if json.Unmarshal(raw, &failure) != nil || !slices.Contains(AccountFailures, failure.Kind) || failure.At.After(now) {
		return Failure{}, false
	}

	return failure, true
}
