package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/sensor"
)

const (
	// accountDialogEnv is read by Claude Code 2.1.356 and documented nowhere:
	// a version that stops reading it simply asks again.
	accountDialogEnv = "CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG"
	hookBinary       = "kyomei-hook"
	hookArgument     = "stop-failure"
	stopFailureEvent = "StopFailure"
)

// claudeSettingsView is `claude-settings --json`.
type claudeSettingsView struct {
	SchemaVersion int    `json:"schemaVersion"`
	Path          string `json:"path"`
	// AccountDialog is ask or skip; ReportFailures on or off.
	AccountDialog  string `json:"accountDialog"`
	ReportFailures string `json:"reportFailures"`
	Changed        bool   `json:"changed"`
}

// claudeSettings shows or changes two choices in a Claude Code user settings
// file. Both are off until somebody asks for them: the file is the user's.
func (a *app) claudeSettings(args []string) error {
	fs := newFlags("claude-settings")
	dir := fs.String("config-dir", "", "the Claude Code configuration directory (default: this host's)")
	dialog := fs.String("account-dialog", "", "ask or skip")
	report := fs.String("report-failures", "", "on or off")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, args, 0); err != nil {
		return err
	}
	if !slices.Contains([]string{"", "ask", "skip"}, *dialog) {
		return usageError{"--account-dialog takes ask or skip"}
	}
	if !slices.Contains([]string{"", "on", "off"}, *report) {
		return usageError{"--report-failures takes on or off"}
	}
	target, err := a.pullTarget(*dir)
	if err != nil {
		return err
	}
	file := filepath.Join(target.ConfigDir, "settings.json")
	changing := *dialog != "" || *report != ""
	settings, mode, err := readClaudeSettings(file, changing)
	if err != nil {
		return err
	}
	before, err := settings.indented()
	if err != nil {
		return fmt.Errorf("encoding %s: %w", file, err)
	}
	if *dialog != "" {
		if settings, err = withAccountDialog(settings, *dialog == "skip"); err != nil {
			return fmt.Errorf("changing %s: %w", file, err)
		}
	}
	if *report != "" {
		if settings, err = withFailureHook(settings, *report == "on"); err != nil {
			return fmt.Errorf("changing %s: %w", file, err)
		}
	}
	after, err := settings.indented()
	if err != nil {
		return fmt.Errorf("encoding %s: %w", file, err)
	}
	view := claudeSettingsView{SchemaVersion: schemaVersion, Path: file, Changed: !bytes.Equal(before, after)}
	if view.AccountDialog, view.ReportFailures, err = describeClaudeSettings(settings); err != nil {
		return fmt.Errorf("reading %s: %w", file, err)
	}
	if view.Changed {
		if err := platform.WriteFileAtomic(file, after, mode); err != nil {
			return err
		}
	}

	return a.printClaudeSettings(view, changing, *dialog, *asJSON)
}

func (a *app) printClaudeSettings(view claudeSettingsView, changing bool, dialog string, asJSON bool) error {
	if asJSON {
		if err := writeJSON(a.stdout, view); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(a.stdout, "%s\n  account dialog   %s\n  report failures  %s\n", a.tilde(view.Path), view.AccountDialog, view.ReportFailures)
	}
	if changing && !view.Changed {
		return errNothingToDo
	}
	if view.Changed && dialog == "skip" {
		fmt.Fprintln(a.stderr, "kyomei: sessions already open keep asking until they are restarted. From now on a "+
			"conversation continues on the account a folder is moved to without a question, and that account's "+
			"organization receives its history")
	}

	return nil
}

// readClaudeSettings reads file and its mode. A link is followed only to read:
// a Zeo project's settings.json is one, to the host's, and writing it for one
// project would change every project.
func readClaudeSettings(file string, changing bool) (jsonObject, fs.FileMode, error) {
	mode := fs.FileMode(0o600)
	info, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return jsonObject{}, mode, nil
	case err != nil:
		return nil, 0, fmt.Errorf("inspecting %s: %w", file, err)
	case info.Mode()&fs.ModeSymlink != 0:
		real, err := filepath.EvalSymlinks(file)
		if err != nil {
			return nil, 0, fmt.Errorf("following %s: %w", file, err)
		}
		if changing {
			return nil, 0, fmt.Errorf("%s is a link to %s, which other folders may share, so it was not changed; "+
				"to change it for all of them: kyomei claude-settings --config-dir %s", file, real, shellQuote(filepath.Dir(real)))
		}
		file = real
	default:
		mode = info.Mode().Perm()
	}
	raw, err := platform.ReadFileIfRegular(file)
	if err != nil {
		return nil, 0, err
	}
	settings, err := parseJSONObject(raw)
	if err != nil {
		return nil, 0, fmt.Errorf("%s was left as it is: %w", file, err)
	}

	return settings, mode, nil
}

// withAccountDialog sets or clears the variable in the settings' env block. It
// has to be the user's settings: Claude Code ignores a project's.
func withAccountDialog(settings jsonObject, skip bool) (jsonObject, error) {
	env, err := settings.child("env")
	if err != nil {
		return nil, err
	}
	if skip {
		return settings.setChild("env", env.set(accountDialogEnv, json.RawMessage(`"1"`)))
	}
	if _, set := env.get(accountDialogEnv); !set {
		return settings, nil
	}

	return settings.setChild("env", env.without(accountDialogEnv))
}

// withFailureHook adds or removes kyomei's StopFailure hook, and only that one.
func withFailureHook(settings jsonObject, on bool) (jsonObject, error) {
	hooks, err := settings.child("hooks")
	if err != nil {
		return nil, err
	}
	groups, err := hookGroups(hooks)
	if err != nil {
		return nil, err
	}
	command := ""
	if on {
		path, err := exec.LookPath(hookBinary)
		if err != nil {
			return nil, fmt.Errorf("%s is not on PATH, so Claude Code could not run it: %w", hookBinary, err)
		}
		if path, err = filepath.Abs(path); err != nil {
			return nil, fmt.Errorf("resolving %s: %w", hookBinary, err)
		}
		command = shellQuote(path) + " " + hookArgument
	}
	kept, found, err := dropFailureHook(groups, command)
	if err != nil {
		return nil, err
	}
	if (on && found || !on) && len(kept) == len(groups) {
		return settings, nil
	}
	if on && !found {
		added, err := failureHook(command)
		if err != nil {
			return nil, err
		}
		kept = append(kept, added)
	}
	if len(kept) == 0 {
		return settings.setChild("hooks", hooks.without(stopFailureEvent))
	}
	encoded := append(append([]byte{'['}, bytes.Join(rawBytes(kept), []byte{','})...), ']')

	return settings.setChild("hooks", hooks.set(stopFailureEvent, encoded))
}

func rawBytes(values []json.RawMessage) [][]byte {
	out := make([][]byte, len(values))
	for i, v := range values {
		out[i] = v
	}

	return out
}

func failureHook(command string) (json.RawMessage, error) {
	var quoted bytes.Buffer
	if err := writeJSONString(&quoted, command); err != nil {
		return nil, err
	}

	return json.RawMessage(fmt.Sprintf(`{"matcher":%q,"hooks":[{"type":"command","command":%s,"timeout":5}]}`,
		strings.Join(sensor.AccountFailures, "|"), quoted.Bytes())), nil
}

func hookGroups(hooks jsonObject) ([]json.RawMessage, error) {
	raw, ok := hooks.get(stopFailureEvent)
	if !ok {
		return nil, nil
	}
	var groups []json.RawMessage
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, fmt.Errorf("%q is not a list: %w", stopFailureEvent, err)
	}

	return groups, nil
}

// dropFailureHook is groups without the ones holding nothing but kyomei's hook,
// and whether there was any. One that already runs keep is left alone, so
// asking twice changes nothing. A group the user put it in beside a hook of
// their own is refused rather than rewritten.
func dropFailureHook(groups []json.RawMessage, keep string) ([]json.RawMessage, bool, error) {
	var kept []json.RawMessage
	found, current := false, false
	for _, raw := range groups {
		commands, ours, err := commandsOf(raw)
		if err != nil {
			return nil, false, err
		}
		if ours == 0 {
			kept = append(kept, raw)

			continue
		}
		if ours != len(commands) {
			return nil, false, fmt.Errorf("its %s hook shares an entry with another hook; separate them first", stopFailureEvent)
		}
		found = true
		if !current && len(commands) == 1 && commands[0] == keep {
			current = true
			kept = append(kept, raw)
		}
	}

	return kept, found && (keep == "" || current), nil
}

// commandsOf is a hook group's commands, and how many are kyomei's.
func commandsOf(group json.RawMessage) (commands []string, ours int, err error) {
	var decoded struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(group, &decoded); err != nil {
		return nil, 0, fmt.Errorf("a %s entry is not a hook: %w", stopFailureEvent, err)
	}
	for _, h := range decoded.Hooks {
		commands = append(commands, h.Command)
		if strings.Contains(h.Command, hookBinary) && strings.HasSuffix(h.Command, " "+hookArgument) {
			ours++
		}
	}

	return commands, ours, nil
}

func describeClaudeSettings(settings jsonObject) (dialog, report string, err error) {
	dialog, report = "ask", "off"
	env, err := settings.child("env")
	if err != nil {
		return "", "", err
	}
	var value string
	if raw, ok := env.get(accountDialogEnv); ok && json.Unmarshal(raw, &value) == nil && (value == "1" || value == "true") {
		dialog = "skip"
	}
	hooks, err := settings.child("hooks")
	if err != nil {
		return "", "", err
	}
	groups, err := hookGroups(hooks)
	if err != nil {
		return "", "", err
	}
	for _, group := range groups {
		if _, ours, err := commandsOf(group); err == nil && ours > 0 {
			report = "on"
		}
	}

	return dialog, report, nil
}

// setChild puts child under key, and takes the key out when child is empty.
func (o jsonObject) setChild(key string, child jsonObject) (jsonObject, error) {
	if len(child) == 0 {
		return o.without(key), nil
	}
	encoded, err := child.encode()
	if err != nil {
		return nil, err
	}

	return o.set(key, encoded), nil
}

// shellQuote quotes a path for a shell, when it needs it.
func shellQuote(path string) string {
	if !strings.ContainsFunc(path, func(r rune) bool {
		return !strings.ContainsRune("/._-+", r) && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	}) {
		return path
	}

	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
