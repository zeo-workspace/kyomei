// Package sensor reads what Claude Code leaves on this machine: the token
// counts in its transcripts, and which account each folder held when they were
// written. Never a conversation -- see transcript.go for the four things read. It
// also takes what Claude Code's StopFailure hook reports (stop_failure.go).
package sensor
