#!/usr/bin/env bash
# Only ever target the throwaway instance started here.
set -euo pipefail
bin=${1:?binary directory required}
[[ $# == 2 ]] || { echo "Expected binary directory and one IAM JAR" >&2; exit 1; }
jar_path=$(realpath "$2")
source_dir=$(cd "$(dirname "$0")" && pwd)
id=$(docker run -d --rm -e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1::5432 \
  postgres:17.6-bookworm@sha256:f3bd19c606e442c3d7bdfa8002e03fe260a1023351e0ea4598032022b68dd6e3)
cleanup() {
  docker stop -t 2 "$id" >/dev/null || true
  if [[ -n "${work:-}" ]]; then rm -rf -- "$work"; fi
}
work=""
trap cleanup EXIT
work=$(mktemp -d)
(cd "$work" && jar xf "$jar_path" BOOT-INF/lib BOOT-INF/classes/db/migration)
cp_path="$work/BOOT-INF/lib/*:$work/BOOT-INF/classes:$work"
javac -cp "$cp_path" -d "$work" "$source_dir/IamRecovery.java"
port=$(docker port "$id" 5432/tcp)
for i in {1..40}; do
  if docker exec "$id" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
for name in gateway guardrails restored guardrails_restored iam iam_previous iam_restored; do docker exec "$id" createdb -U postgres "$name"; done
base="postgres://postgres@127.0.0.1:${port##*:}"
export AIGW_DATABASE_URL="$base/gateway?sslmode=disable"
"$bin/migrate" up >/dev/null
"$bin/migrate" status >/dev/null
"$bin/migrate" check >/dev/null
restore_copy() {
  docker exec "$id" pg_dump -U postgres -Fc "$1" |
    docker exec -i "$id" pg_restore --exit-on-error -U postgres -d "$2"
}
query() {
  docker exec "$id" psql -XAtq -U postgres -d "$1" -v ON_ERROR_STOP=1 -c "$2"
}
query gateway "INSERT INTO budget_accounts(organization_id,project_id,period_id,currency,limit_amount,spent,held)
  VALUES('restore-lab','','2026-01','CNY',100,31,7)"
restore_copy gateway restored
test "$(query restored "SELECT limit_amount,spent,held FROM budget_accounts WHERE organization_id='restore-lab'")" = '100|31|7'
echo 'Gateway budget balance restore passed'
AIGW_DATABASE_URL="$base/restored?sslmode=disable" "$bin/migrate" check >/dev/null
export AIGW_DATABASE_URL="$base/guardrails?sslmode=disable"
"$bin/guardrails" migrate
"$bin/guardrails" migrate
docker exec "$id" psql -U postgres -d guardrails -v ON_ERROR_STOP=1 -c \
  'SELECT content_rules,previous_rules,input_limit FROM sec_route_control LIMIT 0' >/dev/null
query guardrails "INSERT INTO sec_event(id,tenant,actor,agent,stage,result)
  VALUES('restore-event','restore-lab','operator','assistant','check',jsonb_build_object('allowed',false))"
restore_copy guardrails guardrails_restored
test "$(query guardrails_restored "SELECT result->>'allowed' FROM sec_event WHERE id='restore-event' AND tenant='restore-lab'")" = 'false'
echo 'Guardrails denial event restore passed'
docker exec "$id" psql -X -U postgres -d guardrails_restored -v ON_ERROR_STOP=1 -c \
  'SELECT content_rules,previous_rules,input_limit FROM sec_route_control LIMIT 0; SELECT business_status FROM sec_business_receipt LIMIT 0' >/dev/null
AIGW_DATABASE_URL="$base/guardrails_restored?sslmode=disable" "$bin/guardrails" migrate
iam_step() {
  java -cp "$cp_path" IamRecovery "${port##*:}" "$1"
}
iam_step seed
restore_copy iam iam_previous
iam_step upgrade
restore_copy iam iam_restored
iam_step previous
iam_step restored
echo 'IAM V27 snapshot, V28 upgrade, audit continuity and both restores passed'
echo 'Release migration, restore and guardrails restart checks passed'
