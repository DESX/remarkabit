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
"$root/scripts/build-agent.sh"
ssh "$host" 'mkdir -p /home/root/remarkabit && umask 077 && mkdir -p /home/root/.config/remarkabit'
scp -q "$root/build/link/rmlink-agent-armv7" "$host:/home/root/remarkabit/rmlink-agent.usb"
# The launcher that runs the agent, and tries new ones sent over the link (make update-agent).
scp -q "$root/device/agent-run.sh" "$host:/home/root/remarkabit/agent-run.sh.usb"
# The agent asks the boot breaker before any restart of xochitl.
scp -q "$root/device/remarkabit-boot.sh" "$host:/home/root/remarkabit/boot.sh.new"
ssh "$host" 'chmod 755 /home/root/remarkabit/boot.sh.new && mv /home/root/remarkabit/boot.sh.new /home/root/remarkabit/boot.sh'
# Key goes over the USB SSH session's stdin; never on a command line.
ssh "$host" 'umask 077; cat > /home/root/.config/remarkabit/link.key.tmp && mv /home/root/.config/remarkabit/link.key.tmp /home/root/.config/remarkabit/link.key' < "${keys[0]}"
ssh "$host" "umask 077; echo '{\"url\":\"$url\"}' > /home/root/.config/remarkabit/link.json
  set -e
  cd /home/root/remarkabit
  chmod 755 rmlink-agent.usb agent-run.sh.usb
  # Stops here, with the old agent still running, if the new one does not work.
  ./rmlink-agent.usb -selftest || { echo 'the new agent fails its self-test; nothing changed' >&2; exit 1; }
  systemctl stop remarkabit-link.service || true
  rm -f rmlink-agent.next rmlink-agent.trying rmlink-agent.ok update-result
  if [ -e rmlink-agent ]; then rm -f rmlink-agent.old; ln rmlink-agent rmlink-agent.old; fi
  mv agent-run.sh.usb agent-run.sh && mv rmlink-agent.usb rmlink-agent && sync"
# The unit last: it needs the launcher in place.
scp -q "$root/device/systemd/remarkabit-link.service" "$host:/etc/systemd/system/"
ssh "$host" "sync; systemctl daemon-reload && systemctl enable remarkabit-link.service >/dev/null 2>&1 && systemctl restart remarkabit-link.service
  sleep 3; systemctl is-active remarkabit-link.service; ls -l /home/root/.config/remarkabit/ /home/root/remarkabit/"
