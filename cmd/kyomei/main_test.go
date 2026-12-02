package main

import (
	"fmt"
	"os"
	"testing"
)

// TestMain keeps every test in this package off the operator's desktop: a
// test that drives `run` down a failed renewal would otherwise reach the real
// zeo-systray socket or pop a real notify-send. The tests that exercise the
// notices inject a FakeNotifier through runWith and do not read either value.
func TestMain(m *testing.M) {
	runtimeDir, err := os.MkdirTemp("", "kyomei-runtime-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating a scratch XDG_RUNTIME_DIR:", err)
		os.Exit(1)
	}
	for name, value := range map[string]string{"KYOMEI_NO_NOTIFY": "1", "XDG_RUNTIME_DIR": runtimeDir} {
		if err := os.Setenv(name, value); err != nil {
			fmt.Fprintln(os.Stderr, "setting", name+":", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(runtimeDir)
	os.Exit(code)
}
