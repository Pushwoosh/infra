#!/usr/bin/env bash
# Starts Redis 8.2 for the live tests: one node with an ACL user on a plain and a TLS port, and a 3-master
# cluster on TLS (bus included). Certificates name only redis.test, so a client must pin server_name.
# Usage: eval "$(redis/testdata/e2e.sh up)" && go test ./redis/ ; redis/testdata/e2e.sh down
set -euo pipefail

ENGINE=${ENGINE:-$(command -v podman || command -v docker)}
IMAGE=${IMAGE:-docker.io/library/redis:8.2}
BASE=${BASE_PORT:-26400}
DIR=${E2E_DIR:-${TMPDIR:-/tmp}/infra-redis-e2e}
USER_NAME=app
PASSWORD=e2e-password

down() {
  for n in single c1 c2 c3; do "$ENGINE" rm -f "infra-redis-e2e-$n" >/dev/null 2>&1 || true; done
  rm -rf "$DIR"
}

certs() {
  mkdir -p "$DIR" && cd "$DIR"
  openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=infra-e2e-ca -keyout ca.key -out ca.crt 2>/dev/null
  openssl req -newkey rsa:2048 -nodes -subj /CN=redis.test -keyout server.key -out server.csr 2>/dev/null
  printf 'subjectAltName=DNS:redis.test\n' >san.ext
  openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 1 -extfile san.ext -out server.crt 2>/dev/null
  chmod 644 ./*.key
}

node() {
  local name=$1 port=$2 tls_port=$3; shift 3
  "$ENGINE" run -d --name "infra-redis-e2e-$name" --network host -v "$DIR:/tls:ro,Z" "$IMAGE" redis-server \
    --port "$port" --tls-port "$tls_port" --save '' --appendonly no \
    --tls-cert-file /tls/server.crt --tls-key-file /tls/server.key --tls-ca-cert-file /tls/ca.crt \
    --tls-auth-clients no --user default off --user "$USER_NAME" on ">$PASSWORD" '~*' '&*' '+@all' "$@" >/dev/null
}

up() {
  down
  certs
  node single "$BASE" $((BASE + 1))
  local addrs=()
  for i in 1 2 3; do
    node "c$i" $((BASE + 10 + i)) $((BASE + 20 + i)) --cluster-enabled yes --tls-cluster yes \
      --cluster-config-file "/data/nodes.conf"
    addrs+=("127.0.0.1:$((BASE + 20 + i))")
  done
  sleep 1
  "$ENGINE" exec infra-redis-e2e-c1 redis-cli --tls --cacert /tls/ca.crt --sni redis.test \
    --user "$USER_NAME" --pass "$PASSWORD" --no-auth-warning --cluster create "${addrs[@]}" --cluster-yes >&2
  until "$ENGINE" exec infra-redis-e2e-c1 redis-cli -p $((BASE + 11)) --user "$USER_NAME" --pass "$PASSWORD" \
    --no-auth-warning cluster info | grep -q cluster_state:ok; do sleep 1; done

  echo "export REDIS_E2E_ADDR=127.0.0.1:$BASE REDIS_E2E_TLS_ADDR=127.0.0.1:$((BASE + 1))"
  echo "export REDIS_E2E_CLUSTER_TLS_ADDR=$(IFS=,; echo "${addrs[*]}")"
  echo "export REDIS_E2E_USER=$USER_NAME REDIS_E2E_PASSWORD=$PASSWORD"
  echo "export REDIS_E2E_CA_FILE=$DIR/ca.crt REDIS_E2E_SERVER_NAME=redis.test"
}

"${1:-up}"
