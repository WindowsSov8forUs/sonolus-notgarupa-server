#!/bin/sh
# Restores a backup made by backup.sh into this deployment: run it on the
# host, beside compose.yaml and .env, typically in a new deployment (a new
# host, or after losing the data). It needs docker compose and tar.
#
#   ./restore.sh [-f] <archive>
#
#   -f  also when the deployment already has uploaded levels (they are
#       replaced by the backup's)
#
# The server is stopped, the database and the backed-up files are put back,
# and the server is started again; it installs the engine and the packs at
# the versions of the backup before it serves (the first start of a new
# deployment), then runs as before.
set -eu

usage() {
	echo "usage: restore.sh [-f] <archive>" >&2
	exit 2
}

force=false
while getopts f opt; do
	case $opt in
	f) force=true ;;
	*) usage ;;
	esac
done
shift $((OPTIND - 1))
[ $# -eq 1 ] || usage
[ -f "$1" ] || {
	echo "restore: $1: no such file" >&2
	exit 1
}
archive=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
cd "$(dirname "$0")"

log() { echo "restore: $*" >&2; }

work=$(mktemp -d "$PWD/.restore.XXXXXX")
trap 'rm -rf "$work"' EXIT
tar -C "$work" -xf "$archive"
for f in manifest.json database.dump data.tar; do
	[ -f "$work/$f" ] || {
		log "$archive is not a NotGarupa backup (no $f)"
		exit 1
	}
done
grep -q '"format": "notgarupa-backup-1"' "$work/manifest.json" || {
	log "$archive: unknown backup format: $(cat "$work/manifest.json")"
	exit 1
}
log "backup: $(cat "$work/manifest.json")"

docker compose up -d db
for i in $(seq 1 60); do
	docker compose exec -T db pg_isready -q -U notgarupa -d notgarupa && break
	[ "$i" -lt 60 ] || {
		log "the database did not start"
		exit 1
	}
	sleep 2
done

# refuse to overwrite uploaded levels unless asked
psql() { docker compose exec -T db psql -U notgarupa -d notgarupa -tAq "$@"; }
levels=0
if [ "$(psql -c "select to_regclass('levels') is not null")" = t ]; then
	levels=$(psql -c "select count(*) from levels")
fi
files=$(docker compose run --rm --no-deps -T --entrypoint sh server -c 'ls -A /data/uploads 2>/dev/null | grep -v "^\.tmp-" | wc -l')
if [ "$levels" -gt 0 ] || [ "$files" -gt 0 ]; then
	if ! $force; then
		log "this deployment already has $levels uploaded level(s) in the database and $files in data/uploads; -f replaces them"
		exit 1
	fi
	log "replacing $levels uploaded level(s)"
fi

docker compose stop server

log "database"
docker compose exec -T db pg_restore -U notgarupa -d notgarupa --clean --if-exists --no-owner --exit-on-error <"$work/database.dump"

log "data"
docker compose run --rm --no-deps -T --entrypoint sh server -c '
set -e
mkdir -p /data
rm -rf /data/uploads
tar -C /data -xf -
chown notgarupa:notgarupa /data
for f in active.json state uploads; do [ -e "/data/$f" ] && chown -R notgarupa:notgarupa "/data/$f"; done
true' <"$work/data.tar"

log "starting the server (it first installs the engine and pack versions of the backup)"
docker compose up -d
log "done; follow it with: docker compose logs -f server"
