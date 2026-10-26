#!/bin/sh
# Installs the Ex-Garupa engine and generates the four resource packs into
# $NOTGARUPA_DATA (default /data) from the GitHub Releases of the engine and
# the generators, each checked against the release's checksums.txt:
#
#   $DATA/engine/                    engine dist (Engine*, resources.json, manifest.json)
#   $DATA/packs/<type>/              pack of the <type> generator (db.json, repository/, …)
#   $DATA/cache/generator/<type>/    the generator's download cache
#
# Each component's directory has a .version file with its release tag; a
# component already at the requested tag is skipped. Usage:
#
#   seed.sh            install / update every component to its requested version
#   seed.sh --missing  only install the components that are not installed yet
#
# Requested versions: NOTGARUPA_ENGINE_VERSION and
# NOTGARUPA_{SKIN,EFFECT,PARTICLE,BACKGROUND}_GENERATOR_VERSION, a release tag
# or "latest" (default). NOTGARUPA_GENERATOR_JOBS limits the items a generator
# builds at once (default: number of CPUs).
set -eu

OWNER=${NOTGARUPA_GITHUB_OWNER:-WindowsSov8forUs}
API=${NOTGARUPA_GITHUB_API:-https://api.github.com}
DOWNLOAD=${NOTGARUPA_GITHUB_DOWNLOAD:-https://github.com}
DATA=${NOTGARUPA_DATA:-/data}
TYPES="skin effect particle background"

missing_only=false
case "${1:-}" in
--missing) missing_only=true ;;
"") ;;
*)
	echo "usage: seed.sh [--missing]" >&2
	exit 2
	;;
esac

case "$(uname -m)" in
x86_64 | amd64) arch=x86_64 ;;
aarch64 | arm64) arch=arm64 ;;
*)
	echo "seed: unsupported architecture $(uname -m)" >&2
	exit 1
	;;
esac

log() { echo "seed: $*" >&2; }

# tag <repo> <requested version>: the release tag ("latest" is resolved)
tag() {
	if [ "$2" != latest ]; then
		echo "$2"
		return
	fi
	curl -fsSL -H "Accept: application/vnd.github+json" "$API/repos/$OWNER/$1/releases/latest" | jq -er .tag_name
}

# fetch <repo> <tag> <asset> <dir>: downloads the asset into dir and checks it
fetch() {
	base="$DOWNLOAD/$OWNER/$1/releases/download/$2"
	curl -fsSL -o "$4/$3" "$base/$3"
	curl -fsSL -o "$4/checksums.txt" "$base/checksums.txt"
	sum=$(awk -v asset="$3" '$2 == asset' "$4/checksums.txt")
	[ -n "$sum" ] && (cd "$4" && echo "$sum" | sha256sum -c - >/dev/null) || {
		log "$1 $2: $3 does not match checksums.txt"
		return 1
	}
}

# installed <dir> <tag>: the directory holds the given release
installed() { [ -f "$1/.version" ] && [ "$(cat "$1/.version")" = "$2" ]; }

# replace <new dir> <dir>: moves new into place, then drops the old copy
replace() {
	rm -rf "$2.old"
	if [ -e "$2" ]; then mv "$2" "$2.old"; fi
	mv "$1" "$2"
	rm -rf "$2.old"
}

mkdir -p "$DATA/packs" "$DATA/cache/generator" "$DATA/tmp"
rm -rf "$DATA"/tmp/seed.* # left by an interrupted run
work=$(mktemp -d "$DATA/tmp/seed.XXXXXX")
trap 'rm -rf "$work"' EXIT

# engine
dir="$DATA/engine"
if ! $missing_only || [ ! -f "$dir/.version" ]; then
	repo=sonolus-notgarupa-engine
	t=$(tag "$repo" "${NOTGARUPA_ENGINE_VERSION:-latest}")
	if installed "$dir" "$t"; then
		log "engine $t already installed"
	else
		log "engine $t"
		asset="ex-garupa-dist_${t#v}.tar.gz"
		mkdir -p "$work/engine/dist"
		fetch "$repo" "$t" "$asset" "$work/engine"
		tar -xzf "$work/engine/$asset" -C "$work/engine/dist"
		echo "$t" >"$work/engine/dist/.version"
		replace "$work/engine/dist" "$dir"
	fi
fi

# resource packs
for type in $TYPES; do
	dir="$DATA/packs/$type"
	if $missing_only && [ -f "$dir/.version" ]; then
		continue
	fi
	repo="sonolus-notgarupa-$type-generator"
	upper=$(echo "$type" | tr a-z A-Z)
	t=$(tag "$repo" "$(eval "echo \${NOTGARUPA_${upper}_GENERATOR_VERSION:-latest}")")
	if installed "$dir" "$t"; then
		log "$type pack $t already generated"
		continue
	fi
	log "$type pack: generating with $repo $t"
	asset="${repo}_${t#v}_linux_${arch}.tar.gz"
	mkdir -p "$work/$type/bin"
	fetch "$repo" "$t" "$asset" "$work/$type"
	tar -xzf "$work/$type/$asset" -C "$work/$type/bin"
	"$work/$type/bin/$repo" -out "$work/$type/out" -cache "$DATA/cache/generator/$type" \
		${NOTGARUPA_GENERATOR_JOBS:+-j "$NOTGARUPA_GENERATOR_JOBS"}
	echo "$t" >"$work/$type/out/pack/.version"
	replace "$work/$type/out/pack" "$dir"
	rm -rf "$work/$type"
done
log "done"
