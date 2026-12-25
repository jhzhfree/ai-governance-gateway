#!/usr/bin/env bash
# Short-lived local test identities. Never use this CA in a shared deployment.
set -euo pipefail
umask 077
mkdir -m 700 "${1:?provide a new private directory outside the checkout}"
cd "$1"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 -subj /CN=DevCA -keyout ca.key -out ca.crt
for n in server analyst reviewer publisher iam; do
  openssl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -subj "/CN=$n" -keyout "$n.key" -out "$n.csr"
  if [[ "$n" == server ]]; then
    echo 'subjectAltName=IP:127.0.0.1'
  else
    echo "subjectAltName=URI:spiffe://demo.local/$n"
  fi >"$n.ext"
  openssl x509 -req -in "$n.csr" -CA ca.crt -CAkey ca.key -CAcreateserial -days 1 -out "$n.crt" -extfile "$n.ext"
done
