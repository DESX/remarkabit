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
    A **connector** is a line with `from` and/or `to`, the id of a rect, ellipse or text. That end
    is not a point: it is where the straight line from the item's centre towards the line's next
    point (or the other end's centre) leaves the item, worked out whenever it is drawn, so the line
    stays attached when the item moves. `pts` then holds only the points in between (may be empty or
    missing when both ends are attached). A connector's `arrow` defaults to `"end"`. If an
    attached item is gone, that end falls back to the first or last point of `pts`, or the line is
    not drawn.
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

An op naming an id that is not there is skipped. Deleting an item does not delete connectors
attached to it.

## Undo

The bridge keeps the last 50 versions of the file (every change it makes or sees, the agent's
included). `diagram.undo {}` puts back the version before the latest change, whoever made it, and
can be repeated; it fails with "nothing to undo" at the start.

## How the agent edits (no files, no permission prompts)

`diagram.ask` puts the whole diagram into the prompt as compact JSON (the person's strokes
simplified to whole pixels). The agent does not read or write any file. It answers with its text
and then one fenced block:

    ```diagram
    {"items": [...all of the agent's items, as they should be now...],
     "delete": ["u3"], "move": [{"id": "u5", "dx": 0, "dy": 40}]}
    ```

`items` replaces every item with `by: "agent"` (so leaving one out deletes it; new ones need new ids
starting with `a`); `delete` and `move` are optional and act on the person's items. When the turn
is done the bridge applies the block once (one undo step) and removes it from the reply text that
`chat.reply` returns. The bridge follows the turn itself, so the block is applied even if the
tablet stops polling or the app is closed.

The block is merged against the diagram as it was sent with the ask (kept in `diagrams/asks/`):
whatever changed since wins over the agent's view of it. An item moved or edited since keeps its
new state, an item deleted since stays deleted, items added since (by the person or another
agent) stay, and the person's items are moved or deleted by the block only if unchanged since. An agent may still edit the file directly; that works too, but asks for
permission.

## Bridge calls (tablet -> agent on 127.0.0.1:8896 -> link -> bridge)

- `diagram.get {rev, wait}` -> `{rev, doc, error}`: returns at once if the file's `rev` differs
  from the given one, else waits up to `wait` s (max 40) for a change. `rev` is a hash of the file.
  If the file does not parse (a bad agent edit), `doc` is the last good version and `error` says why.
- `diagram.edit {ops, rid}` -> `{rev, doc}`. `rid` is the app's id for this change: a retry with
  the same rid gets the first result and is not applied again. The app keeps unsaved changes in
  an outbox on disk (shown grey on the board) and retries them in order; a change the PC refuses
  three times (HTTP 200 with `ok: false`, not a link error) is dropped with a message.
- `diagram.new {}` -> `{rev, doc}`: archives the current diagram and starts an empty one.
- `diagram.ask {target, strokes | text, rid}` -> `{text, shown, since}` (rid as for edit): the handwriting is transcribed
  (as pen chat does), then sent to the agent's tab with the diagram and this format. The reply is
  followed with `chat.reply` (and `chat.answer`, `chat.image`) as in pen chat; its `diagram`
  block is applied when the turn is done, and `chat.reply` then also returns `diagram: {applied,
  error}`.
- `diagram.undo {}` -> `{rev, doc}`.
