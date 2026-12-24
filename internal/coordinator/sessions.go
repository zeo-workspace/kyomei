package coordinator

import (
	"path/filepath"

	"github.com/lucascouts/kyomei/internal/vault"
)

// sessionsByDir counts the live Claude Code sessions of each configuration
// directory on this machine.
func (k *Keyring) sessionsByDir() map[string]int {
	out := map[string]int{}
	if k.Sessions != nil {
		for _, s := range k.Sessions() {
			out[filepath.Clean(s.ConfigDir)]++
		}
	}

	return out
}

// liveSessions counts the live sessions on each account: in the folders this
// machine delivers to, and on the members' machines as they last reported.
func (k *Keyring) liveSessions(state *vault.State) map[int]int {
	return k.withReported(onAccounts(state, k.sessionsByDir()))
}

// withReported adds what the members reported to this machine's own count.
// Neither holds any of the other: a member's machine delivers from a vault of
// its own.
func (k *Keyring) withReported(own map[int]int) map[int]int {
	if k.Reports == nil {
		return own
	}
	for account, n := range k.ReportedSessions(k.Renewal.Now()) {
		own[account] += n
	}

	return own
}

func onAccounts(state *vault.State, byDir map[string]int) map[int]int {
	out := map[int]int{}
	for _, d := range state.Deliveries {
		if n := byDir[filepath.Clean(d.ConfigDir)]; n > 0 {
			out[d.Account] += n
		}
	}

	return out
}
