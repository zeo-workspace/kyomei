package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/vault"
)

// cachedReading writes a reading of account 1 into the quota cache the CLI
// reads, as a poll would have.
func cachedReading(t *testing.T, readAt time.Time) {
	t.Helper()
	path := filepath.Join(os.Getenv("XDG_STATE_HOME"), "kyomei", "quota.json")
	store := &quota.Store{Path: path}
	reading := quota.Reading{
		Windows: []quota.Window{
			{Name: quota.FiveHour, Percent: 42, ResetsAt: readAt.Add(3 * time.Hour)},
			{Name: "seven_day", Percent: 61, ResetsAt: readAt.Add(5 * 24 * time.Hour)},
		},
		ReadAt: readAt, ExtraState: quota.ExtraOff,
	}
	if err := store.Update(context.Background(), func(c *quota.Cache) error {
		c.Record(1, reading, nil, readAt)

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func quotaVault(t *testing.T) *vault.Store {
	t.Helper()
	store := seededVault(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "state"))

	return store
}

type quotaJSON struct {
	SchemaVersion int `json:"schemaVersion"`
	Accounts      []struct {
		Number int `json:"number"`
		Usage  *struct {
			Windows []struct {
				Name    string   `json:"name"`
				Percent float64  `json:"percent"`
				Pace    *float64 `json:"pacePoints"`
			} `json:"windows"`
			LastError string `json:"lastError"`
		} `json:"usage"`
	} `json:"accounts"`
}

func TestQuotaJSONShowsTheCachedReadingWithoutReadingTheNetwork(t *testing.T) {
	quotaVault(t)
	cachedReading(t, time.Now().Add(-time.Minute))

	code, stdout, stderr := runCLI("quota", "--json")
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var got quotaJSON
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %s", err, stdout)
	}
	if got.SchemaVersion != schemaVersion || len(got.Accounts) != 2 {
		t.Fatalf("view = %+v", got)
	}
	one := got.Accounts[0].Usage
	if one == nil || len(one.Windows) != 2 || one.Windows[0].Name != quota.FiveHour || one.Windows[0].Percent != 42 {
		t.Fatalf("account 1 usage = %+v", one)
	}
	if one.Windows[1].Pace == nil {
		t.Error("a weekly window carries its pace")
	}
	if got.Accounts[1].Usage != nil {
		t.Error("an account never read has no usage")
	}
}

func TestListJSONCarriesEachAccountsUsage(t *testing.T) {
	quotaVault(t)
	cachedReading(t, time.Now().Add(-time.Minute))

	code, stdout, stderr := runCLI("list", "--json")
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var got quotaJSON
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got.Accounts[0].Usage == nil || got.Accounts[0].Usage.Windows[0].Percent != 42 {
		t.Errorf("list --json usage = %+v", got.Accounts[0].Usage)
	}
}

// FakeUsageEndpoint answers every read with one five-hour window.
type FakeUsageEndpoint struct{ reads int }

func (f *FakeUsageEndpoint) Read(context.Context, string) (quota.Reading, error) {
	f.reads++

	return quota.Reading{Windows: []quota.Window{{Name: quota.FiveHour, Percent: 7}}, ReadAt: time.Now()}, nil
}

func TestQuotaRefreshReadsTheDueAccounts(t *testing.T) {
	quotaVault(t)
	endpoint := &FakeUsageEndpoint{}
	var stdout, stderr bytes.Buffer
	// Both seeded accounts expired long ago and have no refresh token, so
	// neither can be read: each is reported skipped, and nothing is asked.
	code := runWith(context.Background(), []string{"quota", "--refresh", "--json"}, &stdout, &stderr, deps{quota: endpoint})
	if code != exitActed {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var got struct {
		Polled []struct {
			Account int    `json:"account"`
			Skipped string `json:"skipped"`
		} `json:"polled"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Polled) != 2 || got.Polled[0].Skipped != "token" || endpoint.reads != 0 {
		t.Errorf("polled = %+v, reads %d", got.Polled, endpoint.reads)
	}
}
