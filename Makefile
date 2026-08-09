# `make check` is the one command to remember before a push. The gate itself
# lives in scripts/check.sh, and this target invokes it and nothing else: a step
# added here would be a gate that ./scripts/check.sh does not have, and the two
# entry points would stop agreeing.
#
# The path is relative on purpose. This repository's absolute path contains a
# space, and $(CURDIR) would reach the shell unquoted and be split in two.

.PHONY: check
check:
	@./scripts/check.sh

# `make hooks` is the other command, and it is needed exactly once per clone.
#
# It exists because git versions only half of a hook. The file is committed
# (.githooks/pre-push); the setting that makes git run it -- core.hooksPath --
# lives in .git/config, which no clone carries. A fresh `git clone` therefore
# receives the hook and silently does not run it, which is the worst way for a
# gate to be absent. This target is the missing half, in one command, kept in the
# repository so it is at least documented and versioned even though its effect
# cannot be.
#
# The recipe is not silenced: seeing the exact `git config` is what tells the
# reader what changed in their clone, and how to undo it.
.PHONY: hooks
hooks:
	git config core.hooksPath .githooks
	@printf 'hooks active: core.hooksPath = %s\n' "$$(git config --get core.hooksPath)"
