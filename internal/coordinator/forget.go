package coordinator

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/lucascouts/kyomei/internal/vault"
)

func (k *Keyring) forget(ctx context.Context, dir string) error {
	return k.Store.Update(ctx, func(st *vault.State) error {
		st.ForgetDelivery(dir)

		return nil
	})
}

// Forget drops dir from the redelivery list and nothing else: no renewal, no
// badge rewritten or removed anywhere. It answers the directory as the list
// held it, matched on the cleaned absolute path so `a/./b/` finds `a/b`, and
// false when dir was not on the list. Asked 2026-12-01 for a caller that
// deletes a scratch directory it had a badge delivered to: Redeliver forgets
// a vanished directory too, but it also renews an account with under an hour
// left and rewrites every other badge, which is not the caller's business.
func (k *Keyring) Forget(ctx context.Context, dir string) (string, bool, error) {
	want, err := filepath.Abs(dir)
	if err != nil {
		return "", false, fmt.Errorf("resolving %s: %w", dir, err)
	}
	want = filepath.Clean(want)

	var forgotten string
	err = k.Store.Update(ctx, func(st *vault.State) error {
		for _, d := range st.Deliveries {
			held, err := filepath.Abs(d.ConfigDir)
			if err != nil || filepath.Clean(held) != want {
				continue
			}
			forgotten = d.ConfigDir

			break
		}
		if forgotten == "" {
			return nil
		}
		st.ForgetDelivery(forgotten)

		return nil
	})
	if err != nil {
		return "", false, err
	}

	return forgotten, forgotten != "", nil
}
