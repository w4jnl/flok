#!/usr/bin/env bash
# Tag a flok release and bump the Homebrew formula in w4jnl/homebrew-tap.
#   scripts/release.sh 0.1.1
# In this order, stopping at the first thing that fails: the README's version is bumped and pushed,
# CI must be green on that commit, the tag is pushed, the release workflow publishes the release
# with its binaries, and only then the tap points at it. Run it again after a failure: what is
# done already is left alone.
#   FLOK_RELEASE_SKIP_CI=1   tag without a green CI run (say why in the commit or the notes)
#   FLOK_TAP_DIR             the tap's clone (default ../homebrew-tap)
# Requires: a clean tree on main pushed to origin, ssh access to both repos, gh signed in.
set -euo pipefail
die() { echo "release.sh: $*" >&2; exit 1; }
ver=${1:?usage: scripts/release.sh <version>   e.g. 0.1.1}
ver=${ver#v}
[[ $ver =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "\"$ver\" is not a version (e.g. 0.1.1)"
tag=v$ver
repo=w4jnl/flok
poll=${FLOK_RELEASE_POLL:-20}     # seconds between two looks at GitHub (the tests shorten it)
tries=${FLOK_RELEASE_TRIES:-150}  # and how many: 50 minutes, longer than CI and the release take
R=$(cd "$(dirname "$0")/.." && pwd)
cd "$R"
command -v gh >/dev/null || die "gh is needed to look at CI and the release (brew install gh; gh auth login)"
[ "$(git branch --show-current)" = main ] || die "not on main"
[ -z "$(git status --porcelain)" ] || die "working tree not clean"
git fetch -q --tags origin
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || die "main is not pushed"
# release notes come from CHANGELOG.md: the "## <ver> (date)" section must exist before tagging
notes=$(awk -v v="$ver" '/^## /{p = ($2 == v)} p && !/^## /' CHANGELOG.md | sed '/./,$!d')
[ -n "$notes" ] || die "CHANGELOG.md has no \"## $ver (YYYY-MM-DD)\" section; write the release notes first (move the Unreleased items)"
day=$(awk -v v="$ver" '/^## / && $2 == v {gsub(/[()]/, "", $3); print $3; exit}' CHANGELOG.md)
[[ $day =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]] || die "the CHANGELOG.md heading must be \"## $ver (YYYY-MM-DD)\""

go vet ./...
go test ./... >/dev/null || die "the tests fail (go test ./...)"
echo "tests ok"

tagged=$(git rev-parse -q --verify "refs/tags/$tag^{commit}" || true)
if [ -n "$tagged" ]; then
  [ "$tagged" = "$(git rev-parse HEAD)" ] || die "$tag exists on another commit ($tagged)"
else
  # the README names the version in three places: the front line, the tarball commands, the status
  sed -i.bak -E \
    -e "s/^Current version: [0-9]+\.[0-9]+\.[0-9]+/Current version: $ver/" \
    -e "s/(^|[^A-Za-z])ver=[0-9]+\.[0-9]+\.[0-9]+;/\1ver=$ver;/" \
    -e "s/^flok is at [0-9]+\.[0-9]+\.[0-9]+ \([0-9-]+\)/flok is at $ver ($day)/" README.md
  rm README.md.bak
  for want in "Current version: $ver" "ver=$ver;" "flok is at $ver ($day)"; do
    grep -qF "$want" README.md || { git checkout -q -- README.md; die "README.md: no line became \"$want\"; its wording changed, fix release.sh"; }
  done
  if ! git diff --quiet -- README.md; then
    git add README.md
    git commit -q -m "readme: $ver"
    git push -q origin main
    echo "README bumped to $ver and pushed"
  fi
fi

# ci must have run for this commit and be green, and ios too when it ran (only for app changes)
head=$(git rev-parse HEAD)
if [ -n "$tagged" ]; then
  :
elif [ "${FLOK_RELEASE_SKIP_CI:-}" = 1 ]; then
  echo "CI NOT CHECKED for $head (FLOK_RELEASE_SKIP_CI=1)"
else
  state=missing
  for _ in $(seq 1 "$tries"); do
    state=$(gh run list -R "$repo" --commit "$head" --branch main --limit 50 --json workflowName,status,conclusion --jq '
      map(select(.workflowName == "ci" or .workflowName == "ios")) |
      if any(.[]; .status == "completed" and (.conclusion | IN("success", "skipped", "neutral") | not)) then "failed"
      elif any(.[]; .workflowName == "ci") | not then "missing"
      elif all(.[]; .status == "completed") then "green" else "running" end')
    case $state in
      green) break ;;
      failed) die "CI failed on $head: fix main first (https://github.com/$repo/actions), or set FLOK_RELEASE_SKIP_CI=1 to release anyway" ;;
    esac
    echo "CI on $head: $state, waiting"
    sleep "$poll"
  done
  [ "$state" = green ] || die "no green CI run for $head (last seen: $state); run this again later, or set FLOK_RELEASE_SKIP_CI=1"
  echo "CI green on $head"
fi

[ -n "$tagged" ] || git tag -a "$tag" -m "flok $tag"
git push -q origin "$tag"
echo "tag $tag pushed"

# the release workflow publishes the release last, with everything in it
assets="sha256sums.txt"
for t in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do assets="$assets flok_${ver}_$t.tar.gz"; done
missing=$assets
for _ in $(seq 1 "$tries"); do
  have=$(gh release view "$tag" -R "$repo" --json isDraft,assets --jq 'if .isDraft then empty else .assets[].name end' 2>/dev/null || true)
  missing=""
  for a in $assets; do grep -qxF "$a" <<<"$have" || missing="$missing $a"; done
  [ -z "$missing" ] && break
  echo "release $tag: waiting for the workflow"
  sleep "$poll"
done
[ -z "$missing" ] || die "the release $tag is not complete (missing:$missing); see https://github.com/$repo/actions, then run this again for the tap"
echo "release $tag published"

url="https://github.com/$repo/archive/refs/tags/$tag.tar.gz"
src=$(mktemp)
trap 'rm -f "$src"' EXIT
curl -sfL --retry 10 --retry-all-errors --retry-delay 2 -o "$src" "$url" || die "$url not available; run this again for the tap"
sha=$(shasum -a 256 "$src" | cut -d' ' -f1)
[ ${#sha} -eq 64 ] || die "no sha256 for $url"
echo "sha256 $sha"

TAP=${FLOK_TAP_DIR:-$R/../homebrew-tap}
[ -d "$TAP/.git" ] || git clone -q git@github.com:w4jnl/homebrew-tap.git "$TAP"
git -C "$TAP" pull -q --ff-only
f=$TAP/Formula/flok.rb
sed -i.bak -e "s#^  url \".*\"#  url \"$url\"#" -e "s#^  sha256 \".*\"#  sha256 \"$sha\"#" "$f"
rm "$f.bak"
grep -qF "  url \"$url\"" "$f" || die "$f: the url line did not take"
grep -qF "  sha256 \"$sha\"" "$f" || die "$f: the sha256 line did not take"
if git -C "$TAP" diff --quiet -- Formula/flok.rb; then
  echo "tap already at $ver"
else
  git -C "$TAP" add Formula/flok.rb
  git -C "$TAP" commit -q -m "flok $ver"
fi
git -C "$TAP" push -q
echo "tap bumped: $f"

echo "release: https://github.com/$repo/releases/tag/$tag"
echo "users: brew update && brew upgrade flok"
