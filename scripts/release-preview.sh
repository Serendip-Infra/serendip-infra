#!/usr/bin/env bash
# release-preview.sh builds a preview release of Serendip (spec 033 plan
# decision 14): the console, every binary cross-compiled with CGO off and
# stamped preview-YYYYMMDD-<sha7>, SHA256SUMS, and install.sh rendered with
# those sums. The assets land in dist/<tag>/.
#
#   scripts/release-preview.sh [--allow-dirty] [--base-url URL]
#
# --allow-dirty  build from a tree with uncommitted changes (the tag ends in
#                -dirty; never published)
# --base-url URL where install.sh downloads from (default: this release's
#                GitHub download address; a test server's for a live check)
# --publish      after the build, publish dist/<tag>/ as a GitHub release
#                (spec 033 T018): the tag pushed to the upstream remote, a
#                draft release, one asset uploaded a minute, then the
#                release made public and latest. It stops at the first 403,
#                429 or rate-limit answer; run it again to resume (assets
#                already uploaded are skipped).
#
# A preview isn't a versioned release: there's no semver and no changelog
# until v1 GA.
set -euo pipefail

REPO="Serendip-Infra/serendip-infra"
MODULE="github.com/serendip-infra/serendip-infra"

die() { printf 'release-preview: %s\n' "$*" >&2; exit 1; }
say() { printf 'release-preview: %s\n' "$*"; }

allow_dirty=0
publish=0
base_url=""
while [ $# -gt 0 ]; do
	case "$1" in
	--allow-dirty) allow_dirty=1 ;;
	--base-url)
		[ $# -ge 2 ] || die "--base-url needs a value"
		base_url="$2"
		shift
		;;
	--base-url=*) base_url="${1#--base-url=}" ;;
	--publish) publish=1 ;;
	-h | --help)
		sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*) die "unknown argument $1 (see --help)" ;;
	esac
	shift
done

cd "$(git rev-parse --show-toplevel)"

for tool in git go pnpm sha256sum; do
	command -v "$tool" >/dev/null 2>&1 || die "needs $tool"
done

sha=$(git rev-parse --short=7 HEAD)
day=$(TZ=UTC git show -s --format=%cd --date=format-local:%Y%m%d HEAD)
tag="preview-$day-$sha"
if [ -n "$(git status --porcelain)" ]; then
	[ "$allow_dirty" = 1 ] || die "the tree has uncommitted changes (git status); commit them, or --allow-dirty for a local try"
	tag="$tag-dirty"
fi
[ -n "$base_url" ] || base_url="https://github.com/$REPO/releases/download/$tag"

out="dist/$tag"
rm -rf "$out"
mkdir -p "$out"
say "building $tag into $out"

say "console: pnpm install and build"
pnpm -C ui install --frozen-lockfile --silent
pnpm -C ui build >/dev/null

ldflags="-s -w -X $MODULE/buildinfo.stamp=$tag"
assets=()
build() { # build BINARY GOOS GOARCH
	local name="$1-$2-$3"
	[ "$2" = windows ] && name="$name.exe"
	CGO_ENABLED=0 GOOS="$2" GOARCH="$3" go build -trimpath -ldflags "$ldflags" -o "$out/$name" "./cmd/$1"
	assets+=("$name")
	say "built $name"
}
# Every Linux binary for the machines install.sh sets up.
for arch in amd64 arm64; do
	for bin in serendip-agent serendipd serendip; do
		build "$bin" linux "$arch"
	done
done
# The CLI for the machines people sign in from.
build serendip darwin amd64
build serendip darwin arm64
build serendip windows amd64

(cd "$out" && sha256sum "${assets[@]}" | sed 's/ \*/  /' >SHA256SUMS)
go run ./install/render -tag "$tag" -base-url "$base_url" -sums "$out/SHA256SUMS" -o "$out/install.sh"
(cd "$out" && sha256sum install.sh | sed 's/ \*/  /' >>SHA256SUMS)
(cd "$out" && sha256sum -c --quiet SHA256SUMS) || die "SHA256SUMS doesn't check"

say "done: $out"
ls -l "$out"

[ "$publish" = 1 ] || exit 0

# Publishing (plan decision 14): a normal release, not a pre-release, so
# releases/latest/download/install.sh is a fixed address. GitHub pacing: one
# write a minute, stop at the first 403, 429 or rate-limit answer.
case "$tag" in *-dirty) die "a -dirty build is never published" ;; esac
command -v gh >/dev/null 2>&1 || die "--publish needs gh"
remote="${SERENDIP_RELEASE_REMOTE:-upstream}"
pace="${SERENDIP_RELEASE_PACE:-60}"
full_sha=$(git rev-parse HEAD)

gh_write() { # gh_write ARGS...: one paced write; stops on a limit answer
	local outp
	if outp=$(gh "$@" 2>&1); then
		[ -z "$outp" ] || printf '%s\n' "$outp"
		sleep "$pace"
		return 0
	fi
	printf '%s\n' "$outp" >&2
	case "$outp" in
	*403* | *429* | *"rate limit"* | *"secondary rate"* | *abuse*)
		die "GitHub answered with a limit: stopped; run --publish again later to resume" ;;
	esac
	die "gh $1 $2 failed"
}

state=$(gh release view "$tag" -R "$REPO" --json isDraft -q .isDraft 2>/dev/null || echo none)
case "$state" in
false) die "release $tag is already published" ;;
true) say "draft $tag exists: resuming" ;;
none)
	if [ -z "$(git ls-remote --tags "$remote" "refs/tags/$tag")" ]; then
		say "pushing tag $tag ($full_sha) to $remote"
		git push "$remote" "$full_sha:refs/tags/$tag"
		sleep "$pace"
	fi
	notes=$(mktemp)
	trap 'rm -f "$notes"' EXIT
	cat >"$notes" <<NOTES
A preview build of Serendip from \`$full_sha\`. It isn't a versioned
release: there's no semver, no changelog and no upgrade path yet (those come
after v1 GA).

Install on a fresh Ubuntu 22.04+ or Debian 12+ machine (4 GB of memory or
more):

    curl -fsSL https://github.com/$REPO/releases/download/$tag/install.sh | sudo sh

Every download is checked against \`SHA256SUMS\`, which install.sh also
carries.
NOTES
	say "creating draft release $tag"
	gh_write release create "$tag" -R "$REPO" --draft --verify-tag \
		--title "Preview $tag" --notes-file "$notes"
	;;
*) die "can't read release $tag: $state" ;;
esac

have=$(gh release view "$tag" -R "$REPO" --json assets -q '.assets[].name') || die "can't list the assets of $tag"
for f in "${assets[@]}" install.sh SHA256SUMS; do
	if printf '%s\n' "$have" | grep -qxF "$f"; then
		say "already uploaded: $f"
		continue
	fi
	say "uploading $f"
	gh_write release upload "$tag" -R "$REPO" "$out/$f"
done

say "publishing $tag as the latest release"
pace=0 gh_write release edit "$tag" -R "$REPO" --draft=false --latest
say "published: https://github.com/$REPO/releases/tag/$tag"
