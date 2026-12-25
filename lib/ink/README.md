# lib/ink: pen ink that a palm cannot break

Shared by every remarkabit app (maze, pen chat, diagrams). `scripts/build-app.sh`
packs it into each app as `ui/ink/`, so an app's QML does `import "ink"`.

## Using it

```qml
import "ink"

InkLayer { id: ink; anchors.fill: pad; thickness: 5 }
PenInput {
    anchors.fill: pad
    onDown: (x, y) => ink.begin(x, y)
    onMove: (x, y) => ink.add(x, y)
    onUp: ink.end()
}
// Buttons: TapArea instead of MouseArea.
Rectangle { TapArea { anchors.fill: parent; onTapped: doIt() } }
```

Put the InkLayer and the PenInput over the same area, with the same coordinates.
The PenInput can be anywhere above the InkLayer; it delivers each sample in
the InkLayer's terms only if both have the same geometry.

### PenInput (MouseArea)

| | |
|---|---|
| `down(x, y)`, `move(x, y)`, `up()` | pen samples only; never a finger or palm |
| `retracted(samples, points)` | kept for old apps; never emitted (nothing is retracted any more) |
| `penIsDown`, `penNear` | pen down; pen down, hovering or used in the last `nearMs` |
| `streaming` | strokes come from the digitizer stream (true on the tablet) |
| `inPalmRegion(x, y)` | is this point under (or by) a touch contact right now (TapArea, mouse fallback) |
| `moves`, `rejected` | counts for the current stroke (`rejected` only in the mouse fallback) |
| `debug` | log every pen down and up with sample counts to the journal (`[remarkabit] pen ...`) |
| `acceptTouch` | desktop preview: every mouse event is the pen |
| tuning | `regionPad` 36, `minContact` 24, `lingerMs` 300, `keepPx` 80, `joinPx` 200, `liftMs` 120, `nearMs` 1500 |

### InkLayer (Item)

| | |
|---|---|
| `begin(x, y)`, `add(x, y)`, `end()` | build strokes; `add` skips points closer than `minStep` |
| `rollback(dist)` | erase the last `dist` px of the current stroke (maze wall bumps) |
| `retract(ids)` | remove the points made by these pen samples, rejoin the line (called by PenInput through PenState); a stroke whose points were all palm is dropped (no dot left), unless `keepFirstPoint` |
| `strokes()`, `strokeIds()` | every stroke as `[x0, y0, x1, y1, ...]`; their ids, in the same order |
| `removeStrokes(ids, quiet)` | remove only these strokes (e.g. the ones just sent), keep ink written since |
| `addStrokes(list)` | draw saved strokes back (a draft); they cannot be retracted |
| `clear()`, `cleanRefresh()` | erase all; refresh in the clean waveform for `cleanRefreshMs` |
| `count`, `length`, `endPoint`, `hasStroke`, `strokeCount`, `retracted` | state |
| `thickness`, `color`, `minStep`, `fast` | look; `fast` uses the pen waveform |
| `keepFirstPoint` | never drop a stroke's first point (the maze's path, which starts at the circle) |

Drawing cost: `items` (what is in the scene), `bake` (true: finished strokes
become pictures), `bakeAfterMs` 400, `bakeBacklog` 600, `bakeMaxPixels`,
`bakeTotalPixels`. See "Latency" below.

### TapArea (MouseArea)

`tapped()` fires for a pen tap always, and for a finger tap only when no
PenInput in the app has the pen near. A palm on a button while writing does
nothing.

### PenState.js

Per-app registry the three share: `pens`, `inks`, `near()`, `touchEcho(item, x, y)`,
`retract(ids)`, and `sampleId` (the pen sample being delivered, which InkLayer
tags its points with).

## How it keeps the pen and ignores the palm

The rule, from the person writing: once a pen stroke has begun, every sample
of it is kept: nothing dropped, cut or retracted, and a hand never changes a
stroke. Rejection may only act right at the palm, away from the writing.

What xochitl gives an AppLoad app (measured on the rM2, OS 3.29.1): the pen
as plain mouse events, and a finger or palm as touch contacts **and** as
presses, moves and releases of that same mouse. With a palm down, Qt then
cancels or restarts the pen's stroke ("pen up (canceled)", "new press before
the release", "grab lost while down" in the user's try on 25 Dec 2026), so
words broke although no rejected sample was near the writing. No filter on
mouse events can undo that.

So on the tablet PenInput does not use the mouse for ink:

1. **The digitizer, directly.** The link agent reads `/dev/input/event1` (the
   Wacom digitizer, which only ever reports the pen) and streams every report
   over a loopback WebSocket, `ws://127.0.0.1:8896/pen`
   (`link/cmd/rmlink-agent/penstream.go`; `PenStream.qml` here). A stroke is
   tip down to tip up; every sample is drawn the moment it arrives. Touch
   takes no part.
2. **Whose stroke.** The PenInput the pen came down on owns the stroke: the
   point is inside it, it is visible, and nothing else (a card, a dialog) is on
   top there. It keeps the whole stroke, even where it leaves the area.
3. **The mouse is evidence only.** PenInput still takes the mouse events on
   its area (so nothing under it gets them) and counts them per stroke.
4. **Fallback.** Without the stream (the desktop preview, an older agent, or a
   stream that stays silent while the pen draws by mouse) the mouse is used,
   under the same rule: nothing is retracted, only a sample inside a touch
   contact's box and more than `keepPx` from the line is left out, and a
   press near recent writing is always the pen.

When the stream is not live (replayed in `tools/rvapps.py` against the real
PenStream.qml and a stand-in QtWebSockets in `tools/preview/`):

- The mouse draws, exactly as before the stream: before the first connection,
  while the agent is down, while it has lost the digitizer (`d 0`), and after
  a drop. Nothing is replayed, so nothing is drawn twice.
- A stroke under way when the stream drops goes on by mouse.
- When the stream is back, a stroke the mouse is drawing goes on from the
  digitizer: as the same stroke if the pen is within `joinPx` of the mouse
  (which can lag; a straight line stands for the part it had not drawn),
  otherwise, or if the mouse is at a palm more than `keepPx` away, as a new
  stroke. Any other stroke starts only where the agent marks a tip landing
  (flag 8), so the rest of a stroke that was not this area's is not drawn; if
  the mouse's press arrives only after the stream is back, that press shows
  the stroke is this area's.
- If the pen has lifted by the time the stream is back, the mouse finishes its
  stroke; it ends at the release, or `liftMs` after the mouse's last move.
- PenStream reconnects 100 ms after a drop (backing off to 2 s).
- The agent reads the pen's real state when it opens the digitizer and after
  the kernel drops events, so a stroke never starts at a stale point.
- The eraser end draws nothing. A pen hovering counts as near (blocking finger
  taps) only over the area and moving more than `penSlop`; after a stroke it
  stops counting `nearMs` after the lift.

The stream is protocol 1 as before; the `d` lines and flag 8 are additions
that older apps ignore, and with an older agent (no `d` lines) the app treats
the digitizer as open and finds stroke starts itself. Each fix above is
checked by mutation: removing it fails a test.

Evidence: the agent records every raw pen and touch event on the tablet's
disk (`/home/root/.local/state/remarkabit/inkrec/`: 8 segments of 2 MB, about
13 minutes of steady writing, the oldest dropped), and copies the apps' own
pen lines from xochitl's small journal next to them, so a complaint can be
explained afterwards, also after a restart or reboot, without writing it
again. It stays on the tablet: nothing of it goes over the link.

- Dump a window: `ssh rm2 'wget -qO- "http://127.0.0.1:8896/inklog?sec=300&at=2026-12-25T00:38:00Z&note=why"'`
  (`at` defaults to now) writes the raw events, the pen samples and strokes
  made from them, and the apps' lines to `.../remarkabit/inklog/` (newest 20).
- Clear it all: `ssh rm2 'wget -qO- "http://127.0.0.1:8896/inklog?clear=1"'`
  (or remove the `inkrec` and `inklog` folders).
- Turn it off: `ssh rm2 'touch /home/root/.config/remarkabit/no-inkrec'`
  (within 10 s; remove the file to turn it on again).

## Latency: where the time goes, and what was done (25 Dec 2026)

From the pen's report to its pixel in xochitl's screen buffer took 14 ms
(median, injected pen, a nearly empty pad). reMarkable claims 21 ms for its own
notebooks, pen to *glass*, so the two numbers are not comparable; only a slow-motion
video of both, side by side, would settle the difference.

| step | time | note |
|---|---|---|
| digitizer, agent, WebSocket | not measured separately before | the app now logs it per stroke |
| waiting for the frame | 5 ms, every frame | Qt's `QPlatformWindow::requestUpdate` timer; the tablet's epaper plugin uses it as is |
| drawing the frame | grows with the ink in the scene | see below |
| e-ink panel | on top of the 14 ms | the panel is driven at about 85 Hz (11.8 ms a step), several steps to turn black |

**The update mode is already the pen's.** `UFast` is xochitl's mode 0, which its
framebuffer code logs as "pen update": waveform 1 (DU, two levels), with the flag that lets
new ink start while older ink is still turning black. (Read from the OS 3.29.1 `libqsgepaper.so`
in the backup.) The framebuffer code also has a further pen flag, probably for xochitl's own notebooks, that apps
cannot set; it selects another pixel treatment, not another waveform. Updates are
already limited to the changed pixels.

**What was slow: ink piling up.** The renderer goes through every item of the
scene for every frame, and each few pixels of line were an item. On this PC, pen
chat's frame time (`tools/py tools/inkbench.py`, median ms):

| points on the pad | before | now |
|---|---|---|
| 0 | 0.20 | 0.20 |
| 1000 | 1.06 | 0.40 |
| 3000 | 3.28 | 0.60 |
| 6000 | 6.55 | 0.93 |

The tablet's processor is many times slower, so there a full pad costs far more;
how much is what `latency-test` measures. Now a finished stroke is swapped for
one picture of the same line (`StrokeImage.qml`), 400 ms after the last lift
and never while the pen is down (a picture that is ready by then waits for the lift). Diagram
does the same with saved strokes; its board's pictures share one limit of 12e6 px (48 MB,
`boardWorld.pictureLimit`), and strokes without room stay segments until there is. Only the look
is replaced: stored points, erasing, retracting and sending are unchanged. If a
picture cannot be drawn, the segments stay. The maze's path is one unfinished
stroke, so it still is segments.

Also: the agent sends a sample to the app before recording it, and the record's
disk writes and the copy of the journal's lines no longer hold up the pen
(the copy waits for a pause of 5 s, at most 90 s).

Decided against:
- **A predicted last point.** A wrong guess has to be driven back to white, which probably takes as
  long as drawing it and can leave a ghost, and it hides rather than removes delay. To reconsider once
  the tablet's numbers are in.
- **A clean redraw after every lift.** It would flash, and mixing modes over fresh ink makes new ink
  wait for the old update. Erasing still redraws cleanly.
- **Drawing past the Qt scene** (rm2fb, or AppLoad's qtfb). rm2fb replaces the display's owner, and
  its published support stops at 3.28; qtfb goes through the same Qt frame.

### Measuring on the tablet

1. Pen chat open, pad empty: `tools/py tools/rmdrive.py latency-test` (~40 s, injected pen). It prints
   the latency on an empty pad, on a full one just written, and after a 4 s rest. Run it on the old
   build and again after the deploy. It adds ink to the pad and taps Clear at the end.
2. Real writing: every stroke logs a line while `debug` is on, also through `rmctl logs`:
   `[remarkabit] pen latency ms (median/p95/max): report to app 1/3/5, wait .., draw .., total ..; N frames, M ink items`.
   A large *draw* that grows with *ink items* is the pile-up; a large *report to app* is the agent or a busy CPU.
3. To try without the 5 ms wait (all of xochitl, until the next reboot, then gone by itself), with
   the usual care for restarts:
   `ssh rm2 'mkdir -p /run/systemd/system/xochitl.service.d && printf "[Service]\nEnvironment=QT_QPA_UPDATE_IDLE_TIME=1\n" > /run/systemd/system/xochitl.service.d/50-idle.conf && systemctl daemon-reload'`,
   then `make restart` and step 1 again. Undo: remove that file, `daemon-reload`, `make restart`. Not
   the default: it changes the timing of the whole reMarkable interface and is untested.

Sources: [AppLoad](https://github.com/asivery/rm-appload) (`xovi/template/appload.qmd`: the mode area is xochitl's own
`ScreenModeItem`); [rM2-stuff](https://github.com/timower/rM2-stuff) (`doc/swtcon_architecture.md`, `doc/RENDERING_PIPELINE.md`: 85 Hz, the
overlap flag; written for OS 3.23 to 3.28); [reawa](https://github.com/hoaidv/reawa/blob/main/epaper_old/RENDERING.md) (the same
pile-up of Rectangles, found independently on 3.28); Qt 6.10 `qplatformwindow.cpp` (the 5 ms timer);
[Android's stylus guide](https://developer.android.com/develop/ui/views/touch-and-input/stylus-input/advanced-stylus-features)
(predicted points are never part of the final stroke); the 21 ms claim, [Macworld](https://www.macworld.com/article/3583603/remarkable-2-review.html).

## Checking it

`tools/py tools/rvapps.py ink` replays writing as segments and as pictures, at
the preview's and the tablet's scale: same stored strokes, same look.

`tools/py tools/rmdrive.py palm-test` with pen chat open on the tablet writes
a joined-up "hello" with injected pen and touch events and checks every 3 px
of it in the screen buffer: palm resting (1 and 3 contacts), palm landing
mid-word, palm before the pen, finger taps while writing, fast writing, a
flickering palm (contacts that keep lifting and landing again, and a blinking
hand edge: `rmprobe touch flicker`; resting, fast, landing mid-word, right
under the word), plus
pen hovering over a palm ghost and then writing through it, plus pen latency
(sample in to pixel in the app's buffer) with and without a palm.
Each scenario also checks that the word is one stroke (one pen down, one pen
up): a cut that loses no samples leaves no gap but still breaks the rule.
Injected events are not the real hardware; a real hand can differ.

Last run (25 Dec 2026, digitizer stream): all pass, 0 gaps, 0 palm ink, every
stroke from the digitizer with all its samples inked; latency median 14 ms
(p95 16) without a palm, 18.5 ms (p95 20) with one.
