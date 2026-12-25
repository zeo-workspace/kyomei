package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
)

func TestC23RosterNamesMembersFromTheVaultAndSplitsOnlineFromOffline(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ms := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	var r coordinator.Roster
	r.Now = now.UnixMilli()
	r.Members = []coordinator.RosterMember{{ID: "m-ana", LastSeen: ms(90 * time.Second)}, {ID: "m-gone", LastSeen: ms(4 * time.Minute)}}
	var out bytes.Buffer
	printRoster(&out, r, map[string]string{"m-ana": "ana"}, "")
	text := out.String()
	for _, want := range []string{"no coordinator holds the baton", "member ana (m-ana) online, seen 1m30s ago", "member m-gone offline, seen 4m0s ago"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
}
