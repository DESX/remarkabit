#!/usr/bin/env bash
# Copy build/<name>/ to the tablet's AppLoad folder and make the tablet run it.
#
# Over USB: copy, restart xochitl (AppLoad then loads fresh resources; QML is
# cached per app until then), open the app through the UI with injected taps,
# and fail unless the app logs the build id just built. It first checks that
# nobody is using the pen or screen (RM_FORCE=1 skips that). RM_OPEN=0 copies only.
#
# Over the Cloudflare link (no USB): deploy and restart xochitl; the new build
# runs the next time the app is opened (there is no remote UI driving).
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
  "$RMCTL" restart
  echo "deployed $name build $id over the link and restarted xochitl; open the app to run it"
  echo "(not verified running: that needs USB)"
fi
