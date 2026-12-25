#!/usr/bin/env bash
# The link agent updating itself, end to end on this machine: the real bridge, rmctl,
# launcher (device/agent-run.sh) and agents built for this processor, no tablet. Every
# scenario has its own throwaway HOME, port and "service" (a loop, as systemd would do),
# and they run side by side. A power cut is kill -9 of the launcher and the agent at once.
#   test-update.sh [scenarios|cuts|full]    one half only (they can run at the same time), or the full disk; default both
set -euo pipefail
part=${1:-all}
here=$(cd "$(dirname "$0")" && pwd)
export GOMODCACHE=$(go env GOMODCACHE) GOCACHE=$(go env GOCACHE)
top=$(mktemp -d); bin=$top/bin; mkdir "$bin"
cleanup() { set +e; for p in "$top"/*/pids; do [[ -f $p ]] && while read -r g; do kill -9 -- "-$g" 2>/dev/null; done <"$p"; done
  [[ ! -f $top/box ]] || docker rm -f "$(cat "$top/box")" >/dev/null 2>&1; rm -rf "$top"; }
trap cleanup EXIT
SH=dash; command -v dash >/dev/null || SH=sh
BB=$SH; command -v busybox >/dev/null && BB="busybox sh"   # the tablet's shell

cd "$here"
build() { local out=$1 v=$2; shift 2; go build "$@" -ldflags "-X main.agentVersion=$v ${LD:-}" -o "$bin/$out" ./cmd/rmlink-agent; }
go build -o "$bin/" ./cmd/rmlink-bridge ./cmd/rmctl
build A old1; build B new2
for f in crash hang late slow brief; do LD="-X main.fault=$f" build $f "bad-$f" -tags faults; done
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o "$bin/arm" ./cmd/rmlink-agent
echo 'just some text' >"$bin/text"
head -c 3000000 "$bin/B" >"$bin/half"
cp "$bin/B" "$bin/holed"; dd if=/dev/zero of="$bin/holed" bs=1M seek=1 count=1 conv=notrunc status=none   # code wiped, frame intact
cp "$(type -P true)" "$bin/true"

fail() { echo "FAIL $name: $*"; for l in service.log bridge.log out; do echo "--- $l"; tail -15 "$HOME/$l" 2>/dev/null || true; done; [[ -z ${box:-} ]] || docker logs $box 2>&1 | tail -15; exit 1; }
pass() { echo "PASS $*"; }

# setup NAME PORT: a home with a paired agent A; TRIAL and MIN seconds and SHELL_ may be set before.
setup() {
  name=$1 port=$2; export HOME=$top/$name; dir=$HOME/rk; mkdir -p "$dir" "$HOME/agent" "$HOME/apps/maze"
  echo 1224-abc >"$HOME/apps/maze/build-id"
  "$bin/rmctl" keygen >/dev/null; cp "$HOME"/.config/remarkabit/keys/*.key "$HOME/agent/link.key"
  echo "{\"url\":\"ws://127.0.0.1:$port/ws\"}" >"$HOME/agent/link.json"
  cp "$bin/A" "$dir/rmlink-agent"
  cat >"$HOME/service.sh" <<S
export RMLINK_DIR=$dir RMLINK_TRIAL_SECONDS=${TRIAL:-8} RMLINK_MIN_SECONDS=${MIN:-2} RMLINK_RESTART_SECONDS=0.3 RMLINK_INKLOG_DIR=$HOME/ink
while :; do ${SHELL_:-$BB} $here/../device/agent-run.sh -config $HOME/agent -apps $HOME/apps -app-api 127.0.0.1:$((port + 1000)) -pen "" -touch ""; sleep 0.3; done
S
  bridge_on; power_on; wait_for A
}
start() { setsid "$@" & last=$!; echo $last >>"$HOME/pids"; }
bridge_on() { start "$bin/rmlink-bridge" -listen 127.0.0.1:$port >>"$HOME/bridge.log" 2>&1; bridge=$last; for _ in $(seq 50); do [[ -S $HOME/.config/remarkabit/bridge.sock ]] && break; sleep 0.1; done; }
bridge_off() { kill -9 -- -$bridge; wait $bridge 2>/dev/null || true; }
power_on() { start bash "$HOME/service.sh" >>"$HOME/service.log" 2>&1; svc=$last; }
power_cut() { kill -9 -- -$svc; wait $svc 2>/dev/null || true; }
sha() { sha256sum "$1" | cut -d' ' -f1; }
# wait_for X...: connected and settled (no trial) with one of these agents; sets got
wait_for() {
  local st b
  for _ in $(seq 200); do
    st=$("$bin/rmctl" status 2>/dev/null || true)
    if grep -q '"on_trial": false' <<<"$st" && grep -q '"ready": true' <<<"$st"; then
      for b in "$@"; do grep -q "$(sha "$bin/$b")" <<<"$st" && { got=$b; return 0; }; done
    fi
    sleep 0.15
  done
  fail "no agent of: $* is connected; status: $st"
}
update() { "$bin/rmctl" update-agent --force "$1" >"$HOME/out" 2>&1; }
# in_place X: X is the installed program, whole, and nothing of a trial is left
in_place() {
  [[ $(sha "$dir/rmlink-agent") == "$(sha "$bin/$1")" ]] || fail "installed agent is not $1"
  local left i
  for i in $(seq 100); do # the launcher tidies up right after the swap
    left=$(cd "$dir" && ls -A | grep -vxE 'rmlink-agent(\.old)?|update-result' || true)
    [[ -n $left ]] || break
    sleep 0.1
  done
  [[ -z $left ]] || fail "left over: $left"
}

t_good() {
  setup good 19100
  update "$bin/B" || fail "update refused"
  grep -q 'updated: agent old1 -> new2' "$HOME/out" || fail "wrong report"
  wait_for B; in_place B
  [[ $(sha "$dir/rmlink-agent.old") == "$(sha "$bin/A")" ]] || fail "old agent not kept"
  "$bin/rmctl" status | grep -q '"maze": "1224-abc"' || fail "no app version in status"
  power_cut; power_on; wait_for B
  update "$bin/B" && fail "same agent taken again"; grep -q 'already running' "$HOME/out" || fail "wrong reason"
  local x; for x in A B A B A; do update "$bin/$x" || fail "update to $x"; wait_for $x; in_place $x; done # quick handovers are no short runs
  pass "good agent: tried, kept, old one kept as .old, survives a restart, can be updated again; status shows versions"
}
t_refused() {
  setup refused 19101
  local f why
  while read -r f why; do
    update "$bin/$f" && fail "$f accepted"
    grep -q "$why" "$HOME/out" || fail "$f: wrong reason"
    in_place A
  done <<'L'
text not a whole Linux program
arm another processor
half not a whole Linux program
holed self-test failed
true did not report
L
  "$bin/rmctl" update-agent "$bin/B" >"$HOME/out" 2>&1 && fail "taken while the pen is not known to be idle"
  # A damaged copy, wrong size or SHA: straight to the bridge's socket, past rmctl's own sums.
  python3 - "$bin/B" "$HOME/.config/remarkabit/bridge.sock" >"$HOME/out" 2>&1 <<'P' || fail "damaged copies"
import base64, gzip, hashlib, http.client, json, socket, sys
b = open(sys.argv[1], "rb").read(); gz = gzip.compress(b, 1); sha = hashlib.sha256(b).hexdigest()
def call(size, sha, blob):
    c = http.client.HTTPConnection("x"); c.sock = socket.socket(socket.AF_UNIX); c.sock.connect(sys.argv[2])
    c.request("POST", "/call", json.dumps({"type": "update_agent", "blob": base64.b64encode(blob).decode(),
              "data": {"size": size, "sha256": sha, "force": True}}))
    return json.loads(c.getresponse().read())
flip = bytearray(b); flip[len(b) // 2] ^= 1
for what, want, args in [("cut short", "damaged", (len(b), sha, gz[:len(gz) // 2])),
                         ("one bit wrong", "wrong SHA-256", (len(b), sha, gzip.compress(bytes(flip), 1))),
                         ("too long", "wrong size", (len(b) - 1, sha, gz)), ("too short", "wrong size", (len(b) + 1, sha, gz)),
                         ("huge", "bad size", (1 << 40, sha, gz)), ("empty", "damaged", (len(b), sha, b""))]:
    r = call(*args); assert not r.get("ok") and want in r["error"], (what, r)
P
  in_place A; wait_for A
  [[ $(grep -c 'agent connected' "$HOME/bridge.log") == 1 ]] || fail "the old agent was interrupted"
  pass "refused with the old agent undisturbed: text, wrong processor, half a program, a damaged program, another program, pen in use, cut, bit flip, sizes"
}
t_fault() { # what, port, reason
  [[ $1 == late ]] && MIN=4
  setup "$1" "$2"
  update "$bin/$1" && fail "reported as updated"
  grep -q "not updated, the tablet runs agent old1: failed, back to the old agent: $3" "$HOME/out" || fail "wrong report"
  wait_for A; in_place A
  update "$bin/B" || fail "no update possible afterwards"; wait_for B; in_place B
  pass "agent that $4: back to the old one by itself; a good one can follow"
}
t_offline() { # a sound agent, but the PC is gone during the trial
  setup offline 19105
  update "$bin/B" & local u=$!
  for _ in $(seq 300); do grep -qs 'and checked' "$HOME/out" && break; sleep 0.02; done
  bridge_off # the old agent is just handing over
  for _ in $(seq 100); do [[ -e $dir/rmlink-agent.trying ]] && break; sleep 0.1; done
  for _ in $(seq 100); do [[ -e $dir/rmlink-agent.trying ]] || break; sleep 0.2; done
  in_place A
  bridge_on; wait_for A
  wait $u && fail "reported as updated"
  grep -q 'did not reach the PC within 8 s' "$HOME/out" || fail "wrong report"
  pass "PC unreachable during the trial: back to the old agent, which reconnects when the PC is back"
}
t_nowatch() { # rmctl is stopped after sending: the tablet finishes alone
  setup nowatch 19106
  update "$bin/B" & local u=$!
  for _ in $(seq 300); do [[ -e $dir/rmlink-agent.trying ]] && break; sleep 0.02; done
  pkill -9 -P $u; wait $u 2>/dev/null || true
  wait_for B; in_place B
  pass "rmctl gone during the trial: the tablet keeps the new agent once it has reached the PC"
}
t_linkcut() { # the connection breaks in the middle of the transfer
  setup linkcut 19107
  power_cut
  cat >"$HOME/proxy.py" <<'P'
import os, socket, sys, threading
up, listen, flag = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
s = socket.create_server(("127.0.0.1", listen))
def pump(a, b, cut):
    n = 0
    try:
        while d := a.recv(65536):
            n += len(d)
            if cut and n > 1_000_000 and not os.path.exists(flag):
                open(flag, "w").close(); break
            b.sendall(d)
    except OSError: pass
    for x in (a, b):
        try: x.shutdown(socket.SHUT_RDWR)
        except OSError: pass
while True:
    c, _ = s.accept(); u = socket.create_connection(("127.0.0.1", up))
    threading.Thread(target=pump, args=(c, u, False), daemon=True).start()
    threading.Thread(target=pump, args=(u, c, True), daemon=True).start()
P
  start python3 "$HOME/proxy.py" $port $((port + 2000)) "$HOME/was-cut"; sleep 0.5
  echo "{\"url\":\"ws://127.0.0.1:$((port + 2000))/ws\"}" >"$HOME/agent/link.json"
  power_on; wait_for A
  update "$bin/B" && fail "reported as updated"
  [[ -e $HOME/was-cut ]] || fail "the link was not cut"
  grep -q 'not updated, agent old1 keeps running: .*reply was lost' "$HOME/out" || fail "wrong report"
  wait_for A; in_place A
  update "$bin/B" || fail "second try"; wait_for B; in_place B
  pass "link cut in the middle of the transfer: nothing changed; the next try works"
}
t_lostreply() { # how, port: the connection breaks (reset, or closed in good order) while the new agent is checked, so the reply is lost
  setup "lost-$1" "$2"
  power_cut
  cat >"$HOME/proxy.py" <<'P'
import os, select, socket, struct, sys, threading
up, listen, how, flag = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3], sys.argv[4]
s = socket.create_server(("127.0.0.1", listen))
def serve(c):
    u = socket.create_connection(("127.0.0.1", up))
    try:
        while True:
            if os.path.exists(flag):
                os.rename(flag, flag + ".done")
                if how == "reset": c.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
                break
            for a in select.select([c, u], [], [], 0.05)[0]:
                d = a.recv(65536)
                if not d: return
                (u if a is c else c).sendall(d)
    except OSError: pass
    finally: c.close(); u.close()
while True: threading.Thread(target=serve, args=(s.accept()[0],), daemon=True).start()
P
  start python3 "$HOME/proxy.py" $port $((port + 2000)) "$1" "$HOME/cut"; sleep 0.5
  echo "{\"url\":\"ws://127.0.0.1:$((port + 2000))/ws\"}" >"$HOME/agent/link.json"
  power_on; wait_for A
  update "$bin/slow" & local u=$!
  for _ in $(seq 300); do [[ -n $(find "$dir" -name '.incoming-agent-*' -perm -100) ]] && break; sleep 0.02; done
  touch "$HOME/cut"
  for _ in $(seq 40); do [[ -e $HOME/cut.done ]] && break; sleep 0.05; done
  [[ -e $HOME/cut.done && ! -e $dir/rmlink-agent.next && ! -e $dir/rmlink-agent.trying ]] || fail "the link was not cut during the check"
  wait $u || fail "not reported as updated"
  grep -q 'no reply to the update' "$HOME/out" && grep -q 'updated: agent old1 -> bad-slow' "$HOME/out" || fail "wrong report"
  wait_for slow; in_place slow
  update "$bin/B" || fail "no update possible afterwards"; wait_for B; in_place B
  pass "link $3 between the check and the reply: the new agent is tried all the same, and rmctl reports it"
}
t_brief() { # it passes the trial and is kept, then dies soon after every start
  setup brief 19111
  update "$bin/brief" || true # seen as updated, or already gone again
  for _ in $(seq 300); do grep -q '^failed' "$dir/update-result" && break; sleep 0.1; done
  grep -q '^failed, back to the old agent: the new one ended 3 times in a row' "$dir/update-result" || fail "no way back: $(cat "$dir/update-result")"
  [[ $(grep -c 'short run' "$HOME/service.log") == 3 ]] || fail "not after 3 short runs"
  wait_for A; in_place A
  update "$bin/B" || fail "no update possible afterwards"; wait_for B; in_place B
  pass "agent that is kept, then dies soon after each start: back to the old one after 3 short runs; a good one can follow"
}
t_full() { # a 40 MB file system in a container, really full
  setup full 19108; power_cut
  box=rmlink-update-test-$$; echo $box >"$top/box"
  sed -i "s|RMLINK_DIR=[^ ]*|RMLINK_DIR=/small|" "$HOME/service.sh"
  local shell=(); [[ $BB != busybox* ]] || shell=(-v "$(type -P busybox):/usr/bin/busybox:ro")
  docker run -d --rm --name $box --network host --user "$(id -u):$(id -g)" --tmpfs "/small:exec,size=40m,uid=$(id -u),mode=755" \
    "${shell[@]}" -v "$top:$top" -v "$here/..:$here/..:ro" ubuntu:24.04 bash -c "cp $bin/A /small/rmlink-agent && exec bash $HOME/service.sh" >/dev/null
  in_box() { docker exec $box sh -c "$1"; }
  sum_is() { [[ $(in_box 'sha256sum </small/rmlink-agent' | cut -d' ' -f1) == "$(sha "$bin/$1")" ]] || fail "installed agent is not $1"; }
  wait_for A
  in_box 'head -c $(($(df --output=avail -B1 /small | tail -1) - 3000000)) /dev/zero >/small/filler' # not half an agent fits
  update "$bin/B" && fail "reported as updated"
  grep -q 'no space left on device' "$HOME/out" || fail "wrong reason"
  [[ -z $(in_box 'ls -A /small' | grep -vxE 'rmlink-agent|update-result|filler') ]] || fail "left over"
  sum_is A; wait_for A; [[ $(grep -c 'agent connected' "$HOME/bridge.log") == 2 ]] || fail "the old agent was interrupted"
  # The new agent fits, but the disk is full from then on: the trial and the swap need no space.
  in_box 'rm /small/filler'
  update "$bin/B" & local u=$!
  for _ in $(seq 300); do grep -qs 'and checked' "$HOME/out" && break; sleep 0.02; done
  in_box 'cat /dev/zero >/small/filler 2>/dev/null; [ $(df --output=avail -B1 /small | tail -1) = 0 ]' || fail "not full"
  wait $u || fail "update with a full disk"
  wait_for B; sum_is B
  docker rm -f $box >/dev/null
  pass "disk full: refused while storing, old agent undisturbed; full during the trial and the swap: updated whole"
}
t_limit() { # without docker: the write fails in the middle for another reason (a file size limit)
  setup limit 19108; power_cut
  sed -i '1i ulimit -f 3000' "$HOME/service.sh"; power_on; wait_for A
  update "$bin/B" && fail "reported as updated"
  grep -q 'could not store it' "$HOME/out" || fail "wrong reason"
  in_place A; wait_for A
  pass "write fails in the middle (file size limit; no docker here for a really full disk): refused, old agent undisturbed"
}
# The power goes just before the launcher's Nth command (mv, ln, rm, sync, sleep): every
# step of a trial and of the swap, for N = 1, 2, ... The commands are shims that kill
# the launcher and the agent. Afterwards one whole agent must run and connect.
t_step() { # agent, N
  local new=$1 n=$2 c cut= at p=19200; [[ $new == B ]] || p=19250
  SHELL_=$SH setup "step-$new-$n" $((p + n)); power_cut
  mkdir "$HOME/shims"
  for c in mv ln rm sync sleep; do
    cat >"$HOME/shims/$c" <<S
#!/bin/sh
echo $c >>$HOME/steps
[ \$(wc -l <$HOME/steps) -ne $n ] || kill -9 -\$(ps -o pgid= -p \$\$ | tr -d ' ')
exec $(type -P $c) "\$@"
S
  done
  chmod +x "$HOME"/shims/*
  cp "$bin/$new" "$dir/rmlink-agent.next" # as the agent leaves it
  : >"$HOME/steps"; : >"$dir/update-result"
  PATH=$HOME/shims:$PATH power_on
  for _ in $(seq 200); do
    kill -0 $svc 2>/dev/null || { cut=1; break; }
    grep -q '^updated\|^failed' "$dir/update-result" && { sleep 1; kill -0 $svc 2>/dev/null || cut=1; break; } # the last steps follow the result
    sleep 0.1
  done
  if [[ -z $cut ]]; then
    [[ $new == B ]] && at=B || at=A
    wait_for $at; in_place $at; echo end >"$top/end-$new-$n"; return 0
  fi
  at=$(tail -1 "$HOME/steps")
  power_on
  if [[ $new == B ]]; then wait_for A B; else wait_for A; fi
  in_place $got
  if [[ $got == B ]]; then grep -q '^updated' "$dir/update-result"; else grep -q '^failed' "$dir/update-result"; fi || [[ ! -s $dir/update-result ]] \
    || fail "$got runs, but the result says: $(cat "$dir/update-result")"
  echo "$at:$([[ $got == A ]] && echo old || echo new)" >"$top/cut-$new-$n"
}
steps_done() { # agent, last N: the cuts covered the whole trial
  [[ -e $top/end-$1-$2 ]] || { echo "FAIL steps $1: $2 cuts did not reach the end"; exit 1; }
  echo "PASS power cut before each step of a trial ($3), always one whole agent that connects: $(for i in $(seq $2); do cat "$top/cut-$1-$i" 2>/dev/null; done | tr '\n' ' ')"
}
t_random() { # power cuts at random moments of a whole update, transfer and check included
  local id=$1 i; setup "random$id" $((19300 + id)); local from=A to=B
  for i in 1 2 3 4; do
    update "$bin/$to" & local u=$!
    sleep "$((RANDOM % 5)).$((RANDOM % 10))"
    power_cut; sleep 0.2; power_on
    wait $u || true
    wait_for A B; in_place $got
    [[ $got == A ]] && to=B || to=A
    echo "$got" >>"$top/random"
  done
}

pids=()
run() { ( "$@" ) & pids+=($!); }
settle() { local j bad=0; for j in "${pids[@]}"; do wait "$j" || bad=1; done; pids=(); [[ $bad == 0 ]] || { echo "some update tests FAILED"; exit 1; }; }

if [[ $part == full ]]; then run t_full; settle; echo "update tests passed (full)"; exit; fi
if [[ $part != cuts ]]; then
run t_good
run t_refused
run t_fault crash 19102 'it stopped by itself after [0-9]* s (exit code 3)' "crashes at start"
run t_fault hang 19103 'it did not reach the PC within 8 s' "starts but never connects"
run t_fault late 19104 'it stopped by itself after [0-9]* s (exit code 4)' "connects, then dies"
run t_offline
run t_nowatch
run t_linkcut
run t_lostreply reset 19109 reset
run t_lostreply close 19110 closed
run t_brief
if docker image inspect ubuntu:24.04 >/dev/null 2>&1; then run t_full; else run t_limit; fi
settle
fi
if [[ $part != scenarios ]]; then
for n in $(seq 14); do run t_step B $n; done
settle
steps_done B 14 "good agent"
for n in $(seq 10); do run t_step crash $n; done
run t_random 1; run t_random 2; run t_random 3
settle
steps_done crash 10 "crashing agent"
echo "PASS power cut at 12 random moments of an update, always one whole agent that connects: $(tr '\n' ' ' <"$top/random")"
fi
echo "update tests passed ($part)"
