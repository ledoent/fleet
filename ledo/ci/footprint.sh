#!/usr/bin/env bash
# Keeps the fork inside its agreed footprint. Fails if:
#   1. the branch changes an upstream file outside the short allowlist below;
#   2. anything under ee/ differs from upstream;
#   3. a ledo package (or its tests) imports an ee/ package directly, or the
#      ledo frontend imports from ee/ (upstream's own server/fleet links two
#      ee/ packages; that is upstream's dependency, not ours, and is allowed);
#   4. the Premium licence bypass commit is anywhere in the history.
#
# Usage: ledo/ci/footprint.sh <upstream-ref>
#   <upstream-ref> is the upstream release the branch is built on, e.g.
#   fleet-v5.0.0. Needs full history (actions/checkout fetch-depth: 0).
set -euo pipefail

base="${1:?usage: footprint.sh <upstream-ref>}"
cd "$(git rev-parse --show-toplevel)"

# The licence bypass: rewrites ee/server/licensing to grant Premium. It must
# never reach a build of this fork.
license_bypass=bc9842f4cdad0d643fc8d618d235f206a336a32b

# Upstream files the fork may change. Everything else it adds lives under
# ledo/ or frontend/ledo/.
allowed_upstream=(
  cmd/fleet/serve.go
  frontend/router/index.tsx
  frontend/components/top_nav/SiteTopNav/navItems.ts
  frontend/index.scss
  .github/workflows/build-patch.yml
)

fail=0
err() { echo "footprint: $*" >&2; fail=1; }

git rev-parse --verify --quiet "${base}^{commit}" >/dev/null ||
  { echo "footprint: unknown upstream ref ${base}" >&2; exit 2; }
if [ "$(git rev-parse --is-shallow-repository)" = "true" ]; then
  echo "footprint: shallow clone; fetch full history first" >&2
  exit 2
fi

merge_base=$(git merge-base "$base" HEAD)

# 1 and 2: changed paths, renames counted on both sides.
while IFS=$'\t' read -r status path1 path2; do
  for p in "$path1" ${path2:+"$path2"}; do
    case "$p" in
      ee/*) err "changes under ee/: $p ($status)" ;;
      ledo/* | frontend/ledo/*) ;;
      *)
        ok=0
        for a in "${allowed_upstream[@]}"; do
          [ "$p" = "$a" ] && ok=1 && break
        done
        [ "$ok" = 1 ] || err "upstream file changed outside the allowlist: $p ($status)"
        ;;
    esac
  done
done < <(git diff --name-status -M "$merge_base" HEAD)

# 3: direct ee/ imports from our Go packages, tests included.
ee_imports=$(go list -f '{{.ImportPath}}: {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' ./ledo/... |
  tr ' ' '\n' | grep -E '^github\.com/fleetdm/fleet/v4/ee(/|$)' | sort -u || true)
[ -z "$ee_imports" ] || err "ledo packages import ee/ directly: $(tr '\n' ' ' <<<"$ee_imports")"

if grep -rEn --include='*.ts' --include='*.tsx' "from ['\"](\\.\\./)*ee/|require\\(['\"](\\.\\./)*ee/" frontend/ledo >/dev/null 2>&1; then
  err "frontend/ledo imports from ee/"
fi

# 4: the licence bypass. A commit missing from the repository cannot be an
# ancestor; any other git error is a failure, not a pass.
if git cat-file -e "${license_bypass}^{commit}" 2>/dev/null; then
  if git merge-base --is-ancestor "$license_bypass" HEAD; then
    err "the Premium licence bypass ($license_bypass) is in this build's history"
  fi
fi
# Belt and braces: no commit in the branch may touch ee/ at all.
if [ -n "$(git log --format=%H "$merge_base"..HEAD -- ee/)" ]; then
  err "a commit on this branch touches ee/"
fi

if [ "$fail" = 0 ]; then
  echo "footprint: ok ($(git diff --name-only "$merge_base" HEAD | grep -vcE '^(ledo|frontend/ledo)/') upstream files changed, all allowlisted)"
fi
exit "$fail"
