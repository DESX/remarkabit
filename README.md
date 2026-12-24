# remarkabit

Apps for a reMarkable 2 (OS 3.29.1.0), built on this PC and deployed over USB, or from anywhere over a Cloudflare Tunnel link.

Apps are [AppLoad](https://github.com/asivery/rm-appload) apps: a QML front end packed into
`resources.rcc`, optionally with a backend binary (Go, cross-compiled for armv7). They run
inside the reMarkable UI, which handles e-ink refresh, via the xovi extension framework.
On the tablet: open the sidebar, tap AppLoad, then tap the app. To close a full-screen app, use its
Close button or drag from the top centre of the screen down to the middle.

## Layout
- `apps/<name>/`: `manifest.json`, `icon.png`, `ui/*.qml`, optional `backend/` (Go module).
- `scripts/`: `build-app.sh`, `deploy.sh`, `rm-host.sh` (USB first, then the link), `rm-reinstall.sh`, `link-provision.sh`.
- `tools/preview.py`: headless preview at 1404x1872, fails on QML warnings, `--solve` traces the maze
  (see its docstring for `--fail-at`, `--sign`, `--records`, `--data` and the other maze v3 options).
- `device/systemd/`: units installed on the tablet. `host/systemd/`: the mini-PC's bridge and tunnel user services.
- `link/`: the Cloudflare link (Go): `rmlink-bridge` (PC), `rmlink-agent` (tablet), `rmctl` (CLI).

## Maze
Draw from the circle to the star. A bump erases the last stretch of the line; that stretch stays
as a faint dotted trail with a cross at the wall. Mazes are numbered: maze N of a size is always
the same maze (`apps/maze/ui/MazeGen.js`, seeded; never change its hash or generator). The clock
starts when the pen touches the circle. Finished mazes go into Records (times played, best time,
the best time's name written by hand); tap a row to see every time and play that maze again.
Records live on the tablet in `/home/root/.local/share/remarkabit/maze-records.ini` (one JSON
value); delete that file to reset them.

## Commands
```
make tools                  # once: Qt rcc and preview libraries into .tools/ (no sudo)
make preview APP=maze       # build/maze-preview.png; ARGS="--solve" to trace the solution
make deploy APP=maze        # build and copy to the tablet, then tap AppLoad's refresh button
make restart | make logs    # restart the reMarkable UI with xovi, or follow its log
RM_VIA=link make deploy     # force the Cloudflare link
make rotate-key             # new shared key, pushed over the link
```

## What is installed on the tablet
- Vellum package manager (`/home/root/.vellum`) with xovi 0.3.3, AppLoad 0.6.0,
  qt-resource-rebuilder 19.0.1.
- `remarkabit-xovi.service`: runs `xovi/start` at boot, only on OS 3.29.1.0.
- `remarkabit-link.service`: the link agent (`/home/root/remarkabit/rmlink-agent`, key and URL in
  `/home/root/.config/remarkabit/`).
- This PC's SSH key in `/home/root/.ssh/authorized_keys`.

`xovi/stock` returns the UI to stock until the next boot. Disable `remarkabit-xovi.service` to keep it stock.

## Remote link (Cloudflare Tunnel)
The tablet's agent dials `wss://rmlink.ldlas.net/ws`. Cloudflare tunnel `remarkabit`
(`~/.config/remarkabit/cloudflared.yml`, separate from the ldlas/yak tunnels) forwards only that
path to `rmlink-bridge` on 127.0.0.1:8895. Both ends dial out, so no router ports are open.
- Auth: a 256-bit shared key (`~/.config/remarkabit/keys/<id>.key` on the PC, `link.key` on the tablet).
  The `Authorization` header carries a token derived from the key, never the key itself; the bridge
  compares it in constant time and answers 401 otherwise.
- Payloads: always AES-256-GCM with a per-connection session key derived from the shared key and both
  sides' nonces, and per-direction sequence numbers. Cloudflare terminates TLS, but cannot read, forge,
  reorder or replay messages. A valid header alone cannot take over the connection: the client must
  send a sealed hello first.
- Commands are a fixed set: ping, status, deploy (safe tar extraction), restart, logs, set_key. There is no remote shell.
- Rotation: `make rotate-key` makes a new key, sends it over the encrypted link, waits for the tablet to
  reconnect with it, then deletes the old key. No USB needed. `scripts/link-provision.sh` (USB) re-pushes the key and agent.
- Services on the PC: `systemctl --user status remarkabit-bridge remarkabit-cloudflared`.

## After a reMarkable OS update
The update replaces the root filesystem, which removes the systemd units; `/home` is kept.
Check that xovi, AppLoad and qt-resource-rebuilder support the new version, run
`ssh rm2 xovi/rebuild_hashtable`, update the version in `device/systemd/remarkabit-xovi.service`,
then `make reinstall` (USB).

## Backup
A verified full backup from before any change is in `~/backups/remarkable2/20261224/` (see its README).
