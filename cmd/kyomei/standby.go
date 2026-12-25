package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/refresh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// standbyPaths are this machine's paths with the copies' own vault and usage
// cache: a member may have a keyring of its own, and the two never mix. The
// key file is the machine's.
func standbyPaths(paths platform.Paths) platform.Paths {
	paths.VaultFile = filepath.Join(filepath.Dir(paths.VaultFile), "standby", "vault.json")
	paths.QuotaFile = filepath.Join(filepath.Dir(paths.QuotaFile), "standby", "quota.json")

	return paths
}

// standby is a successor's service (docs/TEAM-MEMBER-PROPOSAL.md §10.7): it is
// in this command and not in kyomeid because it signs with the member's keys,
// which only this one reads.
func (a *app) standby(ctx context.Context, args []string) error {
	flags := newFlags("standby")
	tunnelURL := flags.String("tunnel-url", "", "this machine's own tunnel (https, host and port), where the arbiter forwards the members while this machine stands in")
	listen := flags.String("listen", "127.0.0.1:7651", "address to serve on; the tunnel leads here")
	after := flags.Duration("after", 10*time.Minute, "how long the coordinator may be silent before this machine stands in")
	checkEvery := flags.Duration("check-every", time.Minute, "how often to look, and to renew while standing in")
	inhibitSleep := flags.Bool("inhibit-sleep", true, "while standing in, keep this machine from suspending (a systemd-logind lock)")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	if *tunnelURL == "" {
		return usageError{"standby needs --tunnel-url, the address of this machine's own tunnel"}
	}
	if *after < 2*time.Minute || *checkEvery < time.Second || *checkEvery > *after {
		return usageError{"standby: --after is at least 2m, and --check-every between 1s and it"}
	}
	member, err := a.loadMemberPatiently(ctx)
	if err != nil {
		return err
	}
	if len(member.CoordinatorPub) == 0 {
		return errors.New("this machine joined by address, so it does not know its coordinator's key and could take copies from anybody: join again with an invite (`kyomei join --invite LINE --force`)")
	}
	if err := coordinator.CheckTunnelURL(*tunnelURL, member.URL); err != nil {
		return err
	}
	standby, err := a.newStandby(member, strings.TrimRight(*tunnelURL, "/"), *after, *checkEvery)
	if err != nil {
		return err
	}
	if *inhibitSleep {
		blocker := &platform.SleepBlocker{Command: "systemd-inhibit"}
		standby.Server.Sleep = blocker
		defer func() { _ = blocker.Release() }()
	}

	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listening for the members: %w", err)
	}
	httpServer := &http.Server{
		Handler: standby.Server.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: mesh.WaitFor + 30*time.Second, IdleTimeout: 2 * time.Minute,
	}
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()
	a.log.InfoContext(ctx, "standing by", slog.String("listen", listener.Addr().String()), slog.String("coordinator", member.URL), slog.Duration("after", *after))

	run, stop := context.WithCancel(ctx)
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- standby.Run(run) }()
	select {
	case err = <-served:
		stop()
		<-ended
		err = fmt.Errorf("serving the members: %w", err)
	case err = <-ended:
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if stopped := httpServer.Shutdown(shutdown); stopped != nil {
		err = errors.Join(err, stopped, httpServer.Close())
	}
	if !standby.Server.Keyring.Renewal.Settle(time.Minute) {
		err = errors.Join(err, errors.New("stopped in the middle of a renewal: its account may need a new login"))
	}

	return err
}

// loadMemberPatiently waits for a locked keyring: a service starts before its
// user has unlocked anything.
func (a *app) loadMemberPatiently(ctx context.Context) (memberState, error) {
	state, err := a.loadMember(ctx)
	for wait := a.keyringRetry; errors.Is(err, platform.ErrKeyringLocked); wait = min(2*wait, time.Minute) {
		a.log.WarnContext(ctx, "the keyring is locked; waiting for it", slog.Duration("in", wait))
		if !sleepCtx(ctx, wait) {
			return memberState{}, err
		}
		state, err = a.loadMember(ctx)
	}

	return state, err
}

func (a *app) newStandby(member memberState, tunnelURL string, after, every time.Duration) (*coordinator.Standby, error) {
	holder, err := memberClient(member)
	if err != nil {
		return nil, err
	}
	tunnel, err := mesh.NewClient(tunnelURL)
	if err != nil {
		return nil, err
	}
	tunnel.CoordinatorPub, tunnel.AccessID, tunnel.AccessSecret = holder.Keys.SignPublic(), member.AccessID, member.AccessSecret
	tunnel.HTTP.Timeout = 20 * time.Second
	holder.Now, tunnel.Now = a.now, a.now

	store := vault.New(standbyPaths(a.paths))
	key := holder.Keys.Sign
	arbiter := func(url string) *coordinator.ArbiterBaton {
		return &coordinator.ArbiterBaton{URL: url, Key: key, Client: &http.Client{Timeout: 10 * time.Second}}
	}
	gate := &coordinator.RenewalGate{
		Holder: func() (string, error) { return member.MemberID, nil }, Now: a.now,
		Dial: func(url string) (*coordinator.ArbiterBaton, error) { return arbiter(url), nil },
	}
	baton := arbiter(member.URL)
	baton.Store, baton.Origin = store, tunnelURL

	return &coordinator.Standby{
		Server: &coordinator.Server{
			Keyring: &coordinator.Keyring{
				Store: store, Events: a.keyring.Events, Getenv: a.getenv, Home: a.home,
				Renewal: &refresh.Renewal{Store: store, Renewer: a.keyring.Renewal.Renewer, Events: a.keyring.Events, Now: a.now, Gate: gate.Allow},
				Quota:   a.keyring.Quota, Plans: a.keyring.Plans, QuotaStore: &quota.Store{Path: standbyPaths(a.paths).QuotaFile},
			},
			Now: a.now, Log: a.log, Baton: baton, Holder: member.MemberID, AnswerKey: key,
			LeaseFor: max(coordinator.DefaultLease, 2*every),
		},
		Holder: holder, Tunnel: tunnel, After: after, Every: every,
	}, nil
}

// standbyStatus is what `status` says of the copies kept here.
type standbyStatus struct {
	Accounts int       `json:"accounts"`
	CopiedAt time.Time `json:"copiedAt"`
	// StandingIn: this machine is the team's coordinator right now.
	StandingIn bool `json:"standingIn"`
	// AllowedUntil is when the coordinator's permission to stand in ends; it
	// is renewed with every copy.
	AllowedUntil time.Time `json:"allowedUntil"`
}

// standbyStatus answers nil on a machine that keeps no copy.
func (a *app) standbyStatus() *standbyStatus {
	state, err := vault.New(standbyPaths(a.paths)).Read()
	if err != nil || state.Standby == nil {
		return nil
	}
	var allowed mesh.Delegation
	_ = json.Unmarshal(state.Standby.Delegation, &allowed)

	return &standbyStatus{
		Accounts: len(state.Accounts), CopiedAt: state.Standby.CopiedAt, AllowedUntil: allowed.NotAfter,
		StandingIn: state.Baton != nil && a.now().Before(state.Baton.ExpiresAt),
	}
}

func (s *standbyStatus) line(now time.Time) string {
	role := "following the coordinator"
	if s.StandingIn {
		role = "STANDING IN for the coordinator"
	}

	return fmt.Sprintf("copies of %d account(s), %s old; %s", s.Accounts, now.Sub(s.CopiedAt).Round(time.Second), role)
}
