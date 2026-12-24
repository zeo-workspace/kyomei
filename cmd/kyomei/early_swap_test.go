package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
)

// The whole way: two reads six minutes apart show the window filling, and the
// next tick moves the folder although it is under its threshold.
func TestTickSwapsEarlyOnlyWhenAsked(t *testing.T) {
	h := newCLIHost(t, false)
	h.seedTwo(t)
	dir := h.jail(t, "web")
	mustRun(t, "deliver", "1", "--config-dir", dir)
	mustRun(t, "policy", "--config-dir", dir, "--five-hour", "90")
	store := usageCache(t)
	now := time.Now()
	if err := store.Update(context.Background(), func(c *quota.Cache) error {
		read := func(number int, ago time.Duration, percent float64) {
			at := now.Add(-ago)
			c.Record(number, quota.Reading{
				ReadAt: at, ExtraState: quota.ExtraOff,
				Windows: []quota.Window{{Name: quota.FiveHour, Percent: percent, ResetsAt: now.Add(2 * time.Hour)}},
			}, nil, now)
		}
		read(1, 6*time.Minute, 50)
		read(1, 0, 75)
		read(2, 0, 10)

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	runCLIWith(context.Background(), "tick")
	if !holds(dir, badgeA) {
		t.Fatal("the folder moved under its threshold without --early")
	}
	mustRun(t, "policy", "--config-dir", dir, "--early")
	// Zeo's own call, which does not know the flag, must keep it.
	mustRun(t, "policy", "--config-dir", dir, "--five-hour", "90")
	if _, stdout, _ := runCLIWith(context.Background(), "policy", "--list"); !strings.Contains(stdout, "early") {
		t.Errorf("policy --list does not say it: %s", stdout)
	}
	mustRun(t, "tick")
	if !holds(dir, badgeB) {
		t.Error("the folder did not move early")
	}
}
