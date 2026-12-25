package observability

import "log/slog"

// ---------------------------------------------------------------------------
// The events
// ---------------------------------------------------------------------------

// Event is the name of something the system did, written into every log line as
// one field. A named type rather than a bare string: it is what lets the
// exhaustiveness test of catalog_test.go read every declared event out of this
// file's source and prove that none of them was left without a descriptor.
type Event string

// The fifteen events docs/overview/03-technology.md section 7 says must exist,
// in the order the document lists them, then the ones added since. Adding one is a line here AND a line in
// eventDescriptors below; the test fails on either half alone, naming it.
//
// The values are the strings that reach the log. They are lower-case and
// hyphenated because a log query matches them literally, and a name that
// changes spelling breaks every saved query written against it.
const (
	EventSwitch               Event = "switch"
	EventRenew                Event = "renew"
	EventRenewSkippedCAS      Event = "renew-skipped-cas"
	EventRenewSkippedCooldown Event = "renew-skipped-cooldown"
	EventQuarantine           Event = "quarantine"
	EventCoordinatorStart     Event = "coordinator-start"
	EventEpochBump            Event = "epoch-bump"
	EventStaleEpochRejected   Event = "stale-epoch-rejected"
	EventStartupGuardBlocked  Event = "startup-guard-blocked"
	EventBadgeIssued          Event = "badge-issued"
	EventBadgeDenied          Event = "badge-denied"
	EventVaultBackup          Event = "vault-backup"
	EventVaultRestoreDrill    Event = "vault-restore-drill"
	EventPoll                 Event = "poll"
	EventPollThrottled        Event = "poll-throttled"

	// Added after section 7 (2026-12-02); catalog_test.go lists it under
	// laterEvents with its reason.
	EventRenewFailed Event = "renew-failed"

	// Added with the team coordinator (2026-12-02): a member's lifecycle,
	// which the operator audits as much as the badges themselves.
	EventMemberJoinRequested Event = "member-join-requested"
	EventMemberApproved      Event = "member-approved"
	EventMemberRevoked       Event = "member-revoked"

	// Added with the automatic swap (2026-12-03): a config dir moved to
	// another account because its own reached the dir's threshold, and the
	// warning that no account had the room.
	EventQuotaSwap      Event = "quota-swap"
	EventQuotaExhausted Event = "quota-exhausted"

	// An account whose login is confirmed refused leaves the automatic
	// choices, and comes back with the first read that succeeds (0.11.0).
	EventAccountPaused  Event = "account-paused"
	EventAccountResumed Event = "account-resumed"

	// The same for an account whose plan ended, and for its return once the
	// plan is renewed (2026-12-24). Its login still works, so it is not paused.
	EventPlanEnded   Event = "plan-ended"
	EventPlanResumed Event = "plan-resumed"

	// Added with the one-year token (2026-12-07): a long-lived account bypasses the renewal
	// that every other account's history is made of, so its arrival must leave a trace.
	EventSetupTokenAdded Event = "setup-token-added"

	// Added with the host restore and the folder move (2026-12-17, hub
	// docs/SPIKE-6.79-6.82.md): a refresh token handed out of the vault on
	// purpose, and a folder's records re-keyed to a new path.
	EventHostRestored Event = "host-restored"
	EventDirMoved     Event = "dir-moved"

	// Added with `prune` (0.12.0): choices of the operator were dropped, for
	// folders that no longer exist.
	EventRecordsPruned Event = "records-pruned"

	// Added with `resets use` (2026-12-24): a banked limit reset cannot be
	// given back, so every request to use one leaves a trace, answered or not.
	EventLimitReset Event = "limit-reset"

	// Added with the StopFailure hook (2026-12-24): Claude Code said a turn
	// ended because of its account, before kyomei's own reading did.
	EventSessionFailure Event = "session-failure"

	// Added with the second coordinator (2026-12-24): who renews the team's
	// logins changed hands, or a login came from another machine's copy.
	EventSuccession Event = "succession"
)

// ---------------------------------------------------------------------------
// What each of them means
// ---------------------------------------------------------------------------

// Descriptor is what the catalog knows about one event: how loud it is, and one
// line saying what happened.
type Descriptor struct {
	// Level is the severity, and it carries the meaning section 7 assigns:
	// ERROR = a human must act · WARN = degraded but recovered on its own ·
	// INFO = a business event · DEBUG = off in production. Those four and no
	// others.
	Level slog.Level

	// Description says what happened, in one line, in the past tense. It is
	// written for whoever is reading a log at three in the morning, so it
	// describes the world and not the code that noticed.
	Description string
}

// eventDescriptors is the catalog itself: one entry per event, no more and no
// fewer, in the same order as the constants above.
//
// A composite literal rather than an init() filling a map statement by
// statement. The table is the documentation -- it diffs one line per change,
// and a reviewer can see the whole level assignment at once, which is exactly
// what an imperative build hides.
//
// The entries are unkeyed, {level, description}, and that is deliberate too:
// give Descriptor a third field and every one of the fifteen stops compiling,
// which forces a decision per event instead of fifteen silent zero values.
//
// Unexported on purpose. design.md C8 exports three names -- Event, Descriptor
// and Describe -- and an event's severity is something the logging layer looks
// up, not something a caller enumerates.
var eventDescriptors = map[Event]Descriptor{
	// A business event, and the one the product exists to perform.
	EventSwitch: {slog.LevelInfo, "the active account was switched"},

	// A business event with a consequence worth having on the record: renewing
	// rotates the account's refresh token, so the archived profile is now stale
	// until it is rewritten (section 3.3).
	EventRenew: {slog.LevelInfo, "an account's token was renewed upstream, rotating its refresh token"},

	// DEBUG, and deliberately quieter than the cooldown skip below.
	//
	// This is step 3 of section 3.2 working exactly as designed: the follower's
	// compare-and-swap saw the leader's newer token and returned it without
	// calling Anthropic. Nothing degraded -- the caller got a fresh token -- and
	// it happens N-1 times per renewal storm, so at INFO it would drown the one
	// line that says a rotation actually happened.
	//
	// Off in production, on wherever it is being counted: the phase 1 gate ("20
	// concurrent renewals -> 1 rotation, 19 with renew-skipped-cas") reads this
	// event, and a test run enables DEBUG. That is what DEBUG means here.
	EventRenewSkippedCAS: {slog.LevelDebug, "a renewal returned the token a concurrent leader had already installed, without calling upstream"},

	// WARN, one notch above the CAS skip, and the difference is the reason the
	// two are separate events rather than one with a reason field.
	//
	// Step 4 of section 3.2: the compare-and-swap did NOT save this caller, and
	// it was refused with a soft error because the account is inside its short
	// self-expiring cooldown. Degraded -- somebody did not get a token -- and it
	// recovers on its own when the cooldown expires. That is WARN by section 7's
	// definition, and one shared event would have to pick a single level for two
	// outcomes that differ in exactly this way.
	EventRenewSkippedCooldown: {slog.LevelWarn, "a renewal was refused because the account is inside its post-renewal cooldown"},

	// ERROR: an account leaving the rotation does not come back by itself.
	// Somebody has to re-authenticate it or retire it, which is section 7's
	// definition of the level, and until they do the pool is one account smaller.
	EventQuarantine: {slog.LevelError, "an account was taken out of the rotation and needs a human to bring it back"},

	// Process entry, and a business event: which process holds the coordinator
	// role is the first question asked of any distributed misbehaviour.
	EventCoordinatorStart: {slog.LevelInfo, "this process took the coordinator role"},

	// A business event. The epoch is the fencing token, so this line is what
	// every stale-epoch rejection below is measured against.
	EventEpochBump: {slog.LevelInfo, "the coordination epoch advanced, fencing every holder of the previous one"},

	// WARN: the fencing worked. A node arrived with a superseded epoch and was
	// refused, so nothing was corrupted and the system carried on -- degraded,
	// and recovered on its own. Repeated often it means a node is not catching
	// up, which is what a rate alarm is for, not what a level is for.
	EventStaleEpochRejected: {slog.LevelWarn, "a request carrying a superseded epoch was refused"},

	// WARN rather than ERROR, and this one is worth the sentence.
	//
	// Section 7 calls it "a zombie that refused to take over": a process started
	// while another still holds the coordinator role, and the startup guard
	// stopped it from assuming it. The guard DID ITS JOB -- nothing is corrupted
	// and no one has to act -- so ERROR would page a human for a defence that
	// worked. But a process that started and cannot serve is a degraded state
	// that resolved itself, which is precisely WARN, and it is loud enough that
	// a supervisor restarting the same zombie in a loop is visible.
	EventStartupGuardBlocked: {slog.LevelWarn, "a starting process was blocked from taking the coordinator role while another one holds it"},

	// A business event: a capability was granted, to somebody, at a moment.
	EventBadgeIssued: {slog.LevelInfo, "a badge was issued to a caller"},

	// INFO, paired with badge-issued, and this one is worth the sentence too.
	//
	// A denial is an authorization OUTCOME, not a fault: the boundary decided,
	// and deciding is what it is for. Neither WARN nor ERROR fits section 7's
	// definitions -- nothing degraded and nothing recovered, and no human has to
	// act on a single refusal. Keeping it at the same level as badge-issued is
	// also what makes the pair queryable: issue rate against deny rate is one
	// query over one level, and a spike in denials is a rate alarm rather than a
	// louder line.
	EventBadgeDenied: {slog.LevelInfo, "a badge was refused to a caller"},

	// A business event, and the audit trail invariant I-19 asks for: a backup
	// that is logged is auditable, a backup that is merely performed is promised.
	EventVaultBackup: {slog.LevelInfo, "the vault was backed up"},

	// A business event for the same reason: the drill is what turns a backup
	// into a restore somebody has actually seen work.
	EventVaultRestoreDrill: {slog.LevelInfo, "a restore drill read the vault backup back and verified it"},

	// DEBUG: routine, frequent, and carrying no business meaning of its own. It
	// exists so that a gap in the polling is visible when someone goes looking.
	EventPoll: {slog.LevelDebug, "a periodic poll ran"},

	// WARN: the poll did not run when it was meant to, so what it feeds is
	// staler than configured -- degraded -- and the throttle lifts by itself.
	// It is also the signal that a poll interval is set more aggressively than
	// upstream will tolerate.
	EventPollThrottled: {slog.LevelWarn, "a poll was held back by rate limiting and will be retried"},

	// WARN: the token endpoint could not be reached, answered 5xx or rate
	// limited the call. The account keeps its tokens and the next call retries,
	// so it is degraded and may recover by itself -- unlike quarantine, whose
	// refusal cannot pass. The event carries the failure's code, never the
	// response body.
	EventRenewFailed: {slog.LevelWarn, "a renewal failed for a reason that may pass; the account kept its tokens"},

	// Business events, all three: who asked to join, who the operator let in,
	// and who was cut off -- the membership audit trail. A join request is not
	// a fault even when nobody approves it; it simply expires.
	EventMemberJoinRequested: {slog.LevelInfo, "a machine asked to join the team and waits for the operator"},
	EventMemberApproved:      {slog.LevelInfo, "the operator let a member in, with the accounts it may receive"},
	EventMemberRevoked:       {slog.LevelInfo, "the operator removed a member; its next request is refused"},
	EventQuotaSwap:           {slog.LevelInfo, "a config dir moved to another account because its own reached the dir's threshold, or its plan ended"},
	EventQuotaExhausted:      {slog.LevelWarn, "a config dir is over its threshold, or on a plan that ended, and no account in its pool has the room"},
	EventAccountPaused:       {slog.LevelWarn, "an account's login is refused even with a new token; it is out of the automatic choices"},
	EventAccountResumed:      {slog.LevelInfo, "a paused account was read again; it is back in the automatic choices"},
	EventPlanEnded:           {slog.LevelWarn, "an account's plan has ended; it is out of the automatic choices, and folders on it move"},
	EventPlanResumed:         {slog.LevelInfo, "an account's plan works again; it is back in the automatic choices"},
	EventSetupTokenAdded:     {slog.LevelInfo, "a long-lived setup token was stored as an account that will never renew"},

	// Business events: the host got an account's full login back and the vault
	// stopped renewing it; a folder's records followed it to a new path.
	EventHostRestored: {slog.LevelInfo, "the host's Claude Code got an account's full login back; the vault stopped renewing it"},
	EventDirMoved:     {slog.LevelInfo, "a folder's records were moved to its new path"},

	EventRecordsPruned: {slog.LevelInfo, "the records of folders that no longer exist were dropped"},

	// INFO whatever the outcome: the operator asked for it by hand and reads
	// the answer there. The outcome is an attribute.
	EventLimitReset: {slog.LevelInfo, "the operator asked to use a banked limit reset of an account"},

	// WARN: the session stopped, and the read this causes usually moves its
	// folder. A failure only a human repairs also reaches the desktop.
	EventSessionFailure: {slog.LevelWarn, "a session's turn ended because of its account"},

	// WARN: a coordinator went missing, or came back. Badges kept coming, but
	// somebody should know which machine they come from.
	EventSuccession: {slog.LevelWarn, "the role of coordinator, or a login, passed between the coordinator and a successor"},
}

// Describe returns what the catalog knows about e, and whether it knows it at
// all. An event that is not in the table comes back as the zero Descriptor and
// false, so a caller can tell "no severity assigned" from "assigned DEBUG":
// slog.LevelDebug is -4, but the zero Level is 0, which is INFO.
//
// The exhaustiveness test makes the false branch unreachable for every declared
// constant. It stays reachable for an Event built from a string at run time,
// which is the case this signature exists to answer.
func Describe(e Event) (Descriptor, bool) {
	descriptor, known := eventDescriptors[e]

	return descriptor, known
}
