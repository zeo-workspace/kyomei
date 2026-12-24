package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// A member is one machine: one key pair, one line in `team list`. A person may
// have several, and it is people, not machines, that matter to an account
// (sharing.go). team_person.go is where the operator says which is whose.

// personFlag checks a person's name by a member's rule: it is printed on the
// operator's terminal and kept in the vault.
func personFlag(raw string) (string, error) {
	person := strings.TrimSpace(raw)
	if raw != "" && !mesh.ValidMemberName(person) {
		return "", fmt.Errorf("the person's name must be 1 to %d printable characters", mesh.MaxNameLen)
	}

	return person, nil
}

// teamPerson is `team person NAME PERSON`; an empty PERSON makes the machine
// its own person again.
func (a *app) teamPerson(ctx context.Context, args []string) error {
	if len(args) != 2 || args[0] == "" {
		return usageError{"team person needs NAME and PERSON (an empty PERSON clears it)"}
	}
	name := args[0]
	person, err := personFlag(args[1])
	if err != nil {
		return err
	}
	if err := a.store.Update(ctx, func(st *vault.State) error { return st.SetPerson(name, person) }); err != nil {
		return err
	}
	if person == "" {
		fmt.Fprintf(a.stderr, "kyomei: %s is nobody's machine in particular now\n", name)
	} else {
		fmt.Fprintf(a.stderr, "kyomei: %s is %s's machine\n", name, person)
	}

	return nil
}

// personRows are the lines of `team list`, kept by person in the order each
// person first appears.
type personRows struct {
	people []string
	lines  map[string][]string
	// named are the people the operator named, or that have several machines:
	// they get a line of their own above their machines. A member that is its
	// own person keeps its line as it was.
	named []string
}

func (r *personRows) add(person, member, line string) {
	if r.lines == nil {
		r.lines = map[string][]string{}
	}
	if _, seen := r.lines[person]; !seen {
		r.people = append(r.people, person)
	}
	r.lines[person] = append(r.lines[person], line)
	if person != member && !strings.HasPrefix(person, member+" (") || len(r.lines[person]) > 1 {
		r.named = append(r.named, person)
	}
}

func (r *personRows) print(w io.Writer) {
	for _, person := range r.people {
		indent := ""
		if slices.Contains(r.named, person) {
			fmt.Fprintln(w, person)
			indent = "  "
		}
		for _, line := range r.lines[person] {
			fmt.Fprintln(w, indent+line)
		}
	}
}
