#!/bin/sh
# The backend built by `npm run e2e`, serving the frontend build on port $1, on
# a fresh database every run.
set -e
cd "$(dirname "$0")"
rm -rf ".data/$1"
export FRONTEND_DIR=../dist
export ADMIN_EMAIL=admin@e2e.test ADMIN_PASSWORD=e2e-admin-password
# Offline maps are extracted from e2e/upstream.mjs, not the planet archives.
export OFFLINE_OSM_URL=http://127.0.0.1:18091/osm.pmtiles
export OFFLINE_DEM_URL=http://127.0.0.1:18091/dem.pmtiles
exec ./.bin/bikemap serve --http="127.0.0.1:$1" --dir=".data/$1"
