#!/usr/bin/env bash
# Re-apply remarkabit's system changes on the tablet, e.g. after a reMarkable OS update
# (which replaces the root filesystem; everything under /home survives).
#   scripts/rm-reinstall.sh            # over USB (host rm2)
set -euo pipefail
host=${RM_HOST:-rm2}
root=$(cd "$(dirname "$0")/.." && pwd)
# The boot breaker and the agent's launcher first (on /home, which survives updates), then the units that use them.
ssh "$host" 'mkdir -p /home/root/remarkabit'
scp -q "$root/device/remarkabit-boot.sh" "$host:/home/root/remarkabit/boot.sh.new"
ssh "$host" 'chmod 755 /home/root/remarkabit/boot.sh.new && mv /home/root/remarkabit/boot.sh.new /home/root/remarkabit/boot.sh && sync'
scp -q "$root/device/agent-run.sh" "$host:/home/root/remarkabit/agent-run.sh.usb"
ssh "$host" 'chmod 755 /home/root/remarkabit/agent-run.sh.usb && mv /home/root/remarkabit/agent-run.sh.usb /home/root/remarkabit/agent-run.sh && sync'
scp -q "$root"/device/systemd/* "$host:/etc/systemd/system/"
ssh "$host" 'export PATH=/home/root/.vellum/bin:$PATH
  vellum reenable || true
  systemctl daemon-reload
  systemctl enable remarkabit-xovi.service
  systemctl enable --now remarkabit-link.service
  systemctl is-active remarkabit-link.service
  sh /home/root/remarkabit/boot.sh status || true'
# Start xovi now through the same checks as make restart (breaker, pen idle, restart budget).
"$root/tools/py" "$root/tools/rmdrive.py" restart || echo "xovi not started now (see above); it starts at the next boot if armed"
