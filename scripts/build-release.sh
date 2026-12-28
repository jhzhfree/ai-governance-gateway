#!/usr/bin/env bash
# Build only from committed sources in temporary, dependency-clean directories.
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?version required}
iam=$(realpath "${2:?agent-iam checkout required}")
output=$(realpath -m "${3:?new zip output path required}")
: "${VITE_KEYCLOAK_URL:?HTTPS Keycloak origin required}"
: "${IAM_TEST_JDBC:?Disposable IAM test database required}"
for repo in . "$iam"; do
  test -z "$(git -C "$repo" status --porcelain)" || { echo "Uncommitted sources: $repo" >&2; exit 1; }
done
gateway_sha=$(git rev-parse HEAD)
iam_sha=$(git -C "$iam" rev-parse HEAD)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/gateway" "$work/iam"
git archive "$gateway_sha" | tar -xf - -C "$work/gateway"
git -C "$iam" archive "$iam_sha" | tar -xf - -C "$work/iam"
(
  cd "$work/gateway"
  test "$(go env GOOS)-$(go env GOARCH)" = linux-amd64
  test "$(go env GOVERSION)" = "go$(cat .go-version)"
  python3 -m unittest discover -s scripts -p 'test_*.py'
  promtool check rules deploy/monitoring/supplier.rules.yml
  promtool test rules deploy/monitoring/supplier.test.yml
  if [[ -z "${LITELLM_LAB_PYTHON:-}" ]]; then
    python3 -m venv "$work/sdk"
    export LITELLM_LAB_PYTHON="$work/sdk/bin/python"
    "$LITELLM_LAB_PYTHON" -m pip install --only-binary=:all: -r scripts/litellm-lab-requirements.txt
  fi
  export LITELLM_LAB_PYTHON
  "$LITELLM_LAB_PYTHON" -m pip check
  GOFLAGS="-buildvcs=false" AIGW_VERIFY_WEB=1 AIGW_GO_TEST_TIMEOUT=480s bash scripts/verify.sh | tee "$work/verify.log"
  if grep -Eq -- '--- SKIP:' "$work/verify.log"; then echo 'Skipped tests' >&2; exit 1; fi
  mkdir -p bin
  CGO_ENABLED=0 go build -buildvcs=false -trimpath -mod=readonly -o bin/ ./cmd/{gateway,guardrails,migrate,aigw}
)
bash "$work/iam/deploy/build-release.sh"
bash "$work/gateway/scripts/test-release-binaries.sh" "$work/gateway/bin" "$work"/iam/control-plane/target/control-plane-*.jar
bash "$work/iam/deploy/verify-console.sh" "$work/gateway"
bash "$work/iam/tests/nginx-health.sh"
(
  unset LAB_AKB_DIR LAB_OCTOP LAB_GROUP_UI LAB_EAC_ORIGIN LAB_EAC_TOKEN LAB_EAC_SEED
  GOFLAGS="-buildvcs=false" GATEWAY_DIR="$work/gateway" bash "$work/iam/tests/run-keycloak-proxy.sh"
)
python3 "$work/gateway/scripts/release.py" pack "$version" "$gateway_sha" "$iam_sha" "$VITE_KEYCLOAK_URL" \
  "$work/gateway" "$work/iam" "$output" >"$work/digest"
printf '%s  %s\n' "$(cat "$work/digest")" "$(basename "$output")" | tee "$output.sha256"
