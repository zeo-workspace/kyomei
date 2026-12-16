package strategy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPlacementAbsentReadsEmpty(t *testing.T) {
	s := &PlacementStore{Path: filepath.Join(t.TempDir(), "placement.json")}
	got, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Bindings) != 0 || len(got.Disabled) != 0 {
		t.Fatalf("absent file = %+v, want empty", got)
	}
}

func TestPlacementRoundTripsBindingsAndDisabled(t *testing.T) {
	s := &PlacementStore{Path: filepath.Join(t.TempDir(), "kyomei", "placement.json")}
	err := s.Update(context.Background(), func(f *PlacementFile) error {
		f.Bind("/w/a", Binding{Ref: "t4", Email: "x@example.invalid"})
		f.Bind("/w/b", Binding{Ref: RefActive})
		f.SetDisabled(AccountRef{Ref: "2", AccountUUID: "u2"}, true)

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	got, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got.Bindings["/w/a"].Ref != "t4" || got.Bindings["/w/b"].Ref != RefActive {
		t.Errorf("bindings = %+v", got.Bindings)
	}
	if !got.IsDisabled("2") || got.IsDisabled("t2") {
		t.Errorf("disabled = %+v: own 2 only", got.Disabled)
	}

	// Enabling drops the entry; unbinding drops the folder.
	if err := s.Update(context.Background(), func(f *PlacementFile) error {
		f.SetDisabled(AccountRef{Ref: "2"}, false)
		f.Unbind("/w/a")

		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Read()
	if got.IsDisabled("2") || len(got.Disabled) != 0 {
		t.Errorf("enable left %+v", got.Disabled)
	}
	if _, ok := got.Bindings["/w/a"]; ok {
		t.Error("unbind left /w/a")
	}
}

// Hostile: a damaged file is the operator's choices; it is refused, never
// replaced by an empty one.
func TestPlacementDamagedFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "placement.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"bindings":`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &PlacementStore{Path: path}
	if _, err := s.Read(); err == nil {
		t.Fatal("a damaged file read without error")
	}
	if err := s.Update(context.Background(), func(*PlacementFile) error { return nil }); err == nil {
		t.Fatal("an update over a damaged file succeeded")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != `{"version":1,"bindings":` {
		t.Error("the damaged file was overwritten")
	}
}

func TestBindingIdentityMatches(t *testing.T) {
	cases := []struct {
		name        string
		b           Binding
		uuid, email string
		want        bool
	}{
		{"no identity recorded matches anything", Binding{Ref: "4"}, "u", "e", true},
		{"same uuid", Binding{Ref: "4", AccountUUID: "u"}, "u", "other", true},
		{"another uuid is another account, whatever the e-mail", Binding{Ref: "4", AccountUUID: "u", Email: "e"}, "v", "e", false},
		{"no uuid on either side falls back to the e-mail", Binding{Ref: "t4", Email: "e"}, "", "e", true},
		{"a different e-mail without uuid", Binding{Ref: "t4", Email: "e"}, "", "f", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.Identifies(tc.uuid, tc.email); got != tc.want {
				t.Errorf("Identifies(%q, %q) = %v, want %v", tc.uuid, tc.email, got, tc.want)
			}
		})
	}
}
