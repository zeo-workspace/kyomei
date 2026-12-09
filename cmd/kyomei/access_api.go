package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// kyomei makes two things at Cloudflare for each invited member: an Access
// service token, and a policy on the coordinator's application that admits
// it (docs/TEAM-MEMBER-PROPOSAL.md §3, steps 1 and 2). Both carry a name that
// only kyomei gives, because the sweep removes by name: a token the operator
// made by hand -- the first member's is called kyomei-nei -- is never its to
// touch.
const (
	cloudflareAPIBase = "https://api.cloudflare.com/client/v4"
	accessTokenPrefix = "kyomei-member-"
	accessPolicyName  = "kyomei member "
	// accessTokenLife is how long a member's service token lasts. Expired, the
	// member is stopped at the edge whatever its membership says.
	accessTokenLife = "8760h"
)

// cloudflareTokenAttrs is where the Cloudflare API token is looked for in the
// keyring. It needs Access: Apps and Policies Edit, and Access: Service
// Tokens Edit, on the one account.
var cloudflareTokenAttrs = map[string]string{"service": "cloudflare", "account": "kyomei-access"}

// cloudflareID is what an account or application id may look like. They go
// into a URL path, so anything else is refused before it gets there.
var cloudflareID = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// accessConfig is the application in front of this coordinator.
type accessConfig struct {
	Version   int    `json:"version"`
	AccountID string `json:"accountId"`
	AppID     string `json:"appId"`
}

// cloudflareAccess is the API client for that one application.
type cloudflareAccess struct {
	base, token string
	cfg         accessConfig
	http        *http.Client
}

// accessAPI answers the client when `team access` configured one. on is
// false, with no error, on a coordinator that makes its tokens by hand.
func (a *app) accessAPI(ctx context.Context) (*cloudflareAccess, bool, error) {
	raw, err := platform.ReadFileIfRegular(a.paths.AccessFile)
	if err != nil || raw == nil {
		return nil, false, err
	}
	var cfg accessConfig
	if err := json.Unmarshal(raw, &cfg); err != nil || !cloudflareID.MatchString(cfg.AccountID) || !cloudflareID.MatchString(cfg.AppID) {
		return nil, false, fmt.Errorf("%s does not name an Access application; run `kyomei team access --account-id ID --app-id ID`", a.paths.AccessFile)
	}
	token, err := a.secrets.Get(ctx, cloudflareTokenAttrs)
	if errors.Is(err, platform.ErrSecretNotFound) {
		return nil, false, errors.New("the Cloudflare API token is not in the keyring: store it with `secret-tool store --label='kyomei Access API' service=cloudflare account=kyomei-access`, or pass --access-id and --access-secret-file")
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading the Cloudflare API token: %w", err)
	}

	return &cloudflareAccess{
		base: a.cloudflareAPI, token: strings.TrimSpace(string(token)), cfg: cfg, http: &http.Client{Timeout: 30 * time.Second},
	}, true, nil
}

// call makes one API call. Cloudflare answers {success, errors, result}; a
// refusal is reported with its own message, never with the token.
func (c *cloudflareAccess) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/accounts/"+c.cfg.AccountID+"/access"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cloudflare: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("cloudflare: reading %s %s: %w", method, path, err)
	}
	var envelope struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("cloudflare: %s %s: HTTP %d and not an API answer", method, path, resp.StatusCode)
	}
	if !envelope.Success {
		messages := make([]string, 0, len(envelope.Errors))
		for _, e := range envelope.Errors {
			messages = append(messages, e.Message)
		}

		return fmt.Errorf("cloudflare: %s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.Join(messages, "; "))
	}
	if out == nil {
		return nil
	}

	return json.Unmarshal(envelope.Result, out)
}

// admitMember makes name's service token and the policy admitting it, and
// answers the pair to put in the invite. A token whose policy could not be
// made is removed again: it would admit nobody and expire unseen.
func (c *cloudflareAccess) admitMember(ctx context.Context, name string) (clientID, clientSecret string, ref vault.AccessRef, err error) {
	var token struct {
		ID           string    `json:"id"`
		ClientID     string    `json:"client_id"`
		ClientSecret string    `json:"client_secret"`
		ExpiresAt    time.Time `json:"expires_at"`
	}
	if err := c.call(ctx, http.MethodPost, "/service_tokens", map[string]string{"name": accessTokenPrefix + name, "duration": accessTokenLife}, &token); err != nil {
		return "", "", vault.AccessRef{}, err
	}
	ref = vault.AccessRef{TokenID: token.ID}
	if !token.ExpiresAt.IsZero() {
		ref.ExpiresAt = &token.ExpiresAt
	}

	var existing []struct {
		Precedence int `json:"precedence"`
	}
	policies := "/apps/" + c.cfg.AppID + "/policies"
	err = c.call(ctx, http.MethodGet, policies, nil, &existing)
	if err == nil {
		next := 1
		for _, p := range existing {
			next = max(next, p.Precedence+1)
		}
		var made struct {
			ID string `json:"id"`
		}
		// non_identity is what the dashboard calls Service Auth: the token
		// alone admits, with no identity provider in the way.
		err = c.call(ctx, http.MethodPost, policies, map[string]any{
			"name": accessPolicyName + name, "decision": "non_identity", "precedence": next,
			"include": []map[string]any{{"service_token": map[string]string{"token_id": token.ID}}},
		}, &made)
		ref.PolicyID = made.ID
	}
	if err != nil {
		return "", "", vault.AccessRef{}, errors.Join(err, c.remove(ctx, ref))
	}

	return token.ClientID, token.ClientSecret, ref, nil
}

// remove takes away what admitMember made: the policy first, then the token.
func (c *cloudflareAccess) remove(ctx context.Context, ref vault.AccessRef) error {
	var errs []error
	if ref.PolicyID != "" {
		errs = append(errs, c.call(ctx, http.MethodDelete, "/apps/"+c.cfg.AppID+"/policies/"+ref.PolicyID, nil, nil))
	}
	if ref.TokenID != "" {
		errs = append(errs, c.call(ctx, http.MethodDelete, "/service_tokens/"+ref.TokenID, nil, nil))
	}

	return errors.Join(errs...)
}

// orphans answers what kyomei made at Cloudflare that no member or invite
// refers to any more -- an invite that expired unused, a step that failed
// half-way -- as refs to remove and names to show.
func (c *cloudflareAccess) orphans(ctx context.Context, state *vault.State) ([]vault.AccessRef, []string, error) {
	var live []vault.AccessRef
	for _, m := range state.Members {
		live = append(live, m.Access)
	}
	for _, inv := range state.Invites {
		live = append(live, inv.Access)
	}
	type named struct{ ID, Name string }
	var policies, tokens []named
	if err := c.call(ctx, http.MethodGet, "/apps/"+c.cfg.AppID+"/policies", nil, &policies); err != nil {
		return nil, nil, err
	}
	if err := c.call(ctx, http.MethodGet, "/service_tokens", nil, &tokens); err != nil {
		return nil, nil, err
	}
	var refs []vault.AccessRef
	var names []string
	for _, p := range policies {
		if strings.HasPrefix(p.Name, accessPolicyName) && !slices.ContainsFunc(live, func(r vault.AccessRef) bool { return r.PolicyID == p.ID }) {
			refs, names = append(refs, vault.AccessRef{PolicyID: p.ID}), append(names, "policy\t"+p.Name)
		}
	}
	for _, t := range tokens {
		if strings.HasPrefix(t.Name, accessTokenPrefix) && !slices.ContainsFunc(live, func(r vault.AccessRef) bool { return r.TokenID == t.ID }) {
			refs, names = append(refs, vault.AccessRef{TokenID: t.ID}), append(names, "token\t"+t.Name)
		}
	}

	return refs, names, nil
}

// teamAccess is `team access`: name the application, show it, forget it, or
// sweep what was left behind at Cloudflare.
func (a *app) teamAccess(ctx context.Context, args []string) error {
	flags := newFlags("team access")
	accountID := flags.String("account-id", "", "the Cloudflare account the Access application is in")
	appID := flags.String("app-id", "", "the Access application in front of the coordinator")
	off := flags.Bool("off", false, "forget the application: invites take tokens made by hand again")
	sweep := flags.Bool("sweep", false, "list what kyomei made at Cloudflare that no member or invite uses")
	apply := flags.Bool("apply", false, "with --sweep: remove it")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	switch {
	case *sweep:
		return a.sweepAccess(ctx, *apply)
	case *off:
		if err := platform.WriteFileAtomic(a.paths.AccessFile, []byte("{}\n"), 0o600); err != nil {
			return err
		}
		fmt.Fprintln(a.stderr, "kyomei: `team invite` takes --access-id and --access-secret-file again; nothing at Cloudflare was touched")

		return nil
	case *accountID == "" && *appID == "":
		raw, err := platform.ReadFileIfRegular(a.paths.AccessFile)
		var cfg accessConfig
		if err != nil || raw == nil || json.Unmarshal(raw, &cfg) != nil || cfg.AppID == "" {
			fmt.Fprintln(a.stdout, "access      off (kyomei team access --account-id ID --app-id ID)")

			return err
		}
		fmt.Fprintf(a.stdout, "access      account %s  application %s\n", cfg.AccountID, cfg.AppID)

		return nil
	case !cloudflareID.MatchString(*accountID) || !cloudflareID.MatchString(*appID):
		return usageError{"team access needs --account-id and --app-id, as Cloudflare shows them"}
	}
	raw, err := json.MarshalIndent(accessConfig{Version: 1, AccountID: *accountID, AppID: *appID}, "", "  ")
	if err != nil {
		return err
	}
	if err := platform.EnsurePrivateDir(filepath.Dir(a.paths.AccessFile)); err != nil {
		return err
	}
	if err := platform.WriteFileAtomic(a.paths.AccessFile, raw, 0o600); err != nil {
		return err
	}
	fmt.Fprintln(a.stderr, "kyomei: `team invite` now makes each member's Access service token and its policy; the API token is read from the keyring (service=cloudflare account=kyomei-access)")

	return nil
}

func (a *app) sweepAccess(ctx context.Context, apply bool) error {
	api, on, err := a.accessAPI(ctx)
	if err != nil {
		return err
	}
	if !on {
		return errors.New("no Access application is configured (kyomei team access --account-id ID --app-id ID)")
	}
	state, err := a.store.Read()
	if err != nil {
		return err
	}
	refs, names, err := api.orphans(ctx, state)
	if err != nil {
		return err
	}
	if len(refs) == 0 {
		return errNothingToDo
	}
	for _, name := range names {
		fmt.Fprintln(a.stdout, name)
	}
	if !apply {
		fmt.Fprintf(a.stderr, "kyomei: %d thing(s) at Cloudflare that no member or invite uses; `kyomei team access --sweep --apply` removes them\n", len(refs))

		return nil
	}
	var errs []error
	for _, ref := range refs {
		errs = append(errs, api.remove(ctx, ref))
	}

	return errors.Join(errs...)
}

// removeAccess takes a removed member's (or invite's) way through the edge
// away. The member is already gone from the vault, so a failure here is said
// and left to the sweep, never a reason to fail the revocation.
func (a *app) removeAccess(ctx context.Context, name string, refs ...vault.AccessRef) {
	refs = slices.DeleteFunc(refs, func(r vault.AccessRef) bool { return r.TokenID == "" && r.PolicyID == "" })
	if len(refs) == 0 {
		return
	}
	api, on, err := a.accessAPI(ctx)
	if err == nil && on {
		for _, ref := range refs {
			err = errors.Join(err, api.remove(ctx, ref))
		}
	}
	if err != nil || !on {
		fmt.Fprintf(a.stderr, "kyomei: %s's Access service token is still at Cloudflare (%v); `kyomei team access --sweep --apply` removes it\n", name, err)

		return
	}
	fmt.Fprintf(a.stderr, "kyomei: %s's Access service token and its policy are removed at Cloudflare\n", name)
}
