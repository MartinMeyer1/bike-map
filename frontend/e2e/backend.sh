#!/bin/sh
# The backend built by `npm run e2e`, serving the frontend build, on a fresh
# database every run.
set -e
cd "$(dirname "$0")"
rm -rf .data
export FRONTEND_DIR=../dist
export ADMIN_EMAIL=admin@e2e.test ADMIN_PASSWORD=e2e-admin-password
exec ./.bin/bikemap serve --http=127.0.0.1:8092 --dir=.data
