package main

import (
	"context"

	"github.com/lucascouts/kyomei/internal/strategy"
)

// policyChoices are the yes-or-no parts of a policy the caller named, nil when
// it did not: each can change alone, and a caller that does not know one
// leaves it as it is.
type policyChoices struct {
	allowExtra, early *bool
}

func (c policyChoices) none() bool { return c.allowExtra == nil && c.early == nil }

func (c policyChoices) apply(p *strategy.Policy) {
	if c.allowExtra != nil {
		p.AllowExtraUsage = *c.allowExtra
	}
	if c.early != nil {
		p.Early = *c.early
	}
}

// choosePolicy changes only those choices of dir's policy.
func (a *app) choosePolicy(ctx context.Context, dir string, choices policyChoices) error {
	configDir, err := a.configDir(dir)
	if err != nil {
		return err
	}

	return a.keyring.Policies.Update(ctx, func(f *strategy.PolicyFile) error {
		entry, ok := f.Dirs[configDir]
		if !ok {
			return usageError{"--allow-extra-usage and --early need a policy: give a threshold too (--five-hour, --weekly or --model)"}
		}
		choices.apply(&entry.Policy)
		f.Dirs[configDir] = entry

		return nil
	})
}

// storedChoices is a policy with nothing but dir's stored choices.
func (a *app) storedChoices(dir string) (strategy.Policy, error) {
	configDir, err := a.configDir(dir)
	if err != nil {
		return strategy.Policy{}, err
	}
	file, err := a.keyring.Policies.Read()
	if err != nil {
		return strategy.Policy{}, err
	}
	stored := file.Dirs[configDir].Policy

	return strategy.Policy{AllowExtraUsage: stored.AllowExtraUsage, Early: stored.Early}, nil
}
