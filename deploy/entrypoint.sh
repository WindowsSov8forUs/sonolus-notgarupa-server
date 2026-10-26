#!/bin/sh
# Container entrypoint. Started as root, it hands /data to the notgarupa user
# (a fresh bind mount belongs to root) and runs everything else as that user.
#
#   (no arguments) / devserver flags  seed what is missing, then run the server
#                                     under the launcher (cmd/launcher)
#   seed [--missing]                  install / update the engine and packs (seed.sh)
#   levelconv …                       the chart converter
#
# The launcher's commands run as `docker compose exec server /app/launcher status`.
set -eu

if [ "$(id -u)" = 0 ]; then
	mkdir -p /data
	if [ "$(stat -c %u /data)" != "$(id -u notgarupa)" ]; then
		chown -R notgarupa:notgarupa /data
	fi
	exec su-exec notgarupa "$0" "$@"
fi

case "${1:-}" in
seed)
	shift
	exec /app/seed.sh "$@"
	;;
levelconv)
	shift
	exec /app/levelconv "$@"
	;;
esac

# everything is generated before the server starts; no generator stays
# resident (NOTGARUPA_SEED=never skips this)
if [ "${NOTGARUPA_SEED:-missing}" = missing ]; then
	/app/seed.sh --missing
fi
exec /app/launcher "$@"
