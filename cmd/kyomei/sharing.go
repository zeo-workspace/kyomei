package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/vault"
)

// activeWithin is how recently a member must have asked for its badges to
// count as using its accounts: a day covers a machine that is off at night.
const activeWithin = 24 * time.Hour

// sharedAccount is an account more than one machine takes. Local is this
// machine: one of its own folders holds the account too.
type sharedAccount struct {
	Account int      `json:"account"`
	Members []string `json:"members"`
	Local   bool     `json:"local"`
}

// sharedAccounts are the accounts two or more machines take now (ROADMAP 4.2).
// A member is one machine, not one person, and one seen today may be idle:
// this says who could be on the account at once, not who is. joining counts
// however long ago it was seen -- it is the member being let in.
func sharedAccounts(st *vault.State, joining string, accounts []int, now time.Time) []sharedAccount {
	takers := map[int][]string{}
	for _, m := range st.Members {
		if m.Pending || m.Name == joining || m.LastSeenAt == nil || now.Sub(*m.LastSeenAt) > activeWithin {
			continue
		}
		for _, number := range m.Accounts {
			takers[number] = append(takers[number], m.Name)
		}
	}
	for _, number := range accounts {
		takers[number] = append(takers[number], joining)
	}
	shared := []sharedAccount{}
	for _, acct := range st.Accounts {
		names := takers[acct.Number]
		local := slices.ContainsFunc(st.Deliveries, func(d vault.Delivery) bool { return d.Account == acct.Number })
		if len(names) == 0 || (len(names) == 1 && !local) {
			continue
		}
		if joining != "" && !slices.Contains(accounts, acct.Number) {
			continue // asked about the member being let in, not the whole team
		}
		slices.Sort(names)
		shared = append(shared, sharedAccount{Account: acct.Number, Members: names, Local: local})
	}

	return shared
}

// warnShared says it, and changes nothing: whether to share is the operator's.
func warnShared(w io.Writer, shared []sharedAccount) {
	if len(shared) == 0 {
		return
	}
	for _, s := range shared {
		names := s.Members
		if s.Local {
			names = append(slices.Clone(names), "this machine")
		}
		fmt.Fprintf(w, "kyomei: account %d is taken by %d machines: %s\n", s.Account, len(names), strings.Join(names, ", "))
	}
	fmt.Fprintln(w, "kyomei: several people on one account at once is the pattern reported before account bans; `kyomei team assign NAME --accounts REF` gives each their own")
}
