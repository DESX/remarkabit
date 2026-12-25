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

## Checking it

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
