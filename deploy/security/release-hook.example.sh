#!/usr/bin/env bash
# Install outside the bundle. Supply environment and service definitions on the host.
set -euo pipefail
candidate=${2:?candidate directory required}
units=(agentiam.service aigw-gateway.service aigw-guardrails.service)
# Keep the checker outside the bundle so rollback to an older CLI remains possible.
coverage_plan() {
  local name=${1##*/} digest
  digest=${name%%-*}
  [[ "$digest" =~ ^[a-f0-9]{64}$ ]] || return 1
  printf '%s/%s.json' "${COVERAGE_PLAN_DIR:?required}" "$digest"
}
check_plan() {
  local plan
  plan=$(coverage_plan "$1")
  python3 -B - "${COVERAGE_CHECKER_DIR:?required}" "$plan" <<'PY'
import sys
sys.path.insert(0,sys.argv[1])
from coverage_watch import approved_routes, asset_sync
approved_routes(asset_sync.read(sys.argv[2]))
PY
}
case "$1" in
  preflight)
    : "${AIGW_DATABASE_URL:?required}" "${IAM_WEB_ORIGIN:?required}" "${GATEWAY_WEB_ORIGIN:?required}"
    : "${IAM_EXPECTED_ISSUER_ORIGIN:?required}" "${INVENTORY_CONFIG:?required}"
    : "${APPROVED_SHA256:?export the independently approved bundle digest}"
    name=${candidate##*/}
    if [[ ! "$APPROVED_SHA256" =~ ^[a-f0-9]{64}$ || "$name" != "$APPROVED_SHA256"-?* ]]; then
      echo 'Host approval digest mismatch' >&2
      exit 1
    fi
    python3 - "$candidate/release.json" "$IAM_EXPECTED_ISSUER_ORIGIN" <<'PY'
import ipaddress,json,re,sys
with open(sys.argv[1]) as f:
    metadata=json.load(f)
    if metadata['iam_schema'] != 28:
        sys.exit('New activation requires IAM V28')
    if metadata['issuer_origin'] != sys.argv[2]:
        sys.exit('Keycloak origin mismatch')
origin=re.fullmatch(r'https://([a-z0-9.-]+)(?::([1-9][0-9]{0,4}))?', sys.argv[2])
if not origin or (origin[2] and (int(origin[2]) > 65535 or int(origin[2]) == 443)):
    sys.exit('Invalid production Keycloak origin')
host=origin[1]
reserved=('example.org','example.net','example.com','example','invalid','localhost','test')
if any(host == zone or host.endswith('.'+zone) for zone in reserved):
    sys.exit('Reserved Keycloak origin')
labels=host.split('.')
if len(host)>253 or len(labels)<2 or not all(
    re.fullmatch('[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', label) for label in labels
):
    sys.exit('Invalid production Keycloak hostname')
if re.fullmatch(r'[0-9]+|0x[a-f0-9]*', labels[-1]):
    try:
        address=ipaddress.IPv4Address(host)
    except ValueError:
        sys.exit('Invalid production Keycloak address')
    if (address.is_loopback or address.is_link_local or address.is_unspecified
            or address.is_multicast or address.is_reserved):
        sys.exit('Reserved Keycloak address')
PY
    check_plan "$candidate"
    if [[ -L "$(dirname "$candidate")/current" ]]; then
      check_plan "$(readlink "$(dirname "$candidate")/current")"
    else
      for unit in "${units[@]}"; do if systemctl is-active --quiet "$unit"; then echo "Existing service lacks rollback pointer" >&2; exit 1; fi; done
    fi
    "$candidate/bin/migrate" check >/dev/null
    : "${IAM_PG_SERVICE:?required}" "${GUARDRAILS_PG_SERVICE:?required}" "${BACKUP_DIR:?required}"
    export PGCONNECT_TIMEOUT=5 PGOPTIONS="-c default_transaction_read_only=on -c statement_timeout=10000"
    version_ok=$(PGSERVICE="$IAM_PG_SERVICE" psql -XAtw -v ON_ERROR_STOP=1 -c "
      SELECT count(*)=28 AND count(DISTINCT version::integer)=28 AND min(version::integer)=1
         AND max(version::integer)=28 AND bool_and(success)
      FROM flyway_schema_history WHERE version IS NOT NULL")
    test "$version_ok" = t
    PGSERVICE="$IAM_PG_SERVICE" psql -Xqw -v ON_ERROR_STOP=1 -c       'SELECT stamp,scope,state FROM scope_review LIMIT 0; SELECT rule_id,agent_id,scope FROM separation_conflict LIMIT 0; SELECT next_attempt FROM certification_sync LIMIT 0'
    PGSERVICE="$GUARDRAILS_PG_SERVICE" psql -Xqw -v ON_ERROR_STOP=1 -c       'SELECT summary FROM sec_approval LIMIT 0; SELECT result FROM sec_event LIMIT 0; SELECT content_rules,previous_rules,input_limit FROM sec_route_control LIMIT 0; SELECT business_status FROM sec_business_receipt LIMIT 0'
    for db in gateway guardrails iam; do
      dump="$BACKUP_DIR/$db.dump"
      test -s "$dump"
      age=$(( $(date +%s) - $(stat -c %Y "$dump") ))
      (( age >= 0 && age < 86400 ))
      pg_restore --list "$dump" >/dev/null
    done
    ;;
  restart) systemctl restart "${units[@]}" ;;
  stop) systemctl stop "${units[@]}" ;;
  health)
    for unit in "${units[@]}"; do systemctl is-active --quiet "$unit"; done
    response=$(mktemp)
    trap 'rm -f "$response"' EXIT
    fetch_page() {
      local code
      code=$(curl --proto '=https' --silent --show-error --retry 5 --retry-connrefused --retry-delay 2 --retry-max-time 25 --max-time 10 -o "$response" -w '%{http_code}' "$1")
      test "$code" = 200
    }
    fetch_page "$IAM_WEB_ORIGIN/health"
    python3 -c 'import sys,json; sys.exit(json.load(sys.stdin).get("status")!="UP")' <"$response"
    fetch_page "$IAM_WEB_ORIGIN/"
    cmp "$response" "$candidate/iam/web/index.html"
    fetch_page "$GATEWAY_WEB_ORIGIN/"
    cmp "$response" "$candidate/web/dist/index.html"
    plan=$(coverage_plan "$candidate")
    python3 -B "${COVERAGE_CHECKER_DIR:?required}/coverage_watch.py" "$INVENTORY_CONFIG" --required "$plan"
    ;;
  *) exit 2 ;;
esac
