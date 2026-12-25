#!/usr/bin/env bash
# Install (or update) the link agent on the tablet over USB, and push the
# current shared key. Run again any time; it is idempotent.
#   scripts/link-provision.sh
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
host=${RM_USB_HOST:-rm2}
url=${RMLINK_URL:-wss://rmlink.ldlas.net/ws}
keys=(~/.config/remarkabit/keys/*.key)
[[ -f ${keys[0]} && ${#keys[@]} -eq 1 ]] || { echo "need exactly one key in ~/.config/remarkabit/keys (rmctl keygen)" >&2; exit 1; }
(cd "$root/link" && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags='-s -w' -o "$root/build/link/rmlink-agent-armv7" ./cmd/rmlink-agent)
ssh "$host" 'mkdir -p /home/root/remarkabit && umask 077 && mkdir -p /home/root/.config/remarkabit'
scp -q "$root/build/link/rmlink-agent-armv7" "$host:/home/root/remarkabit/rmlink-agent.new"
scp -q "$root/device/systemd/remarkabit-link.service" "$host:/etc/systemd/system/"
# The agent asks the boot breaker before any restart of xochitl.
scp -q "$root/device/remarkabit-boot.sh" "$host:/home/root/remarkabit/boot.sh.new"
ssh "$host" 'chmod 755 /home/root/remarkabit/boot.sh.new && mv /home/root/remarkabit/boot.sh.new /home/root/remarkabit/boot.sh'
# Key goes over the USB SSH session's stdin; never on a command line.
ssh "$host" 'umask 077; cat > /home/root/.config/remarkabit/link.key.tmp && mv /home/root/.config/remarkabit/link.key.tmp /home/root/.config/remarkabit/link.key' < "${keys[0]}"
ssh "$host" "umask 077; echo '{\"url\":\"$url\"}' > /home/root/.config/remarkabit/link.json
  chmod 755 /home/root/remarkabit/rmlink-agent.new && mv /home/root/remarkabit/rmlink-agent.new /home/root/remarkabit/rmlink-agent
  systemctl daemon-reload && systemctl enable remarkabit-link.service >/dev/null 2>&1 && systemctl restart remarkabit-link.service
  sleep 3; systemctl is-active remarkabit-link.service; ls -l /home/root/.config/remarkabit/"
