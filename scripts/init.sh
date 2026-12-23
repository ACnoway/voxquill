#!/bin/sh
# Optional. SQLite does not need an .env at all. Never replace existing credentials.
set -euC
umask 077
case ${1:-sqlite} in
  sqlite) extra='' ;;
  postgres) pw=$(openssl rand -hex 32); extra="COMPOSE_FILE=compose.yaml:compose.postgres.yaml
POSTGRES_PASSWORD=$pw" ;;
  *) echo 'Usage: sh scripts/init.sh [sqlite|postgres]' >&2; exit 2 ;;
esac
cat > .env <<EOF
VQ_ORIGIN=http://127.0.0.1:8090
VQ_PORT=8090
$extra
EOF
echo 'Created .env. Set VQ_ORIGIN before using an HTTPS domain.'
