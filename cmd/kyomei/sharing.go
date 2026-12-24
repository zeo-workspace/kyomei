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
// machine: one of its own folders holds the account too. People are whose
// machines they are, this one the operator's: one person on two machines is
// still one.
type sharedAccount struct {
	Account int      `json:"account"`
	Members []string `json:"members"`
	Local   bool     `json:"local"`
	People  []string `json:"people"`
}

// joiner is the member being let in, or given accounts, when sharedAccounts
// is asked about it; the zero value asks about the whole team.
type joiner struct{ name, person string }

func joining(m vault.Member) joiner { return joiner{m.Name, m.PersonName()} }

// sharedAccounts are the accounts two or more machines take now (ROADMAP 4.2).
// One seen today may be idle: this says who could be on the account at once,
// not who is. in counts however long ago it was seen -- it is the member
// being let in.
func sharedAccounts(st *vault.State, in joiner, accounts []int, now time.Time) []sharedAccount {
	takers := map[int][]joiner{}
	for _, m := range st.Members {
		if m.Pending || m.Name == in.name || m.LastSeenAt == nil || now.Sub(*m.LastSeenAt) > activeWithin {
			continue
		}
		for _, number := range m.Accounts {
			takers[number] = append(takers[number], joining(m))
		}
	}
	for _, number := range accounts {
		takers[number] = append(takers[number], in)
	}
	shared := []sharedAccount{}
	for _, acct := range st.Accounts {
		taking := takers[acct.Number]
		local := slices.ContainsFunc(st.Deliveries, func(d vault.Delivery) bool { return d.Account == acct.Number })
		if len(taking) == 0 || (len(taking) == 1 && !local) {
			continue
		}
		if in.name != "" && !slices.Contains(accounts, acct.Number) {
			continue // asked about the member being let in, not the whole team
		}
		s := sharedAccount{Account: acct.Number, Local: local}
		for _, t := range taking {
			s.Members, s.People = append(s.Members, t.name), append(s.People, t.person)
		}
		if local {
			s.People = append(s.People, vault.PersonMe)
		}
		slices.Sort(s.Members)
		slices.Sort(s.People)
		s.People = slices.Compact(s.People)
		shared = append(shared, s)
	}

	return shared
}

// warnShared says it, and changes nothing: whether to share is the operator's.
// It is about people: an account only one of them takes, on however many
// machines, is not what gets accounts banned.
func warnShared(w io.Writer, shared []sharedAccount) {
	warned := false
	for _, s := range shared {
		if len(s.People) < 2 {
			continue
		}
		warned = true
		names := s.Members
		if s.Local {
			names = append(slices.Clone(names), "this machine")
		}
		fmt.Fprintf(w, "kyomei: account %d is taken by %d machines: %s (%d people: %s)\n",
			s.Account, len(names), strings.Join(names, ", "), len(s.People), strings.Join(s.People, ", "))
	}
	if warned {
		fmt.Fprintln(w, "kyomei: several people on one account at once is the pattern reported before account bans; `kyomei team assign NAME --accounts REF` gives each their own, and `kyomei team person NAME PERSON` says which machines are one person's")
	}
}
