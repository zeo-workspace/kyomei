package credential

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
)

// AccountKey is the top-level key of .credentials.json that holds one
// account's OAuth block. It is exported so the writer outside this package
// names the same key the comparator judges, instead of a second literal.
const AccountKey = accountKey

// ErrNoRefreshToken reports an account block without a refresh token where one
// is required: importing a login, or renewing it. A badge -- the block a
// client receives -- is exactly such a block, so importing one back would
// store an account that can never be renewed.
var ErrNoRefreshToken = errors.New("credential: the account block carries no refresh token")

// ErrNoAccount reports a credential file without a claudeAiOauth block: a
// configuration directory nobody logged into.
var ErrNoAccount = errors.New("credential: the file carries no claudeAiOauth block")

// Tokens is what an account block says about its own tokens, read without
// keeping the block's other fields in a struct: the block itself stays raw
// bytes (see Document), this is only a view of it.
type Tokens struct {
	AccessToken  string
	RefreshToken string

	// ExpiresAtMillis is the access token's expiry, in Unix milliseconds --
	// the unit Claude Code writes (briefing 08, a 13-digit value).
	ExpiresAtMillis int64
}

// Account returns the claudeAiOauth block of doc, or ErrNoAccount.
func Account(doc Document) (json.RawMessage, error) {
	block, ok := doc.Get(accountKey)
	if !ok || len(block) == 0 || string(block) == "null" {
		return nil, ErrNoAccount
	}

	return block, nil
}

// ReadTokens reads the token fields of an account block. A missing
// refreshToken is not an error here -- a badge has none by design (I-2) --
// so callers that need one check for it.
func ReadTokens(block json.RawMessage) (Tokens, error) {
	fields, err := objectFields(block)
	if err != nil {
		return Tokens{}, err
	}

	var tokens Tokens
	if err := decodeField(fields, "accessToken", &tokens.AccessToken); err != nil {
		return Tokens{}, err
	}
	if err := decodeField(fields, refreshTokenKey, &tokens.RefreshToken); err != nil {
		return Tokens{}, err
	}
	if err := decodeField(fields, "expiresAt", &tokens.ExpiresAtMillis); err != nil {
		return Tokens{}, err
	}
	if tokens.AccessToken == "" {
		return Tokens{}, errors.New("credential: the account block has an empty accessToken")
	}

	return tokens, nil
}

// WithTokens returns block with its three token fields replaced and every
// other field kept byte for byte: scopes, subscriptionType, rateLimitTier and
// whatever a later Claude Code adds. Renewal uses it to install a rotated pair
// without modelling the rest of the block.
func WithTokens(block json.RawMessage, tokens Tokens) (json.RawMessage, error) {
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		return nil, errors.New("credential: a renewed account needs both tokens")
	}

	fields, err := objectFields(block)
	if err != nil {
		return nil, err
	}

	updated := maps.Clone(fields)
	for key, value := range map[string]any{
		"accessToken":   tokens.AccessToken,
		refreshTokenKey: tokens.RefreshToken,
		"expiresAt":     tokens.ExpiresAtMillis,
	} {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("credential: encoding %s: %w", key, err)
		}
		updated[key] = raw
	}

	return json.Marshal(updated)
}

// Badge returns block without its refresh token: the only form of an account
// that may leave the vault (I-2).
//
// The key is removed, never blanked. Measured in briefing 09 §3: a placeholder
// refreshToken makes Claude Code try a renewal, fail, and blank the access
// token it had just been given; an absent one makes it use the access token
// and never touch the file.
func Badge(block json.RawMessage) (json.RawMessage, error) {
	fields, err := objectFields(block)
	if err != nil {
		return nil, err
	}

	badge := maps.Clone(fields)
	delete(badge, refreshTokenKey)
	delete(badge, loginExpiryKey)

	return json.Marshal(badge)
}

// WithAccount returns a copy of live whose claudeAiOauth block is block, every
// other key untouched (I-1): mcpOAuth, pluginSecrets and keys nobody has
// modelled survive a delivery. live may be nil, for a file that does not exist
// yet.
func WithAccount(live Document, block json.RawMessage) (Document, error) {
	return withKey(live, accountKey, block)
}

// WithIdentity is WithAccount for .claude.json: only oauthAccount changes
// (I-8). That file also holds the project history and a machine id, and
// swapping it whole would hand one account's history to another.
func WithIdentity(live Document, identity json.RawMessage) (Document, error) {
	return withKey(live, IdentityKey, identity)
}

// WithoutAccount returns a copy of live with no claudeAiOauth block, every
// other key untouched.
func WithoutAccount(live Document) Document {
	return withoutKey(live, accountKey)
}

// WithoutIdentity is WithoutAccount for .claude.json's oauthAccount.
func WithoutIdentity(live Document) Document {
	return withoutKey(live, IdentityKey)
}

// IdentityKey is the .claude.json key that names the logged-in account.
const IdentityKey = "oauthAccount"

// Identity is the part of an oauthAccount block the CLI shows and resolves by.
type Identity struct {
	AccountUUID  string `json:"accountUuid"`
	EmailAddress string `json:"emailAddress"`
	// OrganizationUUID is the subscription's owner, which a request that
	// changes the account's limits is addressed to.
	OrganizationUUID string `json:"organizationUuid"`
}

// ReadIdentity reads the ids and the e-mail out of an oauthAccount block.
func ReadIdentity(identity json.RawMessage) (Identity, error) {
	var parsed Identity
	if err := json.Unmarshal(identity, &parsed); err != nil {
		return Identity{}, fmt.Errorf("credential: reading oauthAccount (%d bytes): %w", len(identity), err)
	}

	return parsed, nil
}

// Encode renders a document as the bytes a credential file holds.
func Encode(doc Document) ([]byte, error) {
	if doc == nil {
		doc = Document{}
	}

	return json.MarshalIndent(doc, "", "  ")
}

func withKey(live Document, key string, value json.RawMessage) (Document, error) {
	if !json.Valid(value) {
		return nil, fmt.Errorf("credential: the %s value is not valid JSON (%d bytes)", key, len(value))
	}

	merged := maps.Clone(live)
	if merged == nil {
		merged = Document{}
	}
	merged[key] = value

	return merged, nil
}

func withoutKey(live Document, key string) Document {
	kept := maps.Clone(live)
	delete(kept, key)

	return kept
}

func objectFields(block json.RawMessage) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(block, &fields); err != nil {
		return nil, fmt.Errorf("credential: reading an account block (%d bytes): %w", len(block), err)
	}
	if fields == nil {
		return nil, ErrNoAccount
	}

	return fields, nil
}

// decodeField decodes one field if present; a missing field leaves out as is.
// The error names the field and never its value (I-9).
func decodeField(fields map[string]json.RawMessage, key string, out any) error {
	raw, ok := fields[key]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("credential: field %s has the wrong type", key)
	}

	return nil
}

// Plan is the subscription an account block names: subscriptionType ("max",
// "pro", "team", ...) and rateLimitTier, as Claude Code stores them. Either is
// "" when the block does not carry it; an unreadable block has no plan.
type Plan struct {
	Subscription string
	Tier         string
}

// ReadPlan reads an account block's plan fields.
func ReadPlan(block json.RawMessage) Plan {
	fields, err := objectFields(block)
	if err != nil {
		return Plan{}
	}
	var plan Plan
	_ = decodeField(fields, "subscriptionType", &plan.Subscription)
	_ = decodeField(fields, "rateLimitTier", &plan.Tier)

	return plan
}
