#!/bin/sh
# Create secrets once. Refuse to replace the password of an existing database.
set -euC
umask 077
command -v openssl >/dev/null
pw=$(openssl rand -hex 32)
token=$(openssl rand -hex 32)
cat > .env <<EOF
POSTGRES_PASSWORD=$pw
VQ_WORKER_TOKEN=$token
VQ_ORIGIN=http://127.0.0.1:8090
VQ_PORT=8090
EOF
echo 'Created .env. Set VQ_ORIGIN before using your HTTPS domain.'
