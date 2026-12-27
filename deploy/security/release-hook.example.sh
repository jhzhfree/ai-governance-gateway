#!/usr/bin/env bash
# Install outside the bundle. Supply environment and service definitions on the host.
set -euo pipefail
candidate=${2:?candidate directory required}
units=(agentiam.service aigw-gateway.service aigw-guardrails.service)
case "$1" in
  preflight)
    : "${AIGW_DATABASE_URL:?required}" "${IAM_WEB_ORIGIN:?required}" "${GATEWAY_WEB_ORIGIN:?required}"
    : "${IAM_EXPECTED_ISSUER_ORIGIN:?required}" "${INVENTORY_CONFIG:?required}"
    python3 - "$candidate/release.json" "$IAM_EXPECTED_ISSUER_ORIGIN" <<'PY'
import json,sys
with open(sys.argv[1]) as f:
    if json.load(f)['issuer_origin'] != sys.argv[2] or '.invalid' in sys.argv[2]:
        sys.exit('Keycloak origin mismatch')
PY
    if [[ ! -L "$(dirname "$candidate")/current" ]]; then
      for unit in "${units[@]}"; do if systemctl is-active --quiet "$unit"; then echo "Existing service lacks rollback pointer" >&2; exit 1; fi; done
    fi
    "$candidate/bin/migrate" check >/dev/null
    : "${IAM_PG_SERVICE:?required}" "${GUARDRAILS_PG_SERVICE:?required}" "${BACKUP_DIR:?required}"
    export PGCONNECT_TIMEOUT=5 PGOPTIONS="-c default_transaction_read_only=on -c statement_timeout=10000"
    version_ok=$(PGSERVICE="$IAM_PG_SERVICE" psql -XAtw -v ON_ERROR_STOP=1 -c "
      SELECT count(*)=27 AND count(DISTINCT version::integer)=27 AND min(version::integer)=1
         AND max(version::integer)=27 AND bool_and(success)
      FROM flyway_schema_history WHERE version IS NOT NULL")
    test "$version_ok" = t
    PGSERVICE="$IAM_PG_SERVICE" psql -Xqw -v ON_ERROR_STOP=1 -c       'SELECT rule_id,agent_id,scope FROM separation_conflict LIMIT 0; SELECT next_attempt FROM certification_sync LIMIT 0'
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
    for url in "$IAM_WEB_ORIGIN/health" "$GATEWAY_WEB_ORIGIN/"; do
      code=$(curl --proto '=https' --silent --show-error --retry 8 --retry-connrefused --retry-delay 2 --retry-max-time 45 --max-time 10 -o "$response" -w '%{http_code}' "$url")
      test "$code" = 200
      if [[ "$url" == "$IAM_WEB_ORIGIN/health" ]]; then
        python3 -c 'import sys,json; sys.exit(json.load(sys.stdin).get("status")!="UP")' <"$response"
      else
        cmp "$response" "$candidate/web/dist/index.html"
      fi
    done
    python3 -B "$candidate/connectors/coverage_watch.py" "$INVENTORY_CONFIG"
    ;;
  *) exit 2 ;;
esac
