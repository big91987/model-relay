#!/bin/sh
# Minimal reproduction of the verify-change go-relay/go-tests-browser
# "[setup failed]" gate outcome (receipt 20261201T175027Z-4074926990).
# Builds ./internal/relay and ./tests/browser from a gate-equivalent
# dependency-clean copy of the worktree (gitignored build output excluded),
# then proves both packages compile once the console dist exists.
set -e
repo="$(git rev-parse --show-toplevel)"
work="${TMPDIR:-/tmp}/relay-dist-repro-$$"
rm -rf "$work" && mkdir -p "$work"
git -C "$repo" ls-files -co --exclude-standard -z |
  rsync -0 -a --files-from=- --exclude='internal/relay/web/dist' "$repo/" "$work/"
export GOCACHE="$repo/.cache/go-build"
echo "== phase 1: dependency-clean copy (no internal/relay/web/dist)"
if (cd "$work" && go build ./internal/relay ./tests/browser) 2>&1; then
  echo "phase1: UNEXPECTED build success"
else
  echo "phase1: setup failure reproduced (matches gate log)"
fi
echo "== phase 2: same copy with console dist restored"
mkdir -p "$work/internal/relay/web"
cp -R "$repo/internal/relay/web/dist" "$work/internal/relay/web/dist"
if (cd "$work" && go build ./internal/relay ./tests/browser) 2>&1; then
  echo "phase2: both packages compile with dist present"
else
  echo "phase2: UNEXPECTED build failure"
fi
rm -rf "$work"
