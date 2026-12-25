# Why a resting palm breaks the writing

24 Dec 2026, read-only investigation. Evidence: the tablet's journal of the user's own
attempt (00:35:29 to 00:35:37 UTC, chat build 1225003120), the code, Qt 6.8's source, and
`tools/replay/qt_palm.py`, which runs the real PenInput and InkLayer in Qt Quick on the PC.

## Root cause

xochitl gives an app the pen and the palm on **one mouse device** (the core pointer). When a
palm contact lifts or flickers, its release ends the pen's stroke; the pen's following moves
arrive as button-less hover and are dropped without a log line. A resting palm flickers
several times a second. No rule in PenInput can repair this: the events carry nothing that
says whose they are, and some pen samples never reach it.

Evidence, strongest first:

- **37.019 to 37.025**: pen down at 748,80; "released" 5 ms later after 0 moves; touch 345 logged up 2 ms
  after that. A hand cannot write a 5 ms stroke. That was the palm's release.
- **29.677 to 29.690**: a palm copy, "pen up (released)" 6 ms later, pen down again 7 ms after that.
- **11 of 23 strokes** end some other way than a pen release (5 "new press before the release",
  4 "canceled", 2 "lifted (no release)").
- **Missing upstream**: 32.063 to 32.160, pen held 97 ms, 1 pen move and 6 palm copies 11 to 12 ms
  apart. 33.862 to 33.931: 1 move, 3 copies. Undisturbed strokes get 370 to 410 moves a second.
  A pen standing still does not explain it: each copy moves the pointer away, so the next pen
  report would count as a move. Where they are lost (xochitl or Qt) is not known; xochitl is closed.
- **Replay on the PC**, 400 px line: a palm release alone loses 244 px, press+moves+release 164 px,
  palm moves alone 0 px. (Desktop Qt; on the tablet some strokes do restart after a cancel.)
- **Not the palm region**: the refused samples and contacts are about 330 px or more from the nib in
  this log, and its only retraction removed one sample.

## Every way a sample or a stroke start is lost while a touch is down

| # | Where | What happens | Matches |
|---|---|---|---|
| 1 | `PenInput.onReleased` | an unsynthesized release is taken as the pen's; its position is not checked | **yes, seen** |
| 2 | `onPositionChanged`, `!pressed` and no LeftButton | after 1 or 3 the pen's moves look like hover; returned silently. Qt's `QQuickMouseArea::hoverMoveEvent` always passes `NoButton` | **yes, replayed** |
| 3 | `onCanceled` | Qt takes the grab away, the stroke ends at once (no `liftMs` grace) | **yes, 4 times** |
| 4 | before PenInput | pen samples replaced by palm copies on the shared pointer | **yes, 2 strokes** |
| 5 | `liftTimer` (120 ms) | after a lost grab, a starved stroke is ended while the nib is down | yes, twice "lifted" |
| 6 | `onPressed` in the palm region | the press is refused, so the whole stroke is lost | possible, unlogged; the palm was too far away here |
| 7 | `_retractNear` on every contact move | pen ink of the last second inside the contact's box is erased, even samples accepted as "continuing the line" | possible with the hand close to the nib; not in this log |
| 8 | `inPalmRegion` in `onPositionChanged` | refused unless within 25 px and 60 ms of the last sample; starvation (4) breaks that | possible; not in this log |
| 9 | ghosts (up to 8 s) | a contact that is gone still refuses the pen there | possible; not in this log |
| 10 | `_checkDetour` | fast small loops can look like a detour when samples are sparse | unlikely |
| 11 | `InkLayer.cleanRefresh` after a retraction | 500 ms in the slower waveform | delay only |

Qt drops mouse moves only when the position is unchanged; its per-frame compression is for touch.
Palm-suite missed this because injected contacts wobble but do not flicker, and its strokes are
only checked with a contact held for the whole word or landing once.

## How others do it

Read in their sources: all open the pen's own evdev node, none sorts out a mouse stream.

- **KOReader** (`device/remarkable/device.lua`, `input.lua`): opens Wacom and touch nodes itself and gives
  the pen its own slot, chosen by `BTN_TOOL_PEN`.
- **rmkit** (`src/rmkit/input`): separate Wacom and touch descriptors and event types, `EVIOCGRAB` while in
  front; the palm test (`is_palm`, contact size) applies to touch only.
- **rm-appload's qtfb** (`FBController.cpp`): forwards Qt mouse events as pen input, so it has our problem.
  Its shim serves the digitizer as a separate device node.
- **remarkable-hacks** and **rm2fb** are a xochitl patch and a display driver; nothing for this found there.

## Design: the pen comes from the digitizer

`/dev/input/event1` senses only the pen. Read it, and no touch can end, delay or erase a stroke.

1. The link agent already opens event1 without a grab (`link/cmd/rmlink-agent/input.go`, review-fixes).
   It decodes it with `link/internal/penraw` (in this branch, tested) into a ring of numbered samples.
2. `GET http://127.0.0.1:8896/pen?after=N` waits up to 20 s for samples newer than N and returns
   `{next, lost, s: [[x, y, down], ...]}`. Numbers make a slow or repeated request harmless.
3. PenInput asks again after each answer and draws from that alone. Stroke start and end are `BTN_TOUCH`.
   Region, ghosts, retraction, detour, lift timer and continuity are not used in this mode.
4. The MouseArea and MultiPointTouchArea stay, only to swallow events. If `/pen` does not answer,
   PenInput uses today's code.

```go
// agent: in the event1 reader, next to penParser
dec := penraw.Decoder{EventSize: eventSize}; ring := penraw.NewRing(8192)
dec.Feed(buf[:n], ring.Add)
// apps.go: GET /pen
for {
    s, lost, wake := ring.After(after)
    if len(s) > 0 || lost { answer(200, pack(s, lost)); return }
    select { case <-wake: case <-time.After(20*time.Second): answer(200, pack(nil, false)); return
             case <-r.Context().Done(): return }
}
```
```qml
// PenInput.qml
property bool raw: false            // true once /pen has answered
property bool active: true          // the app sets false while a picker or picture covers the pad
function _raw(s) {                  // s = [x, y, down], fractions of the screen
    const p = pen.mapFromItem(null, s[0] * Window.width, s[1] * Window.height);
    if (!s[2]) { if (_down) { _down = false; pen.up(); } _tip = false; return; }
    if (!_tip) { _tip = true;       // the tip just landed: ours only if inside
        if (active && visible && enabled && contains(p)) { _down = true; pen.down(p.x, p.y); } }
    else if (_down) pen.move(p.x, p.y);
}
// onPressed, onPositionChanged, onReleased, onCanceled: if (raw) return;   (keep _seen() on hover)
// _contact(): if (raw) return;  before any retraction
```

To check on the tablet:
- xochitl must not hold event1 with `EVIOCGRAB`. `tools/rmdrive.py` reads it with `cat` while xochitl runs, so probably not.
- Latency of a request per batch against today's 12 ms median (`rmprobe latency`). If it is worse, use an AppLoad
  backend (`loadsBackend`, `build-app.sh` supports it), sending one message per read: AppLoad logs each message.
- `mapFromItem(null, ...)` assumes a full-screen, unrotated app.
- After `SYN_DROPPED` the agent should re-read `BTN_TOUCH` with `EVIOCGKEY`.

Smaller patch, if one is needed first: ignore a release or cancel in `onReleased`/`onCanceled` while the
nib is down. That needs `BTN_TOUCH` from event1 anyway, and leaves (4), so it is not worth a separate step.

## Replay test

`link/internal/penraw` tests: any split of the byte stream, a slow reader, an overflow, and `TestRecorded`, which
compares every tip-down edge and report in `testdata/*.pen.ev`. There is no raw recording yet (it skips).
To record while someone writes with the palm down:

    timeout 20 cat /dev/input/event1 > hello.pen.ev & timeout 20 cat /dev/input/event2 > hello.touch.ev; wait

Use a test word: the repo is public and a recording is handwriting.
`tools/py tools/replay/qt_palm.py` fails today (2 cases lose ink). It drives the mouse path, so it shows the
fault and does not test the raw mode; give it a `raw` run once PenInput has one.
