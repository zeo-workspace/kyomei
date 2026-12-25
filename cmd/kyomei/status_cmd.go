package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
)

// statusView is the --json answer of `status`: what a member machine knows
// about its place in a team without asking anybody but the coordinator.
type statusView struct {
	SchemaVersion int    `json:"schemaVersion"`
	URL           string `json:"url"`
	Name          string `json:"name"`
	MemberID      string `json:"memberId"`
	// Keys is where this machine's member keys are kept: keyring or file.
	Keys string `json:"keys"`
	// Pinned: the coordinator's key came with an invite and every answer is
	// checked against it.
	Pinned      bool              `json:"pinned"`
	Coordinator coordinatorStatus `json:"coordinator"`
	Folders     []folderStatus    `json:"folders"`
	// Watch is whether a `pull --watch` is keeping the folders current.
	Watch watchStatus `json:"watch"`
	// Problems are what makes the command exit 1: each says what is wrong
	// and the command that fixes it. Empty when nothing needs the member.
	Problems []string `json:"problems"`
	// Notices are what keeps a swap policy from acting (policy_health.go):
	// each with its command, none a failure.
	Notices []string `json:"notices"`
	// ReportUsage is whether this machine tells the coordinator its token
	// counts (`kyomei report-usage`); its session counts it always tells.
	ReportUsage bool `json:"reportUsage"`
	// Standby is set on a successor: the copies it keeps, and whether it
	// stands in for the coordinator now.
	Standby *standbyStatus `json:"standby,omitempty"`
}

type coordinatorStatus struct {
	Reachable bool   `json:"reachable"`
	Epoch     uint64 `json:"epoch,omitempty"`
	Error     string `json:"error,omitempty"`
}

// folderStatus is one team folder. State is badge, expired, own-login (a
// login kyomei did not write took the folder) or empty (no credential).
type folderStatus struct {
	ConfigDir string `json:"configDir"`
	Slot      string `json:"slot"`
	Account   int    `json:"account"`
	State     string `json:"state"`
	// OwnAccount is set for a mixed folder that holds one of this machine's
	// own accounts right now instead of the team's.
	OwnAccount  int        `json:"ownAccount,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	SecondsLeft int64      `json:"secondsLeft"`
}

// status answers the question a member asks when the coordinator has gone
// quiet: is it reachable, and how long do my folders have. The folders are
// read from disk, so they are answered even with the coordinator down -- and
// with the keyring locked, when the coordinator cannot be asked at all.
func (a *app) status(ctx context.Context, args []string) error {
	flags := newFlags("status")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	onDisk, joined, err := a.readMemberFile()
	if err != nil {
		return err
	}
	if !joined {
		fmt.Fprintln(a.stderr, "kyomei: this machine has not joined a coordinator")

		return errNothingToDo
	}
	view := statusView{
		SchemaVersion: schemaVersion, URL: onDisk.URL, Name: onDisk.Name, MemberID: onDisk.MemberID,
		Keys: "keyring", Pinned: len(onDisk.CoordinatorPub) > 0, Folders: []folderStatus{},
	}
	if onDisk.Store == storeFile || onDisk.keepInFile {
		view.Keys = "file"
	}
	view.Coordinator = a.coordinatorStatus(ctx)

	dirs := make([]string, 0, len(onDisk.Folders))
	for dir := range onDisk.Folders {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		folder := a.folderStatus(dir, onDisk.Folders[dir])
		folder.OwnAccount = onDisk.Mixed[dir]
		view.Folders = append(view.Folders, folder)
	}

	view.Watch = a.watchStatus()
	usage, _ := a.countedUsage(ctx)
	view.ReportUsage = usage.EnabledFor(onDisk.MemberID)
	view.Standby = a.standbyStatus()
	view.Problems = statusProblems(view)
	view.Notices = []string{}
	if h, err := a.readPolicyHealth(); err == nil {
		view.Notices = append(view.Notices, a.policyNotices(h)...)
	}

	if *asJSON {
		if err := writeJSON(a.stdout, view); err != nil {
			return err
		}

		return problemsError(view.Problems)
	}
	reach := "reachable (epoch " + strconv.FormatUint(view.Coordinator.Epoch, 10) + ")"
	if !view.Coordinator.Reachable {
		reach = "NOT reachable: " + view.Coordinator.Error
	}
	fmt.Fprintf(a.stdout, "coordinator %s  %s\n", view.URL, reach)
	fmt.Fprintf(a.stdout, "member      %s  keys in the %s\n", view.Name, view.Keys)
	if len(view.Folders) == 0 {
		fmt.Fprintln(a.stdout, "folders     none yet (kyomei pull --config-dir DIR)")
	}
	for _, f := range view.Folders {
		left := f.State
		switch f.State {
		case "badge":
			left = "badge good for " + (time.Duration(f.SecondsLeft) * time.Second).Round(time.Minute).String()
		case "expired":
			left = "badge EXPIRED " + (time.Duration(-f.SecondsLeft) * time.Second).Round(time.Minute).String() + " ago"
		case "own-login":
			left = "holds a login of its own (kyomei pull --import-own)"
		case "empty":
			left = "no credential (the next pull writes one)"
		}
		slot := f.Slot
		if f.OwnAccount != 0 {
			slot = fmt.Sprintf("your own account %d (mixed with %s)", f.OwnAccount, f.Slot)
		}
		fmt.Fprintf(a.stdout, "folder      %s  %s  %s\n", f.ConfigDir, slot, left)
	}
	fmt.Fprintf(a.stdout, "watch       %s\n", view.Watch.line(a.now()))
	fmt.Fprintf(a.stdout, "usage       %s\n", reportUsageLine(view.ReportUsage))
	if view.Standby != nil {
		fmt.Fprintf(a.stdout, "standby     %s\n", view.Standby.line(a.now()))
	}
	for _, n := range view.Notices {
		fmt.Fprintf(a.stdout, "notice      %s\n", n)
	}

	return problemsError(view.Problems)
}

// coordinatorStatus asks the coordinator's /readyz, through Access when this
// member has a pair. It needs the member's secrets, so a locked keyring is an
// answer of its own.
func (a *app) coordinatorStatus(ctx context.Context) coordinatorStatus {
	state, err := a.loadMember(ctx)
	if err != nil {
		if errors.Is(err, platform.ErrKeyringLocked) {
			return coordinatorStatus{Error: "the keyring is locked, so the coordinator was not asked"}
		}

		return coordinatorStatus{Error: err.Error()}
	}
	client, err := memberClient(state)
	if err != nil {
		return coordinatorStatus{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ready, err := client.Ready(ctx)
	if err != nil {
		return coordinatorStatus{Error: err.Error()}
	}

	return coordinatorStatus{Reachable: true, Epoch: ready.Epoch}
}

// folderStatus reads what dir holds now.
func (a *app) folderStatus(dir string, account int) folderStatus {
	f := folderStatus{ConfigDir: dir, Account: account, Slot: "t" + strconv.Itoa(account), State: "empty"}
	target, err := a.pullTarget(dir)
	if err != nil {
		return f
	}
	raw, err := platform.ReadFileIfRegular(target.Credentials())
	if err != nil || raw == nil {
		return f
	}
	doc, err := credential.Parse(raw)
	if err != nil {
		return f
	}
	block, err := credential.Account(doc)
	if err != nil {
		return f
	}
	tokens, err := credential.ReadTokens(block)
	if err != nil || tokens.AccessToken == "" {
		return f
	}
	if tokens.RefreshToken != "" {
		f.State = "own-login"

		return f
	}
	expires := time.UnixMilli(tokens.ExpiresAtMillis).UTC()
	f.ExpiresAt, f.SecondsLeft, f.State = &expires, int64(expires.Sub(a.now()).Seconds()), "badge"
	if f.SecondsLeft <= 0 {
		f.State = "expired"
	}

	return f
}
