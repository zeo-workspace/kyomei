package vault

import (
	"errors"
	"fmt"
	"slices"
)

// PersonMe is the operator, whose own machine is the coordinator. Naming a
// member's person PersonMe says the member is another machine of the
// operator's.
const PersonMe = "me"

// PersonName is whose machine the member is: the person the operator named,
// or -- when none was -- the member itself, under its own name. A member that
// merely called itself "me" is not the operator: the name is what `join`
// sent, so only Person can say that.
func (m Member) PersonName() string { return personName(m.Person, m.Name, m.Code) }

// PersonName is whose machine the invite is for.
func (i Invite) PersonName() string { return personName(i.Person, i.Name, "invited") }

func personName(person, name, code string) string {
	switch {
	case person != "":
		return person
	case name == PersonMe:
		return fmt.Sprintf("%s (%s)", name, code)
	default:
		return name
	}
}

// SetPerson says whose machine ref is -- a member, by name, id or code, or an
// invite waiting under that name. An empty person makes it its own again.
func (st *State) SetPerson(ref, person string) error {
	invited := false
	for i := range st.Invites {
		if st.Invites[i].Name == ref {
			st.Invites[i].Person, invited = person, true
		}
	}
	m, err := st.ResolveMember(ref)
	if errors.Is(err, ErrNoSuchMember) && invited {
		return nil
	}
	if err != nil {
		return err
	}
	m.Person = person

	return nil
}

// RevokePerson removes every member that is person's machine, and every
// invite waiting for one, and answers them.
func (st *State) RevokePerson(person string) ([]Member, []Invite, error) {
	var members []Member
	var invites []Invite
	st.Members = slices.DeleteFunc(st.Members, func(m Member) bool {
		if m.PersonName() != person {
			return false
		}
		members = append(members, m)

		return true
	})
	st.Invites = slices.DeleteFunc(st.Invites, func(i Invite) bool {
		if i.PersonName() != person {
			return false
		}
		invites = append(invites, i)

		return true
	})
	if len(members) == 0 && len(invites) == 0 {
		return nil, nil, fmt.Errorf("%w: nobody called %q", ErrNoSuchMember, person)
	}

	return members, invites, nil
}
