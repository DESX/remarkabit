# lib/ink: pen ink with palm rejection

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
| `retracted(samples, points)` | ink from earlier samples was found to be palm and was removed |
| `penIsDown`, `penNear` | pen down; pen down, hovering or used in the last `nearMs` |
| `inPalmRegion(x, y)` | is this point under (or by) a touch contact right now |
| `moves`, `rejected` | counts for the current stroke |
| `debug` | log every reject, retract and pen up with reasons to the journal (`[remarkabit] pen ...`) |
| `acceptTouch` | desktop preview: every mouse event is the pen |
| tuning | `regionPad` 36, `minContact` 24, `lingerMs` 300, `ghostMs` 1500, `reviseMs` 1000, `landSlackMs` 150, `maxJump` 120, `detourMax` 3, `liftMs` 120, `nearMs` 1500, `ghostMaxMs` 8000, `contPx` 25, `contMs` 60 |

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

## How it tells the pen from the palm

What xochitl gives an AppLoad app (measured on the rM2, OS 3.29.1):

- The pen is plain mouse events (`MouseEventNotSynthesized`, no pressure).
- A finger or palm comes as touch contacts **and** as mouse moves to the
  contact's position that look exactly like the pen's.
- A finger touching down while the pen draws can steal the mouse grab with no
  release; a finger lifting sends a synthesized release.

So PenInput:

1. **Models the palm.** A MultiPointTouchArea under the pen area takes every
   touch (so Qt makes no mouse events out of them) and tracks each contact:
   position, size, when it landed. The palm region is a box around each contact
   (its size plus `regionPad`), kept `lingerMs` after it lifts. When the
   touchscreen cancels contacts (it does while the pen is down), they stay as
   ghosts that follow the copies landing in them, until the pen lifts and
   `ghostMs` pass.
2. **Draws at once.** Every sample outside the region goes to `move()` the
   moment it arrives; nothing waits for later samples.
3. **Revises.** Every sample is kept for `reviseMs`. When a contact lands or
   moves, ink drawn inside its box since just before it landed is retracted.
   A detour that jumps more than `maxJump` px off the line and comes back
   within `detourMax` samples is retracted too (a palm copy that arrived before
   its contact; the pen cannot move like that) and becomes a ghost contact.
   Retraction only removes the samples it names and rejoins the line from the
   points around them, so the pen's own line stays whole.
4. **Keeps the stroke whole.** Its own pen-down state ignores synthesized
   releases, and a lost grab ends the stroke only after `liftMs` with no moves.

## Checking it

`tools/py tools/rmdrive.py palm-test` with pen chat open on the tablet writes
a joined-up "hello" with injected pen and touch events and checks every 3 px
of it in the screen buffer: palm resting (1 and 3 contacts), palm landing
mid-word, palm before the pen, finger taps while writing, fast writing, plus
pen hovering over a palm ghost and then writing through it, plus pen latency
(sample in to pixel in the app's buffer) with and without a palm.
Injected events are not the real hardware; a real hand can differ.

Last run (24 Dec 2026): all pass, 0 gaps, 0 palm ink; latency median 12 ms
(p95 14) without a palm, 23 ms (p95 35) with one.

Ghosts (contacts the touchscreen stopped reporting, and far detours) are fed
only by samples already refused during a stroke, never by hover, and live at
most `ghostMaxMs`. A sample within `contPx` of the last pen sample (within
`contMs`) is always the pen. Before this, a ghost could follow the hovering
pen and refuse real strokes (seen on the device: 11 to 30 samples of a stroke).
