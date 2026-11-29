#!/bin/sh
# Installs the Ex-Garupa engine and generates the four resource packs into
# $NOTGARUPA_DATA (default /data) from the GitHub Releases of the engine and
# the generators, each checked against the release's checksums.txt, then
# points the active file at them. The server reloads the engine and the packs
# when the active file changes, without a restart.
#
#   $DATA/active.json                   {"engine": "engine/<tag>", "packs": ["packs/<type>/<tag>", …]}
#   $DATA/engine/<tag>/                 engine dist (Engine*, resources.json, manifest.json)
#   $DATA/packs/<type>/<tag>/           db.json (+ garupa-axes.json); repository -> ../../../store
#   $DATA/store/<sha1>                  the repository files of every pack, shared between versions
#   $DATA/cache/generator/<type>/       the generator's download cache
#
# Usage:
#
#   seed.sh            install / update every component to its requested version
#   seed.sh --missing  only install what the active file lacks: a component
#                      it does not name (at the requested version), or the
#                      version it names when that is not installed (a restore)
#
# Requested versions: NOTGARUPA_ENGINE_VERSION and
# NOTGARUPA_{SKIN,EFFECT,PARTICLE,BACKGROUND}_GENERATOR_VERSION, a release tag
# or "latest" (default). NOTGARUPA_GENERATOR_JOBS limits the items a generator
# builds at once (default: number of CPUs). The three most recently installed
# versions of each component are kept (the active one always), so the server
# can keep serving the previous one while it switches.
set -eu

OWNER=${NOTGARUPA_GITHUB_OWNER:-WindowsSov8forUs}
API=${NOTGARUPA_GITHUB_API:-https://api.github.com}
DOWNLOAD=${NOTGARUPA_GITHUB_DOWNLOAD:-https://github.com}
DATA=${NOTGARUPA_DATA:-/data}
TYPES="skin effect particle background"
KEEP=3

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

mkdir -p "$DATA/engine" "$DATA/packs" "$DATA/store" "$DATA/cache/generator" "$DATA/tmp"
exec 9>"$DATA/seed.lock"
if ! flock -n 9; then
	log "another seed is running"
	exit 75 # EX_TEMPFAIL: the launcher takes it as busy, not as a failed install
fi
rm -rf "$DATA"/tmp/seed.* # left by an interrupted run
work=$(mktemp -d "$DATA/tmp/seed.XXXXXX")
trap 'rm -rf "$work"' EXIT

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

# active <component>: the active directory of "engine" or of a pack type
active() {
	[ -f "$DATA/active.json" ] || return 0
	if [ "$1" = engine ]; then
		jq -r '.engine // empty' "$DATA/active.json"
	else
		jq -r --arg prefix "packs/$1/" '.packs[]? | select(startswith($prefix))' "$DATA/active.json"
	fi
}

# want <component> <repo> <requested version>: the directory (relative to
# $DATA) the component should use; with --missing, the active one (installed
# again at the same version when it is missing)
want() {
	current=$(active "$1")
	if $missing_only && [ -n "$current" ]; then
		echo "$current"
		return
	fi
	t=$(tag "$2" "$3")
	if [ "$1" = engine ]; then echo "engine/$t"; else echo "packs/$1/$t"; fi
}

# install_engine <tag> <dir>
install_engine() {
	log "engine $1"
	asset="ex-garupa-dist_${1#v}.tar.gz"
	mkdir -p "$work/engine/dist"
	fetch sonolus-notgarupa-engine "$1" "$asset" "$work/engine"
	tar -xzf "$work/engine/$asset" -C "$work/engine/dist"
	mv "$work/engine/dist" "$2"
}

# install_pack <type> <tag> <dir>: generates the pack, moves its repository
# files into the store and links the store as its repository
install_pack() {
	repo="sonolus-notgarupa-$1-generator"
	log "$1 pack: generating with $repo $2"
	asset="${repo}_${2#v}_linux_${arch}.tar.gz"
	mkdir -p "$work/$1/bin"
	fetch "$repo" "$2" "$asset" "$work/$1"
	tar -xzf "$work/$1/$asset" -C "$work/$1/bin"
	"$work/$1/bin/$repo" -out "$work/$1/out" -cache "$DATA/cache/generator/$1" \
		${NOTGARUPA_GENERATOR_JOBS:+-j "$NOTGARUPA_GENERATOR_JOBS"}
	pack="$work/$1/out/pack"
	for file in "$pack"/repository/*; do
		if [ -e "$DATA/store/${file##*/}" ]; then rm "$file"; else mv "$file" "$DATA/store/"; fi
	done
	rmdir "$pack/repository"
	ln -s ../../../store "$pack/repository"
	mv "$pack" "$3"
	rm -rf "$work/$1"
}

# the component directories, in the order of the active file
dirs=$(want engine sonolus-notgarupa-engine "${NOTGARUPA_ENGINE_VERSION:-latest}")
for type in $TYPES; do
	upper=$(echo "$type" | tr a-z A-Z)
	dirs="$dirs $(want "$type" "sonolus-notgarupa-$type-generator" "$(eval "echo \${NOTGARUPA_${upper}_GENERATOR_VERSION:-latest}")")"
done

for dir in $dirs; do
	if [ -d "$DATA/$dir" ]; then
		log "$dir already installed"
		continue
	fi
	mkdir -p "$(dirname "$DATA/$dir")"
	case "$dir" in
	engine/*) install_engine "${dir#engine/}" "$DATA/$dir" ;;
	packs/*)
		type=${dir#packs/}
		install_pack "${type%%/*}" "${type#*/}" "$DATA/$dir"
		;;
	esac
done

# the active file, replaced atomically
# shellcheck disable=SC2086 # the directories have no spaces
set -- $dirs
engine=$1
shift
jq -n --arg engine "$engine" '{engine: $engine, packs: $ARGS.positional}' --args "$@" >"$work/active.json"
if ! cmp -s "$work/active.json" "$DATA/active.json"; then
	mv "$work/active.json" "$DATA/active.json"
	log "active: $engine $*"
fi

# keep the KEEP most recently installed versions of each component (the
# active one always), then only the store files a kept pack references
for parent in "$DATA/engine" "$DATA"/packs/*; do
	n=0
	for version in $(ls -t "$parent"); do
		n=$((n + 1))
		rel=${parent#"$DATA"/}/$version
		case " $dirs " in *" $rel "*) continue ;; esac
		if [ "$n" -gt "$KEEP" ]; then
			log "removing $rel"
			rm -rf "${parent:?}/$version"
		fi
	done
done
for db in "$DATA"/packs/*/*/db.json; do
	[ -f "$db" ] && jq -r '.. | objects | .hash? // empty' "$db"
done | sort -u >"$work/keep"
ls "$DATA/store" | sort >"$work/all"
removed=0
for hash in $(comm -23 "$work/all" "$work/keep"); do
	rm "$DATA/store/$hash"
	removed=$((removed + 1))
done
[ "$removed" -eq 0 ] || log "removed $removed unreferenced store file(s)"
log "done"
