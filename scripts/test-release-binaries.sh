#!/usr/bin/env bash
# Only ever target the throwaway instance started here.
set -euo pipefail
bin=${1:?binary directory required}
id=$(docker run -d --rm -e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1::5432 \
  postgres:17.6-bookworm@sha256:f3bd19c606e442c3d7bdfa8002e03fe260a1023351e0ea4598032022b68dd6e3)
trap 'docker stop -t 2 "$id" >/dev/null' EXIT
port=$(docker port "$id" 5432/tcp)
for i in {1..40}; do
  if docker exec "$id" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
for name in gateway guardrails restored; do docker exec "$id" createdb -U postgres "$name"; done
base="postgres://postgres@127.0.0.1:${port##*:}"
export AIGW_DATABASE_URL="$base/gateway?sslmode=disable"
"$bin/migrate" up >/dev/null
"$bin/migrate" status >/dev/null
"$bin/migrate" check >/dev/null
docker exec "$id" pg_dump -U postgres -Fc gateway | docker exec -i "$id" pg_restore --exit-on-error -U postgres -d restored
AIGW_DATABASE_URL="$base/restored?sslmode=disable" "$bin/migrate" check >/dev/null
export AIGW_DATABASE_URL="$base/guardrails?sslmode=disable"
"$bin/guardrails" migrate
"$bin/guardrails" migrate
docker exec "$id" psql -U postgres -d guardrails -v ON_ERROR_STOP=1 -c \
  'SELECT content_rules,previous_rules,input_limit FROM sec_route_control LIMIT 0' >/dev/null
echo 'Release migration, restore and guardrails restart checks passed'
