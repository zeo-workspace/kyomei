package credential

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// syntheticToken builds a token of the real shape at run time, so no literal
// in this file looks like a credential to a scanner -- and none is one.
func syntheticToken(prefix, fill string) string {
	return prefix + strings.Repeat(fill, 95)
}

func sampleBlock(t *testing.T) json.RawMessage {
	t.Helper()
	block, err := json.Marshal(map[string]any{
		"accessToken":           syntheticToken("sk-ant-oat01-", "a"),
		"refreshToken":          syntheticToken("sk-ant-ort01-", "r"),
		"expiresAt":             int64(1_900_000_000_000),
		"refreshTokenExpiresAt": int64(1_902_000_000_000),
		"scopes":                []string{"user:inference", "user:profile"},
		"subscriptionType":      "max",
	})
	if err != nil {
		t.Fatal(err)
	}

	return block
}

func TestBadgeDropsTheRefreshTokenAndKeepsTheRest(t *testing.T) {
	badge, err := Badge(sampleBlock(t))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(badge, &fields); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"refreshToken", "refreshTokenExpiresAt"} {
		if _, ok := fields[gone]; ok {
			t.Errorf("badge still carries %s; I-2 wants the key absent, not blank", gone)
		}
	}
	for _, kept := range []string{"accessToken", "expiresAt", "scopes", "subscriptionType"} {
		if _, ok := fields[kept]; !ok {
			t.Errorf("badge lost %s", kept)
		}
	}
	tokens, err := ReadTokens(badge)
	if err != nil {
		t.Fatal(err)
	}
	if tokens.RefreshToken != "" || tokens.AccessToken == "" {
		t.Errorf("badge tokens = %+v", tokens)
	}
}

func TestWithAccountKeepsEveryOtherKey(t *testing.T) {
	live, err := Parse([]byte(`{"mcpOAuth":{"srv":{"x":1}},"pluginSecrets":{"p":"v"},"claudeAiOauth":{"accessToken":"old"}}`))
	if err != nil {
		t.Fatal(err)
	}
	merged, err := WithAccount(live, sampleBlock(t))
	if err != nil {
		t.Fatal(err)
	}
	if string(merged["mcpOAuth"]) != `{"srv":{"x":1}}` || string(merged["pluginSecrets"]) != `{"p":"v"}` {
		t.Errorf("merge touched a sibling key: %v", merged.Keys())
	}
	if string(live["claudeAiOauth"]) != `{"accessToken":"old"}` {
		t.Error("WithAccount modified its input")
	}
	report := Compare(live, merged, sampleBlock(t))
	if !report.Healthy() {
		t.Errorf("the comparator rejects the merge:\n%s", report)
	}
}

func TestWithAccountOnAnAbsentFile(t *testing.T) {
	merged, err := WithAccount(nil, sampleBlock(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Account(merged); err != nil {
		t.Fatal(err)
	}
}

func TestWithTokensReplacesOnlyTheTokens(t *testing.T) {
	renewed, err := WithTokens(sampleBlock(t), Tokens{
		AccessToken:     syntheticToken("sk-ant-oat01-", "b"),
		RefreshToken:    syntheticToken("sk-ant-ort01-", "s"),
		ExpiresAtMillis: 42,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := ReadTokens(renewed)
	if err != nil {
		t.Fatal(err)
	}
	if tokens.ExpiresAtMillis != 42 || !strings.HasSuffix(tokens.RefreshToken, "s") {
		t.Errorf("tokens = %+v", tokens)
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(renewed, &fields)
	if string(fields["subscriptionType"]) != `"max"` {
		t.Errorf("subscriptionType = %s", fields["subscriptionType"])
	}
	if _, err := WithTokens(sampleBlock(t), Tokens{AccessToken: "x"}); err == nil {
		t.Error("a renewal without a refresh token was accepted")
	}
}

func TestReadTokensNeverEchoesAValue(t *testing.T) {
	secret := syntheticToken("sk-ant-oat01-", "z")
	_, err := ReadTokens(json.RawMessage(`{"accessToken":"` + secret + `","expiresAt":"soon"}`))
	if err == nil {
		t.Fatal("a string expiresAt was accepted")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "soon") {
		t.Errorf("error leaks a value: %v", err)
	}
}

func TestAccountOnAFileWithoutLogin(t *testing.T) {
	doc, _ := Parse([]byte(`{"mcpOAuth":{}}`))
	if _, err := Account(doc); !errors.Is(err, ErrNoAccount) {
		t.Errorf("err = %v, want ErrNoAccount", err)
	}
}

func TestWithIdentityTouchesOnlyOauthAccount(t *testing.T) {
	live, _ := Parse([]byte(`{"projects":{"/x":{}},"machineID":"m","oauthAccount":{"emailAddress":"old@example.invalid"}}`))
	merged, err := WithIdentity(live, json.RawMessage(`{"accountUuid":"u","emailAddress":"new@example.invalid","organizationUuid":"o"}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(merged["projects"]) != `{"/x":{}}` || string(merged["machineID"]) != `"m"` {
		t.Error("the project history or the machine id changed (I-8)")
	}
	id, err := ReadIdentity(merged[IdentityKey])
	if err != nil || id.EmailAddress != "new@example.invalid" || id.AccountUUID != "u" || id.OrganizationUUID != "o" {
		t.Errorf("identity = %+v, %v", id, err)
	}
}
