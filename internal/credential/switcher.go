package credential

import (
	"context"
	"encoding/json"
)

// Switcher applies an account to the live credential file. It is the seam the
// Stage 0 invariance harness drives, and nothing in this module implements it:
// the production implementation is ROADMAP 0.8, the atomic switch sequence
// (R7.1).
//
// A declaration and nothing else IS the deliverable. The harness the rest of
// this story builds is a hundred iterations of "switch, then compare", and
// without a seam it could not be written until the switch existed -- so it
// would be written by whoever writes the switch, judging their own work, in
// the same change. Declaring the method first inverts that: the gate is
// already standing and already green against doubles when 0.8 arrives, and
// binding to it costs one type assertion rather than one assertion rewrite.
//
// # Why the interface is declared here and satisfied elsewhere
//
// This package is pure -- no file access, no clock, no randomness, no network
// -- and that is enforced rather than intended: BR-1 keeps every network
// import out of everything reachable from here, and a structural check in this
// package's own tests keeps time, os and every randomness package out of its
// source. A Switcher IMPLEMENTATION is exactly where the file access lives: it
// opens the live credential file, takes locks and writes. The two cannot share
// a package, and the half that has to move is the implementation.
//
// The seam belongs next to Compare because it is the thing whose output
// Compare judges -- the two halves of one gate, named in one place. Declaring
// it in the writer's package instead would point the dependency the wrong way
// and make the pure half import the half that touches disk.
//
// # Why the target is a raw account block and not an Account struct
//
// Inside .credentials.json at Stage 0 the account IS its claudeAiOauth block:
// a JSON object the caller hands over and CR-1 judges the file's after state
// against. Slot number, alias and e-mail -- the fields an Account struct would
// carry -- belong to two stories that have not happened. They are the vault's
// identity (ROADMAP 0.7, the local per-slot vault) and the CLI's resolution
// order (ROADMAP 0.10, switch by number, e-mail or alias). Modelling them here
// would invent a type two stories early and force a rewrite the moment the
// vault decides its own shape, and every double and call site written against
// the guess would be rewritten with it.
//
// It is also the decision Document already makes one level up, for the reason
// Document gives: raw bytes keep what nobody modelled, and a struct drops it
// silently at parse time. A target decoded into a struct and re-encoded on its
// way across this seam would reach the switcher missing whatever field the
// struct did not declare -- and CR-1 compares the after block against this
// same target, so the loss would be built into the thing the gate measures and
// would read as agreement.
//
// # Why context.Context is in the first version
//
// ROADMAP 0.4.2 bounds the lock wait with it: a switch that cannot take the
// three locks has to give up on a deadline and report a stuck lock rather than
// block forever, and the deadline reaches it through the context. Adding the
// parameter later would change every implementation's signature at once -- the
// doubles, the harness call site, and 0.8's real writer -- so carrying an
// argument nobody reads yet is far cheaper than rewriting every signature that
// ever read none.
//
// Naming the type does not give this package a clock, and the distinction is
// the one the purity check above rests on: nothing here calls into ctx, and
// nothing here imports time. The deadline is an implementation's to honour, on
// the far side of the seam where the locks and the filesystem already are.
//
// # One method, and it may widen in 0.8
//
// Accepted and on the record. The harness depends on Switch and on nothing
// else, so a wider interface later is an additive change that breaks no
// assertion; inventing 0.8's full shape now is the more expensive guess. That
// is also why the method says nothing about WHERE the live file is: how a
// switcher learns that is not one fact yet -- the doubles are handed a sandbox
// directory when they are built, and 0.8's writer resolves the location the
// CLI resolves -- and settling it here would decide in this story a question
// two others own.
type Switcher interface {
	// Switch applies target as the credential file's account block, and
	// reports whether it could.
	//
	// It returns an error rather than stopping anything itself, which is
	// R7.2's other half: the caller stops the run and names the
	// implementation and the iteration index, two facts an implementation
	// does not have -- a double writes the same file whether it is iteration
	// 0 or 99, and cannot say which of a hundred it was.
	//
	// It returns no document, and that omission is the whole design of the
	// gate. The caller re-reads the file after the call and judges what
	// LANDED; a Switch that handed back what it wrote would be judged on its
	// own account of its work, and every failure this comparator exists to
	// catch -- a partial write, a whole-file replacement, a blanked token --
	// is precisely the gap between what a writer meant and what the file
	// ended up holding.
	//
	// A nil error is a claim that the switch happened, and it is never taken
	// as one: CR-1 asks the file whether the account block is the requested
	// one, so a no-op that returns nil is reported as damage rather than
	// believed.
	Switch(ctx context.Context, target json.RawMessage) error
}
