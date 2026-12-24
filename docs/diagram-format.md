# Shared diagram format (v1)

One diagram that the person (on the reMarkable, app `apps/diagram`) and a Claude Code
agent (on the PC) edit together. The bridge on the PC keeps it at
`~/.cache/remarkabit/diagrams/current.json`; the agent edits that file directly, the tablet
sends edit operations. Everything is vectors: items can be moved, deleted and drawn over.

## The file

```json
{
  "v": 1,
  "size": [1540, 1500],
  "items": [
    {"id": "u17", "by": "user",  "kind": "stroke",  "pts": [100, 120, 130, 125, 160, 140], "lw": 5},
    {"id": "a1",  "by": "agent", "kind": "rect",    "x": 200, "y": 300, "w": 360, "h": 160, "label": "Start"},
    {"id": "a2",  "by": "agent", "kind": "ellipse", "x": 800, "y": 300, "w": 300, "h": 160, "label": "End"},
    {"id": "a3",  "by": "agent", "kind": "line",    "pts": [560, 380, 800, 380], "arrow": "end"},
    {"id": "a4",  "by": "agent", "kind": "text",    "x": 200, "y": 520, "text": "first try", "size": 40}
  ]
}
```

- Coordinates are pixels in the diagram, origin top left, y down; `size` is [width, height].
- `id`: unique string. The tablet's own items start with `u`, the agent's should start with `a`.
- `by`: `"user"` or `"agent"`.
- `kind`:
  - `stroke`: freehand ink, `pts` is a flat list x0, y0, x1, y1, ...
  - `line`: straight segments through `pts` (at least 2 points); `arrow`: `"none"` (default),
    `"end"`, `"start"` or `"both"`; optional `dash`: true.
  - `rect`, `ellipse`: box `x`, `y`, `w`, `h`; optional `label` (centred text), `r` corner radius (rect).
  - `text`: `x`, `y` is the top left of the text, `text` (may contain `\n`), `size` in px (default 40).
- Every item may have `lw`, its line width (default 5 for strokes, 4 for everything else); `w` and `h`
  are only ever a box's size. Colour is always
  black (e-ink); unknown fields are kept as they are.
- Items are drawn in order: later items on top.

## Operations from the tablet

`ops` is a list applied in order to the current file:

- `{"op": "add", "item": {...}}`: append an item (its `id` is new).
- `{"op": "move", "id": "a1", "dx": 40, "dy": -10}`: shift an item (x/y, or every point in `pts`).
- `{"op": "delete", "id": "u17"}`.

An op naming an id that is not there is skipped.

## Bridge calls (tablet -> agent on 127.0.0.1:8896 -> link -> bridge)

- `diagram.get {rev, wait}` -> `{rev, doc, error}`: returns at once if the file's `rev` differs
  from the given one, else waits up to `wait` s (max 40) for a change. `rev` is a hash of the file.
  If the file does not parse (a bad agent edit), `doc` is the last good version and `error` says why.
- `diagram.edit {ops}` -> `{rev, doc}`.
- `diagram.new {}` -> `{rev, doc}`: archives the current diagram and starts an empty one.
- `diagram.ask {target, strokes | text}` -> `{text, shown, since}`: the handwriting is transcribed
  (as pen chat does), then sent to the agent's tab with the diagram's path, a PNG of it and this
  format. The reply is followed with `chat.reply` (and `chat.answer`, `chat.image`) as in pen chat.
