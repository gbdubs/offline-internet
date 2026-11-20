#!/bin/bash
# Breaks an Ark on purpose and checks that it recovers. Uses a temporary exFAT
# disk image and a throwaway home folder; real drives are never touched.
#   scripts/fault-test.sh SOURCE_LIBRARY   (a library holding the items below)
set -uo pipefail
cd "$(dirname "$0")/.."
SRC=${1:?usage: fault-test.sh SOURCE_LIBRARY}
ITEMS='["water-treatment","knots","devdocs","docs-programming","llm-small"]'
W=$(mktemp -d /tmp/arkfault.XXXX); IMG=$W/d.sparseimage; M=$W/m; H=$W/home; D=$M/Ark
mkdir -p "$M" "$H"
fails=0
pass() { echo "PASS  $*"; }
fail() { echo "FAIL  $*"; fails=$((fails+1)); }
check() { if eval "$2"; then pass "$1"; else fail "$1"; fi; }
attach() { hdiutil attach -quiet "$IMG" -nobrowse -mountpoint "$M" "$@" 2>/dev/null; }
detach() { hdiutil detach -quiet ${1:-} "$M" 2>/dev/null; }
get() { curl -s -m 20 "localhost:$1$2"; }
post() { curl -s -m 30 -X POST "localhost:$1$2" -H 'X-Ark: 1' -d "${3:-{\}}"; }
py() { python3 -c "import json,sys;d=json.load(sys.stdin);print($1)" 2>/dev/null; }
up() { for _ in $(seq 1 60); do curl -s -m 1 -o /dev/null "localhost:$1/api/jobs" && return 0; sleep 0.25; done; return 1; }
PIDS=()
start() { # exe root port
  env -i HOME="$H" PATH=/usr/bin:/bin:/usr/sbin "$1/Contents/Resources/ark-server" --root "$2" --no-browser --port "$3" >>"$W/log" 2>&1 &
  LAST=$!; PIDS+=($LAST); up "$3"
}
stop() { kill "$1" 2>/dev/null; for _ in $(seq 1 40); do kill -0 "$1" 2>/dev/null || break; sleep 0.1; done; sleep 0.3; }
jobs_done() { for _ in $(seq 1 ${2:-480}); do get $1 /api/jobs | python3 -c "import json,sys;sys.exit(0 if all(j['state'] in('done','failed','canceled') for j in json.load(sys.stdin)['jobs']) else 1)" && return 0; sleep 0.25; done; return 1; }
job_failures() { get $1 /api/jobs | py "sum(j['state']=='failed' for j in d['jobs'])"; }
cleanup() { for p in "${PIDS[@]}"; do kill -9 $p 2>/dev/null; done; pkill -f "$W" 2>/dev/null; sleep 0.5; detach -force; rm -rf "$W"; }
trap cleanup EXIT

hdiutil create -quiet -size 6g -type SPARSE -fs ExFAT -volname ARKFAULT "$IMG" 2>/dev/null; attach
rm -rf "$SRC/Ark.app"; cp -R dist/Ark.app "$SRC/"
SA=$SRC/Ark.app

echo "== Unplugging the destination during a copy"
start "$SA" "$SRC" 7801; S=$LAST
post 7801 /api/clone "{\"dest\":\"$M\",\"items\":$ITEMS,\"name\":\"Fault\"}" >/dev/null
for _ in $(seq 1 400); do [ -f "$D/ark/content/models/llm-small/Qwen3.5-4B-Q4_K_M.gguf.landing" ] && [ "$(stat -f %z "$D/ark/content/models/llm-small/Qwen3.5-4B-Q4_K_M.gguf.landing")" -gt 300000000 ] && break; sleep 0.05; done
detach -force; sleep 2
check "copy reports failure instead of hanging" '[ "$(get 7801 /api/jobs | py "d[\"jobs\"][0][\"state\"]")" = failed ]'
stop $S; attach
check "items finished before the unplug are recorded" 'python3 -c "import json;d=json.load(open(\"$D/ark/state.json\"));assert \"water-treatment\" in d[\"items\"] and \"llm-small\" not in d[\"items\"]"'
check "app on the interrupted drive is intact" 'codesign --verify --deep --strict "$D/Ark.app"'
start "$SA" "$SRC" 7801; S=$LAST
post 7801 /api/clone "{\"dest\":\"$M\",\"items\":$ITEMS,\"name\":\"Fault\"}" >/dev/null; jobs_done 7801
check "copy resumes and finishes" '[ "$(job_failures 7801)" = 0 ]'
stop $S

A=$D/Ark.app
echo "== Corrupted state files"
start "$A" "$D" 7802; S=$LAST; stop $S
: > "$D/ark/state.json"; start "$A" "$D" 7802; S=$LAST; sleep 1
check "empty state file restored from backup" '[ "$(get 7802 /api/status | py "d[\"installedCount\"]")" -ge 5 ]'
stop $S
head -c 4096 /dev/urandom > "$D/ark/state.json"; head -c 100 /dev/urandom > "$D/ark/state.json.bak"
start "$A" "$D" 7802; S=$LAST; sleep 2
check "both state files destroyed: contents rebuilt from disk" '[ "$(get 7802 /api/status | py "d[\"installedCount\"]")" = 5 ]'
check "search works after rebuild" '[ "$(get 7802 "/api/search?q=git+rebase" | py "d[\"total\"]")" -gt 0 ]'
stop $S
echo garbage > "$D/ark/catalog.json"; echo '{' > "$D/ark/settings.json"
start "$A" "$D" 7802; S=$LAST
check "damaged catalog and settings don't stop startup" '[ -n "$(get 7802 /api/status | py "d[\"version\"]")" ]'
rm -f "$D/ark/catalog.json"; stop $S

echo "== Landing, unplugged mid-copy"
start "$A" "$D" 7803; S=$LAST
post 7803 /api/land '{"app":true,"ids":["water-treatment","knots","llm-small"]}' >/dev/null
L=$H/Ark/ark/content/models/llm-small/Qwen3.5-4B-Q4_K_M.gguf.landing
for _ in $(seq 1 400); do [ -f "$L" ] && [ "$(stat -f %z "$L")" -gt 300000000 ] && break; sleep 0.05; done
detach -force; sleep 2; kill -9 $S 2>/dev/null; sleep 0.5; attach
check "partial copy kept on the computer" '[ -s "$L" ]'
start "$A" "$D" 7803; S=$LAST; sleep 1
check "unclean shutdown is noticed" '[ "$(get 7803 /api/health | py "d[\"unclean\"]")" = True ]'
check "landing plan shows it as resumable" '[ "$(get 7803 /api/land/plan | py "[i[\"status\"] for i in d[\"plan\"][\"items\"] if i[\"id\"]==\"llm-small\"][0]")" = partial ]'
post 7803 /api/land '{"app":true,"ids":["water-treatment","knots","llm-small"]}' >/dev/null; jobs_done 7803
check "landing finishes" '[ "$(job_failures 7803)" = 0 ] && [ ! -e "$L" ]'
check "landed app is intact" 'codesign --verify --deep --strict "$H/Ark/Ark.app"'

echo "== Silent damage and repair from another Ark"
Z=$(ls "$D"/ark/content/zim/zimgit-water*.zim); printf 'X' | dd of="$Z" bs=1 seek=4096 conv=notrunc 2>/dev/null
rm -f "$D"/ark/content/zim/zimgit-knots*.zim
post 7803 /api/health/check >/dev/null; sleep 0.5; jobs_done 7803
check "full check finds the flipped bit and the missing file" '[ "$(get 7803 /api/health | py "\",\".join(sorted(p[\"kind\"] for p in d[\"report\"][\"problems\"]))")" = damaged,missing ]'
post 7803 /api/health/repair >/dev/null; sleep 0.5; jobs_done 7803; sleep 1
check "repair finished from the landed copy" '[ "$(job_failures 7803)" = 0 ] && [ "$(get 7803 /api/status | py "d[\"problems\"]")" = 0 ] && cmp -s "$Z" "$H/Ark/ark/content/zim/$(basename "$Z")"'
post 7803 /api/jobs/clear >/dev/null; post 7803 /api/health/check >/dev/null; sleep 0.5; jobs_done 7803
check "a second full check is clean" '[ "$(get 7803 /api/health | py "len(d[\"report\"][\"problems\"])")" = 0 ]'

echo "== Crashes"
K=$(pgrep -f "kiwix-serve.*$W" | head -1); kill -9 "$K" 2>/dev/null; sleep 6
check "search recovers after its server is killed" '[ "$(get 7803 "/api/search?q=git+rebase" | py "d[\"total\"]")" -gt 0 ]'
OLDK=$(pgrep -f "kiwix-serve.*$W" | head -1); kill -9 $S; sleep 0.5
start "$A" "$D" 7803; S=$LAST; sleep 2
check "orphaned search server from a crash is cleaned up" '! kill -0 "$OLDK" 2>/dev/null'
start "$A" "$D" 7804; T=$LAST; sleep 1
check "second launch joins instead of competing" 'grep -q "ARK_URL=http://127.0.0.1:7803" "$W/log" && kill -0 "$T"'
stop $T; stop $S

echo "== Drive disappears and returns while Ark keeps running"
start "$SA" "$D" 7805; S=$LAST; sleep 1
drive_state() { for _ in $(seq 1 30); do [ "$(get 7805 /api/status | py "d[\"driveMissing\"]")" = "$1" ] && return 0; sleep 0.5; done; return 1; }
for _ in 1 2 3 4 5; do detach -force; mount | grep -q "$M" || break; sleep 1; done
check "missing drive is reported within 15 seconds" 'drive_state True'
attach
check "reconnect is detected within 15 seconds" 'drive_state False'
sleep 2
check "search works after reconnecting" '[ "$(get 7805 "/api/search?q=git+rebase" | py "d[\"total\"]")" -gt 0 ]'
stop $S

echo "== Read-only drive"
detach; attach -readonly
start "$A" "$D" 7806; S=$LAST; sleep 2
check "opens read-only and warns" '[ "$(get 7806 /api/status | py "d[\"disk\"][\"readOnly\"] and len(d[\"notices\"])>0")" = True ]'
check "search still works read-only" '[ "$(get 7806 "/api/search?q=git+rebase" | py "d[\"total\"]")" -gt 0 ]'
stop $S
echo; [ $fails = 0 ] && echo "ALL PASSED" || echo "$fails FAILED"
exit $fails
