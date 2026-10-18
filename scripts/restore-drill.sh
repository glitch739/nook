#!/usr/bin/env bash
# Backup/restore drill on disposable data. Never touches a real instance.
#
#   scripts/restore-drill.sh [image]     (default: nook:latest)
#
# 1. Starts a throwaway Nook container on an empty temp directory.
# 2. Creates users, a private page, a collection, a database row, an
#    image and an attachment through the API.
# 3. Runs `nook backup` the documented way (inside the container).
# 4. Extracts the archive into a second temp directory and starts a
#    second container on it.
# 5. Checks the restored instance: content, relations, file bytes
#    (sha256), permissions, and runs `nook backup` there too, which
#    checks the database's integrity and that every referenced upload
#    is present.
# Prints PASS/FAIL per check; exits non-zero on any failure. Both
# containers and the temp directory are removed afterwards.
set -euo pipefail

IMAGE=${1:-nook:latest}
SRC_PORT=${DRILL_SRC_PORT:-18097}
DST_PORT=${DRILL_DST_PORT:-18098}
WORK=$(mktemp -d)
SRC=nook-drill-src-$$
DST=nook-drill-dst-$$
PASSWORD="drill-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
FAILED=0

cleanup() {
  docker rm -f "$SRC" "$DST" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

pass() { echo "PASS  $*"; }
fail() { echo "FAIL  $*"; FAILED=1; }
check() { local what=$1; shift; if "$@"; then pass "$what"; else fail "$what"; fi; }

start() { # name port datadir
  docker run -d --name "$1" --user "$(id -u):$(id -g)" \
    --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges:true \
    -p "127.0.0.1:$2:8080" -v "$3:/data" \
    -e NOOK_REGISTRATION=open -e NOOK_COOKIE_SECURE=false \
    -e NOOK_PUBLIC_URL="http://127.0.0.1:$2" \
    "$IMAGE" >/dev/null
  for _ in $(seq 60); do
    curl -fsS "http://127.0.0.1:$2/healthz" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  docker logs "$1" | tail -20
  echo "FAIL  $1 did not become healthy"; exit 1
}

# api PORT JAR METHOD PATH [JSON]  -> body on stdout, fails on HTTP >= 400
api() {
  local port=$1 jar=$2 method=$3 path=$4 body=${5:-}
  curl -fsS -X "$method" -b "$jar" -c "$jar" -H 'Content-Type: application/json' \
    ${body:+--data "$body"} "http://127.0.0.1:$port$path"
}
status() { # PORT JAR METHOD PATH -> HTTP status only
  curl -s -o /dev/null -w '%{http_code}' -X "$3" -b "$2" "http://127.0.0.1:$1$4"
}
upload() { # PORT JAR PATH FILE NAME
  curl -fsS -b "$2" -F "file=@$4;filename=$5" "http://127.0.0.1:$1$3"
}
sha() { sha256sum | cut -d' ' -f1; }

mkdir -p "$WORK/src" "$WORK/dst" "$WORK/jars"
echo "Image: $IMAGE   work dir: $WORK"
start "$SRC" "$SRC_PORT" "$WORK/src"

# ---- 2. Fixtures -----------------------------------------------------------
A=$WORK/jars/alice B=$WORK/jars/bob
api "$SRC_PORT" "$A" POST /api/auth/register "{\"email\":\"alice@example.com\",\"username\":\"alice\",\"display_name\":\"Alice Example\",\"password\":\"$PASSWORD\"}" >/dev/null
api "$SRC_PORT" "$B" POST /api/auth/register "{\"email\":\"bob@example.com\",\"username\":\"bob\",\"password\":\"$PASSWORD\"}" >/dev/null
SPACE=$(api "$SRC_PORT" "$A" GET /api/spaces | jq -r '.[] | select(.type=="private") | .id')

CONTENT='{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"drill-secret-content"}]}]}'
PAGE=$(api "$SRC_PORT" "$A" POST "/api/spaces/$SPACE/pages" '{"title":"Drill page"}' | jq -r .id)
api "$SRC_PORT" "$A" PUT "/api/pages/$PAGE" "$(jq -nc --arg c "$CONTENT" '{content_json:$c}')" >/dev/null
COLL=$(api "$SRC_PORT" "$A" POST "/api/spaces/$SPACE/pages" '{"title":"Drill collection","kind":"collection"}' | jq -r .id)
ITEM=$(api "$SRC_PORT" "$A" POST "/api/spaces/$SPACE/pages" "{\"title\":\"Collected doc\",\"parent_page_id\":\"$COLL\"}" | jq -r .id)
DB=$(api "$SRC_PORT" "$A" POST "/api/spaces/$SPACE/pages" '{"title":"Drill database","kind":"database"}' | jq -r .id)
ROW=$(api "$SRC_PORT" "$A" POST "/api/spaces/$SPACE/pages" "{\"title\":\"Row 1\",\"parent_page_id\":\"$DB\"}" | jq -r .id)
PROP=$(api "$SRC_PORT" "$A" POST "/api/pages/$DB/properties" '{"name":"Note","type":"text"}' | jq -r .id)
api "$SRC_PORT" "$A" PUT "/api/pages/$ROW/properties/$PROP" '{"value":"drill-cell"}' >/dev/null

printf 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==' | base64 -d >"$WORK/img.png"
head -c 300000 /dev/urandom >"$WORK/report.pdf"
IMG_URL=$(upload "$SRC_PORT" "$A" "/api/pages/$PAGE/images" "$WORK/img.png" img.png | jq -r .url)
ATT_URL=$(upload "$SRC_PORT" "$A" "/api/pages/$PAGE/attachments" "$WORK/report.pdf" report.pdf | jq -r .url)
IMG_SHA=$(sha <"$WORK/img.png") ATT_SHA=$(sha <"$WORK/report.pdf")
check "source: bob cannot read alice's page" test "$(status "$SRC_PORT" "$B" GET "/api/pages/$PAGE")" = 404

# ---- 3. Backup, the documented way -----------------------------------------
docker exec "$SRC" nook backup -dir /data/backups -keep 14
ARCHIVE=$(ls "$WORK"/src/backups/nook-backup-*.tar.gz | tail -1)
check "backup archive written ($(du -h "$ARCHIVE" | cut -f1))" test -s "$ARCHIVE"

# ---- 4. Restore into a separate instance -----------------------------------
tar -xzf "$ARCHIVE" -C "$WORK/dst"
start "$DST" "$DST_PORT" "$WORK/dst"

# ---- 5. Verify -------------------------------------------------------------
A2=$WORK/jars/alice2 B2=$WORK/jars/bob2
check "restored: alice can log in" test "$(api "$DST_PORT" "$A2" POST /api/auth/login "{\"login\":\"alice\",\"password\":\"$PASSWORD\"}" | jq -r .username)" = alice
api "$DST_PORT" "$B2" POST /api/auth/login "{\"login\":\"bob\",\"password\":\"$PASSWORD\"}" >/dev/null
GOT=$(api "$DST_PORT" "$A2" GET "/api/pages/$PAGE")
check "restored: page title and content" test "$(jq -r .title <<<"$GOT")|$(jq -r .content_json <<<"$GOT")" = "Drill page|$CONTENT"
check "restored: collection holds its document" test "$(api "$DST_PORT" "$A2" GET "/api/pages/$COLL/items" | jq -r '.[0].id')" = "$ITEM"
check "restored: database cell value" test "$(api "$DST_PORT" "$A2" GET "/api/pages/$DB/rows" | jq -r --arg r "$ROW" --arg p "$PROP" '.rows[] | select(.id==$r) | .values[$p]')" = drill-cell
check "restored: image bytes (sha256)" test "$(curl -fsS -b "$A2" "http://127.0.0.1:$DST_PORT$IMG_URL" | sha)" = "$IMG_SHA"
check "restored: attachment bytes (sha256)" test "$(curl -fsS -b "$A2" "http://127.0.0.1:$DST_PORT$ATT_URL" | sha)" = "$ATT_SHA"
check "restored: bob still cannot read alice's page" test "$(status "$DST_PORT" "$B2" GET "/api/pages/$PAGE")" = 404
check "restored: bob's search does not find alice's text" test "$(api "$DST_PORT" "$B2" GET "/api/search?q=drill" | jq length)" = 0
check "restored: alice's search finds her page" test "$(api "$DST_PORT" "$A2" GET "/api/search?q=drill" | jq -r '.[].page_id' | grep -c "$PAGE")" -ge 1
check "restored: integrity_check ok and every referenced upload present" \
  docker exec "$DST" nook backup -dir /tmp/verify -keep 1

echo
if [ "$FAILED" = 0 ]; then echo "Restore drill: all checks passed."; else echo "Restore drill: FAILED."; exit 1; fi
