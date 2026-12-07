package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"
)

// setupTokenCost is what a long-lived token gives up, printed every time one is added (ROADMAP
// 13.1: "ship it with its warning attached"). What it says was measured on 2026-12-06
// (docs/briefing/scripts/setup-token-badge-probe).
const setupTokenCost = `kyomei: a setup token is an escape hatch, not the usual way in:
  - it cannot be renewed: it works for a year from when it was minted, then a new one must be added;
  - its usage cannot be read, so it is never picked by the automatic swap; choose it by hand;
  - whoever holds it keeps the access until it is revoked at https://claude.ai/settings/claude-code;
  - kyomei cannot tell whose account it is: name it with --alias.
`

// addSetupToken stores a `claude setup-token` as a long-lived account. The token is read from
// file ("-" is stdin) or, without one, from the terminal with echo off -- never from an argument,
// which ps(1) and the shell history would keep.
func (a *app) addSetupToken(ctx context.Context, file, alias string) error {
	token, err := readSetupToken(file)
	if err != nil {
		return err
	}
	stored, created, err := a.keyring.AddSetupToken(ctx, token, alias)
	if err != nil {
		return err
	}
	verb := "updated"
	if created {
		verb = "added"
	}
	fmt.Fprint(a.stderr, setupTokenCost)
	fmt.Fprintf(a.stderr, "kyomei: %s account %d (%s), a setup token\n", verb, stored.Number, orDash(stored.Alias))
	fmt.Fprintln(a.stdout, stored.Number)

	return nil
}

func readSetupToken(file string) (string, error) {
	var raw []byte
	var err error
	switch file {
	case "":
		tty, openErr := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if openErr != nil {
			return "", fmt.Errorf("no terminal to paste the token on (use --token-file): %w", openErr)
		}
		defer func() { _ = tty.Close() }()
		fmt.Fprint(tty, "Setup token (input hidden): ")
		raw, err = term.ReadPassword(int(tty.Fd()))
		fmt.Fprintln(tty)
	case "-":
		// A token, not a file: 4 KiB bounds a mistaken pipe.
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
	default:
		raw, err = os.ReadFile(file)
	}
	if err != nil {
		return "", fmt.Errorf("reading the setup token: %w", err)
	}
	token := string(bytes.TrimSpace(raw))
	if token == "" {
		return "", errors.New("the setup token is empty")
	}

	return token, nil
}
