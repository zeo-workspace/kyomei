package credential

import (
	"encoding/json"
	"fmt"
	"maps"
)

// loginExpiryKey is when the refresh token stops working, in ms since the
// epoch: about 30 days after a login (briefing 08 §2).
const loginExpiryKey = "refreshTokenExpiresAt"

// LoginExpiryMillis reads when an account block's login ends, 0 when the block
// does not say. Like Tokens.ExpiresAtMillis it is the file's own number: this
// package consults no clock.
func LoginExpiryMillis(block json.RawMessage) int64 {
	fields, err := objectFields(block)
	if err != nil {
		return 0
	}
	var millis int64
	if err := decodeField(fields, loginExpiryKey, &millis); err != nil {
		return 0
	}

	return max(millis, 0)
}

// WithLoginExpiry returns block with its login's end replaced, every other
// field kept.
func WithLoginExpiry(block json.RawMessage, untilMillis int64) (json.RawMessage, error) {
	fields, err := objectFields(block)
	if err != nil {
		return nil, err
	}
	updated := maps.Clone(fields)
	raw, err := json.Marshal(untilMillis)
	if err != nil {
		return nil, fmt.Errorf("credential: encoding %s: %w", loginExpiryKey, err)
	}
	updated[loginExpiryKey] = raw

	return json.Marshal(updated)
}
