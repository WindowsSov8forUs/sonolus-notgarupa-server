#!/bin/sh
# Backs up a NotGarupa deployment into one archive, while it runs. Run it on
# the host, beside compose.yaml and .env (it needs docker compose and tar).
#
#   ./backup.sh [-o dir] [-k count]
#
#   -o dir    where the archive goes (default ./backups)
#   -k count  keep only the newest count archives in dir (default: keep all)
#
# The archive (notgarupa-<date>-<time>.tar) holds what cannot be made again:
#
#   manifest.json   format, time, server version
#   database.dump   the database (pg_dump custom format)
#   data.tar        from the data directory: active.json (the engine and pack
#                   versions), state/launcher.json (server version, failed
#                   releases) and uploads/ (the uploaded levels' files)
#
# The engine, the resource packs and the caches are left out: restore.sh
# installs the same versions again. The server releases are left out too (a
# missing one falls back to the image's server). .env holds the passwords and
# keys; keep a copy of it separately.
set -eu

usage() {
	echo "usage: backup.sh [-o dir] [-k count]" >&2
	exit 2
}

out=backups
keep=0
while getopts o:k: opt; do
	case $opt in
	o) out=$OPTARG ;;
	k) keep=$OPTARG ;;
	*) usage ;;
	esac
done
shift $((OPTIND - 1))
[ $# -eq 0 ] || usage
case $keep in '' | *[!0-9]*) usage ;; esac

log() { echo "backup: $*" >&2; }

mkdir -p "$out"
out=$(cd "$out" && pwd)
cd "$(dirname "$0")"

running() { docker compose ps --status running --services | grep -qx "$1"; }
if ! running db; then
	log "the database is not running (docker compose up -d db)"
	exit 1
fi

stamp=$(date +%Y%m%d-%H%M%S)
work=$(mktemp -d "$out/.tmp-$stamp.XXXXXX")
trap 'rm -rf "$work"' EXIT

# The database first: an upload's directory is in place before its row is
# written, so every level in the dump has its files in the copy that follows.
log "database"
docker compose exec -T db pg_dump -U notgarupa -d notgarupa -Fc >"$work/database.dump"

# the files, through the server container (as it runs, or a one-off one)
files='cd /data
set --
for f in active.json state/launcher.json uploads; do [ -e "$f" ] && set -- "$@" "$f"; done
[ $# -gt 0 ] || { echo "backup: the data directory is empty" >&2; exit 1; }
tar -cf - --exclude="uploads/.tmp-*" "$@"'
log "data"
if running server; then
	docker compose exec -T server sh -c "$files" >"$work/data.tar"
	version=$(docker compose exec -T server /app/devserver -version)
else
	docker compose run --rm --no-deps -T --entrypoint sh server -c "$files" >"$work/data.tar"
	version=$(docker compose run --rm --no-deps -T --entrypoint /app/devserver server -version)
fi

printf '{"format": "notgarupa-backup-1", "created": "%s", "server": "%s"}\n' \
	"$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$(echo "$version" | tr -d '\r')" >"$work/manifest.json"
archive="$out/notgarupa-$stamp.tar"
tar -C "$work" -cf "$work/archive.tar" manifest.json database.dump data.tar
mv "$work/archive.tar" "$archive"
log "$archive ($(du -h "$archive" | cut -f1))"

if [ "$keep" -gt 0 ]; then
	# shellcheck disable=SC2012 # the archive names have no spaces
	ls -t "$out"/notgarupa-*.tar | tail -n +$((keep + 1)) | while read -r old; do
		rm -f "$old"
		log "removed $old"
	done
fi
