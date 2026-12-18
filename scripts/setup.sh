#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
umask 077
if [ ! -f .env ]; then
  set -C
  {
    echo "ADMIN_PASSWORD=$(openssl rand -hex 16)"
    echo "WEBHOOK_SECRET=$(openssl rand -hex 32)"
    echo "APP_SECRET=$(openssl rand -hex 32)"
    echo "S3_SECRET_KEY=$(openssl rand -hex 24)"
    echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
  } >.env
fi
echo 'Local credentials are in .env. Use ADMIN_PASSWORD to sign in.'
