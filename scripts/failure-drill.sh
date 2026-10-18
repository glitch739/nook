#!/usr/bin/env bash
# Failure-condition drill on disposable containers. Never touches a real
# instance.
#
#   scripts/failure-drill.sh [image]     (default: nook:latest)
#
# Checks that Nook fails safely and keeps existing data when:
#   1. the data disk fills up (data on a 48 MB tmpfs)
#   2. an upload is cut off half way
#   3. the container restarts
#   4. the Tika text extractor is unreachable
#   5. the data directory is not writable
#   6. the database file is corrupt
# and that none of the logs contain the admin password.
set -euo pipefail

IMAGE=${1:-nook:latest}
PORT=${DRILL_PORT:-18099}
WORK=$(mktemp -d)
NAME=nook-fail-$$
PASSWORD="fail-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
JAR=$WORK/jar
FAILED=0

cleanup() {
  docker rm -f "$NAME" "$NAME-ro" "$NAME-bad" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT
pass() { echo "PASS  $*"; }
fail() { echo "FAIL  $*"; FAILED=1; }
check() { local what=$1; shift; if "$@"; then pass "$what"; else fail "$what"; fi; }

healthy() {
  for _ in $(seq 60); do
    curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  return 1
}
api() { curl -fsS -X "$2" -b "$JAR" -c "$JAR" -H 'Content-Type: application/json' ${3:+--data "$3"} "http://127.0.0.1:$PORT$1"; }
code() { curl -s -o /dev/null -w '%{http_code}' -b "$JAR" "$@"; }
files() { docker exec "$NAME" sh -c 'ls /data/uploads 2>/dev/null | wc -l'; }

echo "Image: $IMAGE"
docker run -d --name "$NAME" --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp \
  --mount "type=tmpfs,destination=/data,tmpfs-size=50331648,tmpfs-mode=1777" \
  --cap-drop ALL --security-opt no-new-privileges:true -p "127.0.0.1:$PORT:8080" \
  -e NOOK_COOKIE_SECURE=false -e NOOK_PUBLIC_URL="http://127.0.0.1:$PORT" \
  -e NOOK_ADMIN_USERNAME=admin -e NOOK_ADMIN_PASSWORD="$PASSWORD" \
  -e NOOK_TIKA_URL=http://127.0.0.1:9 \
  "$IMAGE" >/dev/null
healthy || { docker logs "$NAME" | tail; echo "FAIL  did not start"; exit 1; }

api /api/auth/login POST "{\"login\":\"admin\",\"password\":\"$PASSWORD\"}" >/dev/null
SPACE=$(api /api/spaces GET | jq -r '.[0].id')
PAGE=$(api "/api/spaces/$SPACE/pages" POST '{"title":"Keep me"}' | jq -r .id)
api "/api/pages/$PAGE" PUT '{"content_json":"{\"type\":\"doc\",\"content\":[{\"type\":\"paragraph\",\"content\":[{\"type\":\"text\",\"text\":\"before the disk filled\"}]}]}"}' >/dev/null

# ---- 4. Tika unreachable: upload still works, indexing reports failure --
echo "hello" >"$WORK/note.txt"
ATT=$(curl -fsS -b "$JAR" -F "file=@$WORK/note.txt;filename=note.txt" "http://127.0.0.1:$PORT/api/pages/$PAGE/attachments" | jq -r .id)
check "tika down: attachment upload still succeeds" test -n "$ATT"
check "tika down: the server stays healthy" curl -fsS "http://127.0.0.1:$PORT/healthz" -o /dev/null

# ---- 2. Interrupted upload leaves no partial file ----------------------
head -c 8000000 /dev/urandom >"$WORK/big.pdf"
BEFORE=$(files)
curl -s -o /dev/null -b "$JAR" --limit-rate 500k --max-time 2 \
  -F "file=@$WORK/big.pdf;filename=big.pdf" "http://127.0.0.1:$PORT/api/pages/$PAGE/attachments" || true
sleep 1
check "interrupted upload: no partial file left ($BEFORE -> $(files))" test "$(files)" = "$BEFORE"

# ---- 1. Disk full ------------------------------------------------------
head -c 20000000 /dev/urandom >"$WORK/fill.pdf"
LAST=201
for _ in 1 2 3 4; do
  LAST=$(code -F "file=@$WORK/fill.pdf;filename=fill.pdf" "http://127.0.0.1:$PORT/api/pages/$PAGE/attachments")
  [ "$LAST" = 201 ] || break
done
check "disk full: upload refused with an error ($LAST), not accepted" test "$LAST" != 201
check "disk full: server still healthy" curl -fsS "http://127.0.0.1:$PORT/healthz" -o /dev/null
check "disk full: existing page still readable" test "$(api "/api/pages/$PAGE" GET | jq -r .title)" = "Keep me"
NEWPAGE=$(code -X POST -H 'Content-Type: application/json' --data '{"title":"while full"}' "http://127.0.0.1:$PORT/api/spaces/$SPACE/pages")
echo "      (creating a page while full answered $NEWPAGE)"
check "disk full: database integrity and every referenced upload intact" \
  docker exec "$NAME" sh -c 'nook backup -dir /tmp/check -keep 1 >/dev/null 2>&1'

check "logs: the admin password never appears" bash -c "! docker logs $NAME 2>&1 | grep -qF -- '$PASSWORD'"
docker rm -f "$NAME" >/dev/null

# ---- 3. Restart (data on a real directory, as in production) -----------
mkdir -p "$WORK/rs"
docker run -d --name "$NAME" --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp \
  --cap-drop ALL --security-opt no-new-privileges:true -p "127.0.0.1:$PORT:8080" -v "$WORK/rs:/data" \
  -e NOOK_COOKIE_SECURE=false -e NOOK_PUBLIC_URL="http://127.0.0.1:$PORT" \
  -e NOOK_ADMIN_USERNAME=admin -e NOOK_ADMIN_PASSWORD="$PASSWORD" "$IMAGE" >/dev/null
healthy
rm -f "$JAR"
api /api/auth/login POST "{\"login\":\"admin\",\"password\":\"$PASSWORD\"}" >/dev/null
SPACE=$(api /api/spaces GET | jq -r '.[0].id')
PAGE=$(api "/api/spaces/$SPACE/pages" POST '{"title":"Survives restarts"}' | jq -r .id)
docker restart "$NAME" >/dev/null
check "restart: healthy again" healthy
check "restart: session and content survived" test "$(api "/api/pages/$PAGE" GET | jq -r .title)" = "Survives restarts"
check "restart: the old process drained and logged \"stopped\"" bash -c "docker logs $NAME 2>&1 | grep -q '\"msg\":\"stopped\"'"
docker rm -f "$NAME" >/dev/null

# ---- 5. Data directory not writable: refuses to start, says why --------
mkdir -p "$WORK/ro"
docker run -d --name "$NAME-ro" --user "$(id -u):$(id -g)" -v "$WORK/ro:/data:ro" "$IMAGE" >/dev/null
sleep 3
check "read-only data dir: container exits instead of running" test "$(docker inspect -f '{{.State.Running}}' "$NAME-ro")" = false
echo "      log: $(docker logs "$NAME-ro" 2>&1 | tail -1 | cut -c1-140)"

# ---- 6. Corrupt database: refuses to start, says why -------------------
mkdir -p "$WORK/bad" && head -c 65536 /dev/urandom >"$WORK/bad/nook.db"
docker run -d --name "$NAME-bad" --user "$(id -u):$(id -g)" -v "$WORK/bad:/data" "$IMAGE" >/dev/null
sleep 3
check "corrupt database: container exits instead of running" test "$(docker inspect -f '{{.State.Running}}' "$NAME-bad")" = false
echo "      log: $(docker logs "$NAME-bad" 2>&1 | tail -1 | cut -c1-140)"

echo
if [ "$FAILED" = 0 ]; then echo "Failure drill: all checks passed."; else echo "Failure drill: FAILED."; exit 1; fi
