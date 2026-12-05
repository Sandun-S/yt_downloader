#!/bin/sh
set -e

PUID=${PUID:-1000}
PGID=${PGID:-1000}

if ! getent group appgroup >/dev/null 2>&1; then
    addgroup -g "$PGID" appgroup
fi
if ! id -u appuser >/dev/null 2>&1; then
    adduser -D -H -u "$PUID" -G appgroup appuser
fi

mkdir -p "${DATA_DIR:-/data}" "${DOWNLOAD_DIR:-/downloads}"
chown -R "$PUID:$PGID" "${DATA_DIR:-/data}" "${DOWNLOAD_DIR:-/downloads}"

exec su-exec "$PUID:$PGID" "$@"
