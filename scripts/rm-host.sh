# Sourced. Sets RM_VIA=usb if the tablet answers over USB SSH (host rm2),
# else RM_VIA=link (Cloudflare link through rmlink-bridge; works anywhere).
RMCTL=${RMCTL:-$HOME/.local/opt/remarkabit/rmctl}
if [[ -z ${RM_VIA:-} ]]; then
  if ssh -o ConnectTimeout=3 -o BatchMode=yes rm2 true 2>/dev/null; then RM_VIA=usb
  elif "$RMCTL" status 2>/dev/null | grep -q '"connected": true'; then RM_VIA=link
  else echo "tablet not reachable over USB or the Cloudflare link (rmctl status)" >&2; exit 1; fi
fi
export RM_VIA RMCTL
