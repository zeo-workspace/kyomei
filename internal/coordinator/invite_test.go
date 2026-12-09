package coordinator

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/vault"
)

// invite records an invite on the coordinator the way `team invite` does and
// answers its id and the proof key a member derives from the spoken code.
func (s *served) invite(t *testing.T, name string, confirm bool, accounts ...int) (string, []byte) {
	t.Helper()
	_, proofKey, err := mesh.SealInvite("K7Q4-XZ9M", mesh.InvitePayload{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := s.f.keyring.Store.Update(context.Background(), func(st *vault.State) error {
		id, _ = vault.NewInviteID()
		_, err := st.AddInvite(id, name, accounts, proofKey, confirm, testNow, 24*time.Hour)

		return err
	}); err != nil {
		t.Fatal(err)
	}

	return id, proofKey
}

func (s *served) coordinatorPub(t *testing.T) ed25519.PublicKey {
	t.Helper()
	state, err := s.f.keyring.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	key, err := state.EnsureCoordinatorKey()
	if err != nil {
		t.Fatal(err)
	}

	return key.Public().(ed25519.PublicKey)
}

// The point of the invite: no code read back, no second step for the
// operator. A valid proof is the approval.
func TestAnInvitedJoinIsApprovedByItsProof(t *testing.T) {
	s := newServed(t)
	id, proofKey := s.invite(t, "nei", false, 1)
	nei := memberOf(t, s.http.URL)
	nei.CoordinatorPub = s.coordinatorPub(t)
	proof := mesh.JoinProof(proofKey, id, nei.Keys.SignPublic(), nei.Keys.EncPublic())
	joined, err := nei.JoinWithInvite(context.Background(), id, proof)
	if err != nil || !joined.Approved {
		t.Fatalf("invited join = %+v, %v; want approved", joined, err)
	}
	nei.MemberID = joined.MemberID
	resp, err := nei.Badges(context.Background())
	if err != nil || len(resp.Badges) != 1 {
		t.Fatalf("badges right after an invited join = %+v, %v", resp, err)
	}
	state, _ := s.f.keyring.Store.Read()
	if m := state.FindMember(joined.MemberID); m == nil || m.Name != "nei" {
		t.Errorf("the member is %+v; its name comes from the invite, not from the request", m)
	}

	// Replayed: the same proof for the same keys, after the invite was used.
	if _, err := nei.JoinWithInvite(context.Background(), id, proof); !errors.Is(err, mesh.ErrInviteRefused) {
		t.Errorf("a replayed join: err = %v, want ErrInviteRefused", err)
	}
	// Reused by someone else who opened the same line.
	other := memberOf(t, s.http.URL)
	if _, err := other.JoinWithInvite(context.Background(), id, mesh.JoinProof(proofKey, id, other.Keys.SignPublic(), other.Keys.EncPublic())); !errors.Is(err, mesh.ErrInviteRefused) {
		t.Errorf("a reused invite: err = %v, want ErrInviteRefused", err)
	}
}

func TestAWrongCodeDoesNotRedeemAnInvite(t *testing.T) {
	s := newServed(t)
	id, _ := s.invite(t, "nei", false, 1)
	// The proof key someone derives from a wrong code.
	_, wrongKey, _ := mesh.SealInvite("K7Q4-XZ9N", mesh.InvitePayload{})
	guess := memberOf(t, s.http.URL)
	if _, err := guess.JoinWithInvite(context.Background(), id, mesh.JoinProof(wrongKey, id, guess.Keys.SignPublic(), guess.Keys.EncPublic())); !errors.Is(err, mesh.ErrInviteRefused) {
		t.Fatalf("a join with a wrong code: err = %v, want ErrInviteRefused", err)
	}
	// And the invite is still there for the person it was meant for.
	state, _ := s.f.keyring.Store.Read()
	if len(state.Invites) != 1 {
		t.Error("a wrong guess consumed the invite")
	}
}

func TestAnInviteWithConfirmWaitsForTheOperator(t *testing.T) {
	s := newServed(t)
	id, proofKey := s.invite(t, "nei", true, 1)
	nei := memberOf(t, s.http.URL)
	joined, err := nei.JoinWithInvite(context.Background(), id, mesh.JoinProof(proofKey, id, nei.Keys.SignPublic(), nei.Keys.EncPublic()))
	if err != nil || joined.Approved {
		t.Fatalf("join under --confirm = %+v, %v; want pending", joined, err)
	}
	nei.MemberID = joined.MemberID
	if _, err := nei.Badges(context.Background()); !errors.Is(err, mesh.ErrPending) {
		t.Errorf("badges before the operator confirmed: err = %v, want ErrPending", err)
	}
}

// TLS ends at Cloudflare. A member that joined by invite checks every answer
// against the key the invite carried, refusals included.
func TestAPinnedMemberRefusesAnswersNotSignedByItsCoordinator(t *testing.T) {
	s := newServed(t)
	s.approve(t, 1)
	s.member.CoordinatorPub = s.coordinatorPub(t)
	if _, err := s.member.Badges(context.Background()); err != nil {
		t.Fatalf("badges from the pinned coordinator: %v", err)
	}
	if _, err := s.member.Wait(context.Background(), "stale"); err != nil {
		t.Errorf("wait from the pinned coordinator: %v", err)
	}
	// A refusal is signed too: "pending" must come from the coordinator.
	waiting := memberOf(t, s.http.URL)
	waiting.CoordinatorPub = s.coordinatorPub(t)
	joined, err := waiting.Join(context.Background(), "bia")
	if err != nil {
		t.Fatalf("join against the pinned coordinator: %v", err)
	}
	waiting.MemberID = joined.MemberID
	if _, err := waiting.Badges(context.Background()); !errors.Is(err, mesh.ErrPending) {
		t.Errorf("a signed refusal: err = %v, want ErrPending", err)
	}

	impostor, _, _ := ed25519.GenerateKey(rand.Reader)
	s.member.CoordinatorPub = impostor
	if _, err := s.member.Badges(context.Background()); !errors.Is(err, mesh.ErrNotTheCoordinator) {
		t.Errorf("badges with another key pinned: err = %v, want ErrNotTheCoordinator", err)
	}
}

func TestTheCoordinatorRecordsItsPublicAddress(t *testing.T) {
	s := newServed(t)
	s.server.PublicURL = "https://kyomei.example.invalid"
	if _, err := s.server.TakeRole(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, _ := s.f.keyring.Store.Read()
	if state.PublicURL != "https://kyomei.example.invalid" || len(state.CoordinatorKey) != ed25519.SeedSize {
		t.Errorf("after taking the role: publicUrl %q, key of %d bytes", state.PublicURL, len(state.CoordinatorKey))
	}
}
