# remarkabit

Apps for a reMarkable 2 (OS 3.29.1.0), built on this PC and deployed over USB, or from anywhere over a Cloudflare Tunnel link.

Apps are [AppLoad](https://github.com/asivery/rm-appload) apps: a QML front end packed into
`resources.rcc`, optionally with a backend binary (Go, cross-compiled for armv7). They run
inside the reMarkable UI, which handles e-ink refresh, via the xovi extension framework.
On the tablet: open the sidebar, tap AppLoad, then tap the app. To close a full-screen app, use its
Close button or drag from the top centre of the screen down to the middle.

## The apps
Open the sidebar, tap AppLoad, then tap an app. Every app has a Close button at the top right (or drag
down from the top centre of the screen). Write and draw with the pen: a hand resting on the screen
never leaves ink, and buttons ignore a resting palm while the pen is in use (a finger tap on a button
works a second after the pen lifts).

### Maze
Draw from the circle to the star. A bump erases the last stretch of the line; that stretch stays
as a faint dotted trail with a cross at the wall. Mazes are numbered: maze N of a size is always
the same maze (`apps/maze/ui/MazeGen.js`, seeded; never change its hash or generator). The clock
starts when the pen touches the circle. Finished mazes go into Records (times played, best time,
the best time's name written by hand); tap a row to see every time and play that maze again.
Records live on the tablet in `/home/root/.local/share/remarkabit/maze-records.ini` (one JSON
value); delete that file to reset them.

### Pen chat
Talk to a Claude Code session on the PC by handwriting.
1. Tap **Choose a tab** and pick one of the PC's Claude Code tabs (it is remembered next time).
2. Write in the lined pad and tap **Send**. The PC reads the handwriting and types it into that tab;
   "You: ..." at the top shows what it read. **Clear** wipes the pad.
3. The reply replaces the top block when it arrives; long replies have page buttons (◀ ▶). Pictures
   the agent makes (an SVG or PNG it writes or names) open full screen; **Back** returns to the text.
4. If the agent stops to ask permission, the question and its choices appear; tap one.
5. **Mode: Draw** sends a sketch instead of handwriting (the agent gets it as vectors and a picture,
   and can answer with a drawing).

### Diagram
Draw a diagram together with an agent.
- **Pen** draws, **Move** drags anything (the agent's boxes too; their arrows stay attached),
  **Erase** wipes what you touch, **Undo** steps back through the last changes, yours or the agent's,
  **New** (tap twice) starts an empty diagram (the old one is archived on the PC).
- Pick a tab at the top, write a note in the pad at the bottom ("add a box Done after Plan and
  connect them") and tap **Ask**. The agent sees your note and the diagram, and its changes appear
  on the board when it is done; its reply shows under the board (tap it to read all of it).

## Back to the normal reMarkable interface
- **Leave an app**: its Close button. The reMarkable's own screens are unchanged; AppLoad is only an
  extra entry in the sidebar.
- **Until the next restart, without xovi or AppLoad**: `ssh rm2 xovi/stock` (the screen goes stock at
  once; restarting the tablet brings AppLoad back).
- **For good**: `ssh rm2 systemctl disable remarkabit-xovi`, then restart the tablet. Turn it back on
  with `systemctl enable remarkabit-xovi`. Also stop the link with `systemctl disable --now remarkabit-link`.
- **Remove one app**: delete its folder in `/home/root/xovi/exthome/appload/` (e.g. `diagram`), then
  restart the tablet. Its data, if any, is in `/home/root/.local/share/remarkabit/`.
- Notebooks and settings are never touched by remarkabit. A full backup from before anything was
  installed is in `~/backups/remarkable2/20261224/`.
- After a reMarkable OS update xovi stays off by itself until it is re-checked (see below).
- **Stock from the next boot on (off switch)**: `ssh rm2 sh remarkabit/boot.sh stock` (it creates
  `/home/root/.config/remarkabit/stock`; add `xovi/stock` to go stock at once). Nothing restarts xochitl
  with xovi while it is set, not even `make restart` or the link.
- **If the UI keeps crashing**: after 2 boots in a row in which xochitl did not then run 3 minutes with
  xovi, the tablet boots stock by itself (the boot breaker). `ssh rm2 sh remarkabit/boot.sh status` says
  why it is stock; SSH over USB works either way.
- **Re-arm** (after the off switch, or once the crash is fixed): `ssh rm2 sh remarkabit/boot.sh arm`, then
  `make restart` or restart the tablet.

## Rebuilding and deploying
Everything is built on this PC; heavy builds and tests can run on build01 (`remote 'cd link && go test ./...'`).
```
make tools                  # once: Qt rcc and preview libraries into .tools/ (no sudo)
make preview APP=maze       # build/maze-preview.png; ARGS="--solve" to trace the solution
make deploy APP=maze        # build, copy, restart the UI, open the app and check its build id (USB)
make ink-test               # on-device pen/ink test with injected strokes; leaves the maze open
make shot                   # the tablet's screen to build/screen.png
make restart | make logs    # restart the reMarkable UI with xovi, or follow its log
RM_VIA=link make deploy     # force the Cloudflare link
make update-agent           # new link agent on the tablet, over the link (see "Updating the link agent")
make rotate-key             # new shared key, pushed over the link
```

Every build gets an id (`build/<app>/build-id`); the app logs `[remarkabit] build <app> <id>` and shows
it small in a corner while `debug` is on. AppLoad caches an app's QML until xochitl restarts (or
until all apps are closed and Reload is tapped), so deploy restarts xochitl. It first checks that the
pen is not moving and the touchscreen is not touched (`RM_FORCE=1` skips that), and never lets xochitl
start a fourth time within 10 minutes, whatever caused the earlier starts: systemd allows 4 starts in
10 minutes, and the next failure runs `remarkable-fail`, which reboots the tablet (and right after an OS
update would fall back to the other partition). Every path enforces this: over USB `tools/rmdrive.py`
waits for the budget; over the link the tablet's agent refuses the restart ("restart budget: 3 starts of
xochitl in 10 min, try at HH:MM UTC", or "busy: the pen was used 20 s ago" if the pen or screen was used in
the last minute), and the app is then deployed but runs after a later `make restart`. Neither restarts
xochitl with xovi while the boot breaker holds the tablet stock.

Notes for apps: the pen reaches AppLoad apps as mouse events, and a hand on the screen arrives as touch
points plus mouse moves that look like the pen's; use `lib/ink` (PenInput, InkLayer, TapArea, documented
in `lib/ink/README.md`), which tells them apart. AppLoad 0.6 swaps `DisplayMethodArea.Content` and `.UI`.

Before deploying, `make preview APP=<app>` renders the app headless and fails on QML warnings;
`cd link && go test ./... && bash test-local.sh && bash test-update.sh` tests the bridge, the agent and its
self-update (on build01 the last one also fills a real disk, in a container); `tools/py tools/rmdrive.py
palm-test` checks pen and palm on the tablet (pen chat open); `python3 tools/soak.py 30` runs pen chat
and Diagram for 30 minutes against a local bridge (memory, polling cost; writes `build/soak.json`).
The bridge and tablet agent are rebuilt and restarted with `make link-install` (also re-provisions
the tablet over USB; xochitl is not restarted). The agent alone: `make update-agent`, from anywhere.
`rmctl status` shows the running agent's version and the build id of every app on the tablet.

## Layout
- `apps/<name>/`: `manifest.json`, `icon.png`, `ui/*.qml`, optional `backend/` (Go module).
- `scripts/`: `build-app.sh`, `deploy.sh`, `rm-host.sh` (USB first, then the link), `rm-reinstall.sh`, `link-provision.sh`.
- `lib/ink/`: shared pen input and low-latency ink for every app (packed into each app as `import "ink"`).
- `tools/preview.py`: headless preview at AppLoad's app size (1620x2160), fails on QML warnings; `--solve`, `--bump`, `--free` drive the maze
  (see its docstring for `--fail-at`, `--sign`, `--records`, `--data` and the other maze v3 options).
- `tools/rmprobe/` (runs on the tablet) and `tools/rmdrive.py`: injected pen and touch, screen capture from
  xochitl's frame buffer, opening apps, `make ink-test`.
- `device/systemd/`: units installed on the tablet. `host/systemd/`: the mini-PC's bridge and tunnel user services.
- `link/`: the Cloudflare link (Go): `rmlink-bridge` (PC), `rmlink-agent` (tablet), `rmctl` (CLI).

## Pen chat: how it works
`apps/chat`: write on the tablet, tap Send; the PC reads the handwriting (`claude -p` with the image,
using this PC's Claude Code login), types the text into the chosen Claude Code tmux tab, and shows that
session's reply at the top of the screen. The QML calls the link agent on `http://127.0.0.1:8896`
(`chat.tabs`, `chat.send`, `chat.reply`, `chat.image`, `chat.answer`, loopback only), which forwards them over the encrypted link to
the bridge (`link/cmd/rmlink-bridge/chat.go`, `link/internal/tabs`). Only existing Claude tabs can be
written to. Handwriting images are kept in `~/.cache/remarkabit/chat/`.

- **Long replies** show a page at a time (◀ ▶). The tab chosen last is chosen again if it is still
  open under the same name (`~/.local/share/remarkabit/chat.ini` on the tablet).
- **Pictures in replies**: image files the agent wrote or edited during the turn, or named in its
  reply (Markdown image or a path), are converted on the PC to greyscale PNG and shown full screen.
  The tablet asks for them by id only (`chat.image`); only regular image files of at most 25 MB under
  the home directory or `/tmp`, outside hidden directories, qualify (`link/cmd/rmlink-bridge/images.go`).
- **Mode: Draw** sends the strokes as a drawing instead of handwriting: saved as JSON points, SVG and
  PNG in `~/.cache/remarkabit/chat/drawings/`, and the agent is told where (the groundwork for drawing
  diagrams together, `diagram.go`). It can answer with an SVG or PNG, which shows as a picture.
- **Questions**: when the tab stops on a numbered menu (a permission prompt), pen chat shows the
  whole question (in pages if long) and its choices; tapping one answers it (`chat.answer`). The
  question has an id over its full text, every choice and the lines above the menu; the answer must
  carry it, goes in as the number key only (never Enter), and is refused if the tab asks anything
  else, if the question's top is off the PC's screen, or if that id was answered already.
- **Typing into a tab** fails closed: only a pane verified to run Claude Code (its session file's
  process, started when the file says, inside that pane), idle at an empty prompt with no menu; not
  text starting with `/`, `!` or `#`; Enter only if the screen, read again, shows exactly the text.
  A busy agent is refused ("send when it is done").
- **Nothing lost or sent twice**: every send carries a request id, so tapping Send again after "Not
  confirmed" never types it twice; strokes written while a send is read stay; the pad and a pending
  reply are kept on the tablet and resume when the app is opened again. Polling retries with
  backoff and stops after 30 minutes with a **Check again** button.

## Diagram: how it works
`apps/diagram`: one diagram that the person and a Claude Code agent edit together, all vectors
(format: `docs/diagram-format.md`). The bridge keeps it at `~/.cache/remarkabit/diagrams/current.json`;
the agent edits that file, the tablet follows it with a long poll (`diagram.get`) and sends its own
changes as operations (`diagram.edit`: add, move, delete). On the tablet: **Pen** draws (a stroke
becomes an item once the pen rests a second, after palm rejection has had its say), **Move** drags any
item, the agent's too, **Undo** steps back through the last changes, whoever made them (the bridge keeps
50 versions), **New** (tap twice) archives the diagram and starts afresh. Lines can be connectors
(`from`/`to` an item), which stay attached when that item moves. Write a note in the pad and tap
**Ask**: it is read like pen chat's handwriting and sent to the chosen tab together with the diagram
itself as compact JSON (`diagram.ask`). The agent answers with a fenced `diagram` block, which the
bridge applies when the turn is done, so the agent touches no files and asks no permission.

## What is installed on the tablet
- Vellum package manager (`/home/root/.vellum`) with xovi 0.3.3, AppLoad 0.6.0,
  qt-resource-rebuilder 19.0.1.
- `remarkabit-xovi.service`: runs the boot breaker `/home/root/remarkabit/boot.sh` (`device/remarkabit-boot.sh`)
  at boot, which runs `xovi/start` only on OS 3.29.1.0, without the off switch, and unless 2 boots in a row
  failed (its count is `/home/root/.local/state/remarkabit/boot-failures`; reset once xochitl has run
  3 minutes with xovi). Tested off the device with `device/test-boot.sh`.
- `remarkabit-link.service`: the link agent (`/home/root/remarkabit/rmlink-agent`, key and URL in
  `/home/root/.config/remarkabit/`), started by `/home/root/remarkabit/agent-run.sh`
  (`device/agent-run.sh`), which also tries new agents. It reads the pen and touchscreen (`/dev/input/event1`, `event2`;
  read only) to know when the tablet is in use, and installs app bundles atomically (old or new app,
  even across a power cut).
- This PC's SSH key in `/home/root/.ssh/authorized_keys`.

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
- Commands are a fixed set: ping, status, deploy (safe tar extraction), restart, logs, set_key, update_agent.
  There is no remote shell.
  The tablet can call the bridge only with `app.chat.*` (pen chat) and `app.diagram.*` (Diagram).
- Rotation: `make rotate-key` makes a new key, sends it over the encrypted link, waits for the tablet to
  reconnect with it, then deletes the old key. No USB needed. `scripts/link-provision.sh` (USB) re-pushes the key and agent.
- Lost tablet: `rmctl revoke` stops accepting every key at once and closes the connection, online or
  not (the keys move to `keys/revoked/`). Pair again over USB: `rmctl keygen`, `scripts/link-provision.sh`.
- Services on the PC: `systemctl --user status remarkabit-bridge remarkabit-cloudflared`.

### Updating the link agent
`make update-agent` builds the agent, sends it over the link and waits for the outcome (two to three minutes if
all is well). The pen stream pauses for some seconds, so it is refused while the pen or screen is in use
(`RM_FORCE=1` skips that check).
- **Checked before anything changes**: size, SHA-256, a program for the tablet's processor, and a self-test
  run that reads the config and must report a version and that it can be updated in turn.
- **On trial**: the launcher `agent-run.sh` then runs it beside the installed one, which stays in place. It is kept only
  once the PC has answered it over the link, its local app API is up and it has run 2 minutes; then it
  replaces the old agent with one rename, and the old one stays as `rmlink-agent.old`.
- **Back to the old one by itself**: if the new agent stops, hangs or has not reached the PC within 5 minutes
  (counted while the tablet is awake), or if the power goes or the service restarts during the trial. The
  reason is in `rmctl status` (`agent_update`, `last`). It does not matter whether `rmctl` is still running.
- **Also after the trial**: an agent that ends by itself within 10 minutes of its start, 3 times in a row, is
  replaced by `rmlink-agent.old`.
- **The reply gets lost** (the link breaks during the check): the tablet tries the new agent all the same, and
  `rmctl` keeps asking until it knows which agent runs.
- What it cannot catch: an agent that passes the trial and later misbehaves without ending. Send the previous version again, or
  over USB: `ssh rm2 'cd remarkabit && cp rmlink-agent.old a && mv a rmlink-agent && systemctl restart remarkabit-link'`.
- The launcher and the systemd unit are never changed over the link, only over USB (`scripts/link-provision.sh`).

**Once, over USB**: agents from before this feature cannot update themselves. Connect the tablet by USB, wake it, and in
the merged checkout run `make link-install`. It should end with `active`. Then `~/.local/opt/remarkabit/rmctl status` must show
`"ready": true` under `agent_update`. From then on `make update-agent` works from anywhere.

## After a reMarkable OS update
The update replaces the root filesystem, which removes the systemd units; `/home` is kept.
Check that xovi, AppLoad and qt-resource-rebuilder support the new version, run
`ssh rm2 xovi/rebuild_hashtable`, update `TESTED_OS` in `device/remarkabit-boot.sh`,
then `make reinstall` (USB).

## Backup
A verified full backup from before any change is in `~/backups/remarkable2/20261224/` (see its README).
