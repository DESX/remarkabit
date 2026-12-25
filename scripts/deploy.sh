#!/usr/bin/env bash
# Copy build/<name>/ to the tablet's AppLoad folder and make the tablet run it.
#
# Over USB: copy, restart xochitl (AppLoad then loads fresh resources; QML is
# cached per app until then), open the app through the UI with injected taps,
# and fail unless the app logs the build id just built. It first checks that
# nobody is using the pen or screen (RM_FORCE=1 skips that). RM_OPEN=0 copies only.
#
# Over the Cloudflare link (no USB): deploy and restart xochitl; the new build
# runs the next time the app is opened (there is no remote UI driving). The
# agent refuses the restart while the pen or screen was used in the last minute,
# xochitl has started 3 times in 10 minutes, or xovi is held off (boot breaker);
# the app is then deployed but the old build runs until a later `make restart`.
set -euo pipefail
name=${1:?usage: deploy.sh <app>}
root=$(cd "$(dirname "$0")/.." && pwd)
source "$root/scripts/rm-host.sh"
id=$(cat "$root/build/$name/build-id")
if [[ $RM_VIA == usb ]]; then
  dest=/home/root/xovi/exthome/appload/$name
  ssh rm2 "mkdir -p $dest"
  rsync -rlt --delete -e ssh "$root/build/$name/" "rm2:$dest/"
  echo "copied $name build $id over USB"
  if [[ ${RM_OPEN:-1} == 1 ]]; then
    "$root/tools/py" "$root/tools/rmdrive.py" open "$name" "$id"
  else
    echo "not reloaded (RM_OPEN=0): restart xochitl or close all apps and tap AppLoad's Reload"
  fi
else
  "$RMCTL" deploy "$root/build/$name" "$name"
  if ! "$RMCTL" restart; then
    echo "deployed $name build $id over the link, but xochitl was not restarted (reason above);" >&2
    echo "the old build runs until xochitl restarts: make restart" >&2
    exit 1
  fi
  echo "deployed $name build $id over the link and restarted xochitl; open the app to run it"
  echo "(not verified running: that needs USB)"
fi
