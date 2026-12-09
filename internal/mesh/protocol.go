package mesh

import (
	"errors"
	"net/http"
	"strconv"
)

// The wire carries a protocol number in both directions, so that either side
// can refuse a peer too old to be safe to talk to. A security fix that needs
// both sides raises MinProtocol in one release, and every older peer is told
// to upgrade instead of being served (docs/TEAM-MEMBER-PROPOSAL.md §9).
const (
	// Protocol is what this build speaks. 1 is kyomei 0.4.0 to 0.7.0, which
	// sent no header at all; 2 added the header, signs it, and binds it into
	// every sealed badge.
	Protocol = 2
	// MinProtocol is the oldest peer this build talks to.
	MinProtocol = 2
	// MinProtocolRelease is the first kyomei release speaking MinProtocol: the
	// version a refused peer is told to upgrade to.
	MinProtocolRelease = "0.8.0"

	// ProtocolHeader carries the sender's Protocol on every request and every
	// answer.
	ProtocolHeader = "Kyomei-Protocol"
)

// ErrUpgradeRequired reports a coordinator that refuses this build as too
// old. Only a newer kyomei on this machine changes the answer.
var ErrUpgradeRequired = errors.New("mesh: the coordinator needs a newer kyomei on this machine")

// ErrCoordinatorTooOld reports a coordinator speaking a protocol below
// MinProtocol. Its answer is not acted on, whatever it says.
var ErrCoordinatorTooOld = errors.New("mesh: the coordinator runs a kyomei too old for this machine (it needs " + MinProtocolRelease + " or newer)")

// ProtocolOf reads the protocol a peer declares. No header, or one that is
// not a positive integer, is protocol 1: the builds that predate the header.
func ProtocolOf(h http.Header) int {
	n, err := strconv.Atoi(h.Get(ProtocolHeader))
	if err != nil || n < 1 {
		return 1
	}

	return n
}
