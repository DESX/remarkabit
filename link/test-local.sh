#!/usr/bin/env bash
# End-to-end test of bridge + agent + rmctl on this machine, no tablet or
# Cloudflare involved. Uses a throwaway HOME; touches nothing else.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
export GOMODCACHE=$(go env GOMODCACHE) GOCACHE=$(go env GOCACHE)   # keep Go caches out of the throwaway HOME
bin=$(mktemp -d); export HOME=$(mktemp -d); apps=$HOME/apps; port=18895
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$HOME" "$bin"' EXIT
(cd "$here" && go build -o "$bin/" ./cmd/rmlink-bridge ./cmd/rmctl ./cmd/rmlink-agent)
pass() { echo "PASS $*"; }
fail() { echo "FAIL $*"; exit 1; }

"$bin/rmctl" keygen >/dev/null
"$bin/rmlink-bridge" -listen 127.0.0.1:$port >"$HOME/bridge.log" 2>&1 &
sleep 0.5
mkdir -p "$HOME/agent" "$apps"
cp "$HOME"/.config/remarkabit/keys/*.key "$HOME/agent/link.key"
echo "{\"url\":\"ws://127.0.0.1:$port/ws\"}" > "$HOME/agent/link.json"
"$bin/rmlink-agent" -config "$HOME/agent" -apps "$apps" -app-api 127.0.0.1:18896 >"$HOME/agent.log" 2>&1 &
for i in $(seq 50); do "$bin/rmctl" status | grep -q '"connected": true' && break; sleep 0.1; done
"$bin/rmctl" status | grep -q '"connected": true' && pass "agent connects and authenticates" || fail "agent did not connect"

"$bin/rmctl" ping | grep -q "pong" && pass "ping round trip" || fail ping

# App API (pen chat): tablet app -> agent (HTTP on loopback) -> link -> bridge. Read-only
# against this PC's tmux; never types into a real tab.
api=http://127.0.0.1:18896
r=$(curl -s -X POST -d '{}' $api/chat.tabs)
echo "$r" | python3 -c 'import json,sys; r=json.load(sys.stdin); assert r["ok"] and isinstance(r["data"]["tabs"], list)' \
  && pass "app API: chat.tabs through the link ($(echo "$r" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["data"]["tabs"]))') Claude tabs)" || fail "chat.tabs: $r"
r=$(curl -s -X POST -d '{"target":"nosuch:99","text":"hi"}' $api/chat.send)
echo "$r" | grep -q '"ok":false' && echo "$r" | grep -q 'no Claude tab' && pass "app API: unknown tab refused" || fail "chat.send bad target: $r"
r=$(curl -s -X POST -d '{"id":"../../etc/passwd"}' $api/chat.image)
echo "$r" | grep -q '"ok":false' && echo "$r" | grep -q 'no picture' && pass "app API: a picture id never handed out is refused" || fail "chat.image bad id: $r"
r=$(curl -s -X POST -d '{"target":"nosuch:99","mode":"draw","strokes":[[1,2,3,4]]}' $api/chat.send)
echo "$r" | grep -q 'no Claude tab' && pass "app API: a drawing to an unknown tab is refused" || fail "chat.send draw bad target: $r"
r=$(curl -s -X POST -d '{"rev":"","wait":0}' $api/diagram.get)
echo "$r" | python3 -c 'import json,sys; r=json.load(sys.stdin); assert r["ok"] and r["data"]["doc"]["v"]==1 and r["data"]["error"]=="" and r["data"]["rev"]' \
  && pass "app API: diagram.get returns a v1 diagram" || fail "diagram.get: $r"
r1=$(curl -s -X POST -d '{"ops":[{"op":"add","item":{"id":"u1","by":"user","kind":"rect","x":1,"y":2,"w":30,"h":40,"note":"kept"}}]}' $api/diagram.edit)
r2=$(curl -s -X POST -d '{"ops":[{"op":"delete","id":"u1"}]}' $api/diagram.edit)
python3 -c '
import json,sys; a,b=json.loads(sys.argv[1]),json.loads(sys.argv[2])
assert a["ok"] and b["ok"], (a,b)
it=a["data"]["doc"]["items"]; assert [i["id"] for i in it]==["u1"] and it[0]["note"]=="kept", it
assert b["data"]["doc"]["items"]==[] and a["data"]["rev"]!=b["data"]["rev"]' "$r1" "$r2" \
  && pass "app API: diagram.edit add then delete round-trips" || fail "diagram.edit: $r1 $r2"
r3=$(curl -s -X POST -d '{}' $api/diagram.undo)
python3 -c '
import json,sys; a,u=json.loads(sys.argv[1]),json.loads(sys.argv[2])
assert u["ok"], u
assert u["data"]["rev"]==a["data"]["rev"] and [i["id"] for i in u["data"]["doc"]["items"]]==["u1"], (a,u)' "$r1" "$r3" \
  && pass "app API: diagram.undo after an edit restores the previous rev" || fail "diagram.undo: $r1 $r3"
# The review sheet: a review in the bridge's folder, a decision by pen, a line per finding.
data=$HOME/.local/share/remarkabit; mkdir -p "$data/reviews"
printf '# Garden robot\n\n1. It waters the cat.\n2. The timer drifts.\n' > "$data/reviews/garden.md"
id=$(curl -s -X POST -d '{}' $api/review.list | python3 -c 'import json,sys; r=json.load(sys.stdin)["data"]["reviews"]; assert len(r)==1 and r[0]["findings"]==2; print(r[0]["id"])')
curl -s -X POST -d "{\"id\":\"$id\"}" $api/review.get | python3 -c 'import json,sys; f=json.load(sys.stdin)["data"]["findings"]; assert [x["text"] for x in f]==["It waters the cat.","The timer drifts."], f' \
  && pass "app API: review.list and review.get" || fail "review.get"
r=$(curl -s -X POST -d '{"strokes":[[100,100,115,120,130,140,150,112,170,85,190,58,210,30]]}' $api/review.read)
echo "$r" | grep -q '"mark":"tick"' && pass "app API: review.read knows a tick by its shape" || fail "review.read: $r"
r=$(curl -s -X POST -d "{\"id\":\"$id\",\"rid\":\"t1\",\"decisions\":[{\"index\":1,\"decision\":\"do\",\"mark\":\"tick\",\"by\":\"shape\"}]}" $api/review.send)
python3 -c '
import json,sys; ls=[json.loads(l) for l in open(sys.argv[1])]
assert [(l["index"],l["decision"]) for l in ls]==[(1,"do"),(2,"none")] and ls[0]["title"]=="It waters the cat.", ls' "$data/decisions/garden.jsonl" \
  && pass "app API: review.send writes one line per finding" || fail "review.send: $r"
code=$(curl -s -o /dev/null -w '%{http_code}' -X POST -d '{}' $api/deploy)
[[ $code == 404 ]] && pass "app API: only allowlisted calls allowed" || fail "app API allowed deploy ($code)"

code=$(curl -s -o /dev/null -w '%{http_code}' -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' http://127.0.0.1:$port/ws)
[[ $code == 401 ]] && pass "no credentials -> 401" || fail "no credentials -> $code"
code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $(printf '0%.0s' {1..64})" -H "X-Rmlink-Nonce: $(printf 'a%.0s' {1..64})" -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' http://127.0.0.1:$port/ws)
[[ $code == 401 ]] && pass "wrong token -> 401" || fail "wrong token -> $code"
"$bin/rmctl" status | grep -q '"connected": true' && pass "real agent still connected after bad attempts" || fail "agent displaced"

mkdir -p "$HOME/app/ui"; echo '{"id":"t","name":"T","entry":"/ui/main.qml"}' > "$HOME/app/manifest.json"; echo 'x' > "$HOME/app/ui/main.qml"
"$bin/rmctl" deploy "$HOME/app" testapp >/dev/null
[[ -f $apps/testapp/ui/main.qml && -f $apps/testapp/manifest.json ]] && pass "deploy writes the bundle" || fail deploy
echo y > "$HOME/app/ui/main.qml"; "$bin/rmctl" deploy "$HOME/app" testapp >/dev/null
[[ $(cat "$apps/testapp/ui/main.qml") == y && -z $(ls -A "$apps" | grep '^\.') ]] && pass "redeploy replaces it, no leftovers" || fail redeploy
if "$bin/rmctl" deploy "$HOME/app" ../evil 2>/dev/null; then fail "accepted bad app name"; else pass "bad app name refused"; fi

old_token=$(python3 -c "
import hmac,hashlib,sys; k=bytes.fromhex(open(sys.argv[1]).read().strip())
print(hmac.new(k,b'remarkabit/v1/auth',hashlib.sha256).hexdigest())" "$HOME/agent/link.key")
old_id=$(ls "$HOME"/.config/remarkabit/keys/ | sed 's/.key//')
out=$("$bin/rmctl" rotate)
new_id=$(echo "$out" | python3 -c 'import json,sys; print(json.load(sys.stdin)["new_key"])')
[[ $new_id != "$old_id" && $(ls "$HOME"/.config/remarkabit/keys/) == "$new_id.key" ]] && pass "rotate: new key $new_id, old $old_id deleted" || fail "rotate: $out"
"$bin/rmctl" status | grep -q "\"key\": \"$new_id\"" && pass "agent reconnected with the new key" || fail "agent not on new key"
"$bin/rmctl" ping | grep -q pong && pass "ping after rotate" || fail "ping after rotate"
code=$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $old_token" -H "X-Rmlink-Nonce: $(printf 'a%.0s' {1..64})" -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' http://127.0.0.1:$port/ws)
[[ $code == 401 ]] && pass "old token rejected after rotation" || fail "old token -> $code"

# A connection with a valid token but no valid sealed hello must not displace the agent.
python3 - "$port" "$("$bin/rmctl" status >/dev/null; python3 -c "
import hmac,hashlib,sys; k=bytes.fromhex(open(sys.argv[1]).read().strip())
print(hmac.new(k,b'remarkabit/v1/auth',hashlib.sha256).hexdigest())" "$HOME/agent/link.key")" <<'EOF'
import base64, os, socket, sys, time
port, tok = int(sys.argv[1]), sys.argv[2]
s = socket.create_connection(("127.0.0.1", port))
key = base64.b64encode(os.urandom(16)).decode()
s.sendall((f"GET /ws HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
           f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\nAuthorization: Bearer {tok}\r\n"
           f"X-Rmlink-Nonce: {'ab'*32}\r\n\r\n").encode())
time.sleep(0.3); s.recv(4096)
# send a masked binary frame of garbage
payload = os.urandom(40); mask = os.urandom(4)
s.sendall(bytes([0x82, 0x80 | len(payload)]) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(payload)))
time.sleep(0.5); s.close()
EOF
"$bin/rmctl" status | grep -q '"connected": true' && "$bin/rmctl" ping | grep -q pong && pass "token-only impostor (no key) cannot take over" || fail "impostor displaced agent"
"$bin/rmctl" revoke >/dev/null && pass "revoke"
sleep 1.5
"$bin/rmctl" status | grep -q '"connected": false' && pass "revoked tablet is cut off at once" || fail "still connected after revoke"
sleep 3
"$bin/rmctl" status | grep -q '"connected": false' && pass "revoked tablet cannot reconnect" || fail "reconnected after revoke"
echo "all local link tests passed"
