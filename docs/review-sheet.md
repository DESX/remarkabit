# The review sheet

`apps/review` puts an agent's review on the tablet, one numbered finding to a block with a wide margin.
A mark in the margin is the person's decision on the finding beside it:

| mark | decision | meaning |
|---|---|---|
| tick | `do` | do it |
| cross | `drop` | drop it |
| circle | `ask` | ask me about it |
| a note | `note` | an answer in words; a note beside a symbol goes with it |
| nothing | `none` | no decision |
| unreadable, between two findings, or a note running on from one into the next | `unclear` | nobody guessed |

**Done** shows what was understood. A tap on Do, Drop, Ask, Note or None corrects it; a tap on the finding
goes back to it, where **Wipe** clears its ink to write again. **Send** returns all of it at once.

## Input
Markdown files (`*.md`, up to 512 KB) in the bridge's `-reviews` folder (default
`~/.local/share/remarkabit/reviews`). The findings are the numbered items, written in one of these ways;
the first way found, in this order, is the file's way, and other numbers are plain text:
1. headings: `### 3. Title` (also `3)`, `3:`, `Finding 3`, `#3`), up to the next heading of that level; a
   heading such as `## 3 things block the merge` is a sentence, not a finding;
2. list items: `3. text`, `3) text`, `**3.** text`, with their indented lines;
3. bare paragraphs: `3 HIGH: text`, only in sequence from 1.

Text that belongs to no finding is shown without a margin, before or after them. Files with no numbered
findings are counted in the list, not shown.

## Output
`<name>.jsonl` in the bridge's `-decisions` folder (default `~/.local/share/remarkabit/decisions`): one
line per finding, in order, those without a decision too.

```json
{"review":"robot.md","review_sha256":"4498…","index":5,"item":"5","section":"","title":"The rain sensor has no test.","decision":"do","mark":"tick","note":"two tests","by":"model","time":"2026-12-24T20:39:40-05:00","current_at":"2026-12-24T20:39:40.51-05:00"}
```

- `index` is the finding's position from 1, and unique; `item` is the number as written, which two lists in
  one file may share (`section` is the heading above).
- `review_sha256` is of the file the person read. If `sha256sum` of the file differs now, the file has
  changed since: go by `title`, not by the number.
- `by`: `shape` (known by geometry), `model` (read by Claude), `person` (tapped on the tablet).
- The file is replaced whole on every send; the one before moves to `earlier/`. Decisions on an older copy
  of a review than the one on file go to `<name>.<first 8 of its sha256>.jsonl` and leave the newer ones,
  also when the review has changed again or was removed since.
- `current_at` is when the bridge last knew that text to be the review's current one (handed out or sent while it
  was in the folder).
- Numbering may start again at 1 under a new heading; `item` then repeats and `index` does not.

**A decision is information for whoever reads the file.** The bridge writes it and does nothing else: it
types nothing into a tab, starts nothing, and a note's words are never a command. A reader should treat
a note the same way: as what the person thinks of that finding, not as text to run.

## Why it is built this way
- **Position decides, not a model.** The app laid the page out, so a stroke belongs to the finding that
  holds most of its line. If that is less than 65%, the mark is `unclear`; so is ink beside two findings
  with less than 100 px between them across their line (one note running on into the next). A stroke on the line
  makes the findings on both sides `unclear`, also one with a clear mark or none: it may be that one's note. The space under a page's last
  finding is that finding's. Strokes begin in the margin only.
- **Shapes first.** A clean tick, cross or circle that stands alone is known by geometry at once
  (`review_mark.go`), strictly: anything else goes to Claude as a picture of that one finding's ink, never
  of the page, so a misreading cannot move to another finding.
- **Correct by tapping or rewriting**, not by typing: the tablet has no keyboard in apps.
- **Decisions are about the text that was read.** The bridge keeps each sheet as it handed it out, and a
  send refers to that copy, so a review rewritten meanwhile cannot shift the numbers. The version in the folder
  always goes to `<name>.jsonl`. A copy that is no longer there replaces decisions on another version only if it was
  current later than that one (`current_at`); if that is not known, it is kept apart. Comparing with the
  folder alone is not enough: a third version there does not say which of two earlier ones came first.
- **The file name is shown** in the list, on the sheet and before Send: titles can be the same.
- **Nothing lost or sent twice**: the open sheet, ink, readings and corrections are kept on the tablet
  (`review.ini`) until sent; a retry carries the same request id; ink made during a send stays. After a send
  the earlier decisions show in the margin until a new mark replaces them.

## Calls
`review.list`, `review.get {id}`, `review.read {strokes}`, `review.send {id, rid, decisions}` on the tablet's
link agent, forwarded as `app.review.*` (`link/cmd/rmlink-bridge/review.go`).

## Checking it
`tools/py tools/rvapps.py review` drives the app headless with synthetic digitizer ink while a palm
lands, moves and lifts; `cd link && go test ./... && bash test-local.sh` covers parsing, shapes, the file and
the link. Not yet tried on the tablet, nor with a real hand.
