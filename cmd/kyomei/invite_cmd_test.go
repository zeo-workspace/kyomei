package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// invited runs `team invite` on the rig's coordinator and answers the line,
// the code, and a file holding the code for `join --code-file`.
func (r *memberRig) invited(t *testing.T, extra ...string) (inviteView, string) {
	t.Helper()
	args := append([]string{"team", "invite", "nei", "--accounts", "1", "--url", r.url, "--json"}, extra...)
	code, stdout, stderr := r.cli(context.Background(), args...)
	if code != exitActed {
		t.Fatalf("team invite exit %d: %s", code, stderr)
	}
	var view inviteView
	if err := json.Unmarshal([]byte(stdout), &view); err != nil {
		t.Fatalf("invite view = %s (%v)", stdout, err)
	}
	codeFile := filepath.Join(t.TempDir(), "code")
	if err := os.WriteFile(codeFile, []byte(view.Code+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	return view, codeFile
}

// What the operator asked for: one pasted line, one code said aloud, and the
// member is in -- no code read back, no approve step.
func TestOneLineAndASpokenCodeJoinAMember(t *testing.T) {
	r := newMemberRig(t)
	view, codeFile := r.invited(t, "--access-id", "id.access", "--access-secret-file", r.accessSecretFile(t))
	if !strings.HasPrefix(view.Invite, "kyomei1.") || strings.Contains(view.Invite, rigAccessSecret) || len(view.Code) != 9 {
		t.Fatalf("invite view = %+v", view)
	}

	code, _, stderr := r.cli(context.Background(), "join", "--invite", view.Invite, "--code-file", codeFile)
	if code != exitActed {
		t.Fatalf("join --invite exit %d: %s", code, stderr)
	}
	if strings.Contains(stderr, "team approve") {
		t.Errorf("an invited join still asks for an approval: %s", stderr)
	}
	// In at once: the pull works with no approve step.
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Fatalf("pull right after the invited join exit %d: %s", code, stderr)
	}
	var state memberState
	raw, _ := os.ReadFile(r.memberFile)
	_ = json.Unmarshal(raw, &state)
	if state.Name != "nei" || state.URL != r.url || state.AccessID != "id.access" || len(state.CoordinatorPub) == 0 {
		t.Errorf("member.json after an invited join = %+v; want the invite's name, address, Access id and the coordinator's key", state)
	}
	if found := r.secretsInFile(t); len(found) != 0 {
		t.Errorf("member.json holds %v after an invited join", found)
	}
	// The Access secret travelled inside the invite and ended in the keyring.
	item := r.secrets.items[secretKey(memberSecretAttrs(state.MemberID))]
	if !strings.Contains(string(item), rigAccessSecret) {
		t.Error("the Access secret from the invite is not in the keyring")
	}
	if st, _ := r.store.Read(); len(st.Invites) != 0 || len(st.Members) != 1 || st.Members[0].Pending {
		t.Errorf("coordinator after the join: %d invite(s), members %+v", len(st.Invites), st.Members)
	}
}

func TestAWrongCodeOpensNothingAndCostsTheInviteNothing(t *testing.T) {
	r := newMemberRig(t)
	view, _ := r.invited(t)
	wrong := filepath.Join(t.TempDir(), "wrong")
	_ = os.WriteFile(wrong, []byte("0000-0000\n"), 0o600)
	code, _, stderr := r.cli(context.Background(), "join", "--invite", view.Invite, "--code-file", wrong)
	if code != exitError || !strings.Contains(stderr, "does not open") {
		t.Errorf("join with a wrong code exit %d, want 1: %s", code, stderr)
	}
	if _, err := os.Stat(r.memberFile); err == nil {
		t.Error("a join that opened nothing wrote member.json")
	}
	if st, _ := r.store.Read(); len(st.Invites) != 1 {
		t.Error("a wrong code on the member's side reached the coordinator's invite")
	}
}

func TestAnInviteWorksOnce(t *testing.T) {
	r := newMemberRig(t)
	view, codeFile := r.invited(t)
	if code, _, stderr := r.cli(context.Background(), "join", "--invite", view.Invite, "--code-file", codeFile); code != exitActed {
		t.Fatalf("first join exit %d: %s", code, stderr)
	}
	// A second machine got hold of the same line and the same code.
	t.Setenv("KYOMEI_MEMBER", filepath.Join(t.TempDir(), "second", "member.json"))
	code, _, stderr := r.cli(context.Background(), "join", "--invite", view.Invite, "--code-file", codeFile)
	if code != exitBlocked || !strings.Contains(stderr, "already used") {
		t.Errorf("a reused invite exit %d, want 3: %s", code, stderr)
	}
	if _, err := os.Stat(os.Getenv("KYOMEI_MEMBER")); err == nil {
		t.Error("a refused join left a member file behind")
	}
}

func TestAnExpiredInviteIsRefusedBeforeAnythingIsSent(t *testing.T) {
	r := newMemberRig(t)
	view, codeFile := r.invited(t, "--valid", "1ns")
	code, _, stderr := r.cli(context.Background(), "join", "--invite", view.Invite, "--code-file", codeFile)
	if code != exitError || !strings.Contains(stderr, "expired") {
		t.Errorf("join with an expired invite exit %d, want 1: %s", code, stderr)
	}
}

func TestTheOperatorSeesAndRevokesInvites(t *testing.T) {
	r := newMemberRig(t)
	r.invited(t)
	_, stdout, _ := r.cli(context.Background(), "team", "list")
	if !strings.Contains(stdout, "nei") || !strings.Contains(stdout, "invited") {
		t.Errorf("team list does not show the waiting invite: %q", stdout)
	}
	if code, _, stderr := r.cli(context.Background(), "team", "revoke", "nei"); code != exitActed {
		t.Fatalf("revoking an invite exit %d: %s", code, stderr)
	}
	if st, _ := r.store.Read(); len(st.Invites) != 0 {
		t.Error("the invite survived its revocation")
	}
}

// --confirm keeps the operator's approval: the join waits, and approving it
// needs no --accounts because the invite already named them.
func TestAnInviteWithConfirmStillAsksTheOperator(t *testing.T) {
	r := newMemberRig(t)
	view, codeFile := r.invited(t, "--confirm")
	code, stdout, stderr := r.cli(context.Background(), "join", "--invite", view.Invite, "--code-file", codeFile)
	if code != exitActed || !strings.Contains(stderr, "team approve") {
		t.Fatalf("join under --confirm exit %d, and must name the approval: %s", code, stderr)
	}
	if code, _, _ := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitBlocked {
		t.Errorf("pull before the operator confirmed exit %d, want 3", code)
	}
	if code, _, stderr := r.cli(context.Background(), "team", "approve", strings.TrimSpace(stdout)); code != exitActed {
		t.Fatalf("approve without --accounts exit %d: %s", code, stderr)
	}
	if code, _, stderr := r.cli(context.Background(), "pull", "--config-dir", r.jail); code != exitActed {
		t.Errorf("pull after the confirmation exit %d: %s", code, stderr)
	}
}

func TestAnInviteNeedsTheAddressMembersUse(t *testing.T) {
	r := newMemberRig(t)
	code, _, stderr := r.cli(context.Background(), "team", "invite", "nei", "--accounts", "1")
	if code != exitError || !strings.Contains(stderr, "--url") {
		t.Errorf("team invite with no address known exit %d, want 1 naming --url: %s", code, stderr)
	}
}
