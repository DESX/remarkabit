#!/usr/bin/env bash
# Re-apply remarkabit's system changes on the tablet, e.g. after a reMarkable OS update
# (which replaces the root filesystem; everything under /home survives).
#   scripts/rm-reinstall.sh            # over USB (host rm2)
set -euo pipefail
host=${RM_HOST:-rm2}
root=$(cd "$(dirname "$0")/.." && pwd)
scp -q "$root"/device/systemd/* "$host:/etc/systemd/system/"
ssh "$host" 'export PATH=/home/root/.vellum/bin:$PATH
  vellum reenable || true
  systemctl daemon-reload
  systemctl enable remarkabit-xovi.service
  systemctl enable --now remarkabit-link.service
  systemctl is-active remarkabit-link.service
  /home/root/xovi/start >/dev/null 2>&1 && echo "xovi started"'
