package main

import (
	"fmt"
	"os"
	"testing"
)

// TestMain keeps every test in this package off the operator's desktop and off the network: a
// test that drives `run` down a failed renewal would otherwise reach the real
// zeo-systray socket or pop a real notify-send. The tests that exercise the
// notices inject a FakeNotifier through runWith and do not read either value.
func TestMain(m *testing.M) {
	runtimeDir, err := os.MkdirTemp("", "kyomei-runtime-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating a scratch XDG_RUNTIME_DIR:", err)
		os.Exit(1)
	}
	// No test reaches the provider: a proxy nobody listens on refuses every
	// address but loopback, which Go never proxies (the httptest servers).
	offline := "http://127.0.0.1:1"
	for name, value := range map[string]string{
		"KYOMEI_NO_NOTIFY": "1", "XDG_RUNTIME_DIR": runtimeDir,
		"HTTPS_PROXY": offline, "HTTP_PROXY": offline, "https_proxy": offline, "http_proxy": offline,
		"NO_PROXY": "", "no_proxy": "",
		// Unset, the usage cache is under HOME, which every test replaces.
		"XDG_STATE_HOME": "", "KYOMEI_QUOTA": "",
	} {
		if err := os.Setenv(name, value); err != nil {
			fmt.Fprintln(os.Stderr, "setting", name+":", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(runtimeDir)
	os.Exit(code)
}
