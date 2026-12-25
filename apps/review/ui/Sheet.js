// The sheet's geometry: which finding is where on which page, and whose a pen
// stroke is. The page is ours, so a mark belongs to a finding by position alone.
.pragma library

// Cut a sheet into pages of blocks {index, part, first, lines, y, h, section, kind}.
//   index 0: text of no finding, no margin; kind "intro" or "rest" says which
//   part:    0, 1, ... for a finding longer than a page
//   first, lines: the text lines shown
// lineCount(text, wide) measures; d: {pageH, lineH, pad, minH, sectionH}.
// A page: {blocks, penTop} with penTop where its first finding starts (-1: none).
// The last finding on a page owns the empty space below it.
function layout(sheet, lineCount, d) {
    const pages = [];
    let page = null, y = 0;
    const turn = () => { page = { blocks: [], penTop: -1 }; pages.push(page); y = 0; };
    const put = (index, text, section, kind) => {
        const total = Math.max(1, lineCount(text, index === 0));
        const min = index === 0 ? 0 : d.minH;
        let first = 0, part = 0;
        while (first < total) {
            const head = section && part === 0 ? d.sectionH : 0;
            const extra = 2 * d.pad + head, left = total - first;
            const need = Math.max(min, extra + left * d.lineH);
            const room = d.pageH - y;
            // Whole if it fits here or on a page of its own; only a longer one is split.
            let lines = left;
            if (need > room) {
                if (y > 0 && (need <= d.pageH || room < d.pageH / 2)) { turn(); continue; }
                lines = Math.max(1, Math.min(left, Math.floor((room - extra) / d.lineH)));
            }
            const h = Math.max(min, extra + lines * d.lineH);
            if (index > 0 && page.penTop < 0) page.penTop = y;
            page.blocks.push({ index: index, part: part, first: first, lines: lines, y: y, h: h, section: head ? section : "", kind: kind || "" });
            y += h;
            first += lines;
            part++;
        }
    };
    turn();
    if (sheet.intro) put(0, sheet.intro, "", "intro");
    let section = "";
    for (const f of sheet.findings) {
        put(f.index, f.text, f.section !== section ? f.section : "");
        section = f.section;
    }
    for (const p of pages) {
        const last = p.blocks[p.blocks.length - 1];
        if (last && last.index > 0) last.h = d.pageH - last.y;
    }
    if (sheet.rest) { turn(); put(0, sheet.rest, "", "rest"); }
    return pages;
}

// Ink beside two findings with less than this (px) between them across the
// line that parts them is one note running on from one into the other: it is
// neither's for sure. (A note's lines are ~65 px apart; two separate marks,
// each beside its own finding's text, leave 170 px or more.)
const SPILL = 100;

// The highest ("top") or lowest ("bottom") point of strokes; null if none.
function edgeOf(strokes, edge) {
    let v = null;
    for (const st of strokes)
        for (let i = 1; i < st.length; i += 2)
            if (v === null || (edge === "top" ? st[i] < v : st[i] > v)) v = st[i];
    return v;
}

// Whether ink low in block a (height ha) and high in the block after it run on.
function runsOn(aStrokes, ha, bStrokes) {
    const low = edgeOf(aStrokes, "bottom"), high = edgeOf(bStrokes, "top");
    return low !== null && high !== null && (ha - low) + high < SPILL;
}

// How much of a stroke's line lies between y0 and y1, 0..1 (a dot: 0 or 1).
function share(st, y0, y1) {
    let all = 0, inside = 0;
    for (let i = 2; i + 1 < st.length; i += 2) {
        const ya = st[i - 1], yb = st[i + 1], dx = st[i] - st[i - 2], dy = yb - ya;
        const len = Math.sqrt(dx * dx + dy * dy);
        all += len;
        const lo = Math.max(Math.min(ya, yb), y0), hi = Math.min(Math.max(ya, yb), y1);
        if (dy === 0) inside += ya >= y0 && ya < y1 ? len : 0;
        else if (hi > lo) inside += len * (hi - lo) / Math.abs(dy);
    }
    if (all === 0) return st[1] >= y0 && st[1] < y1 ? 1 : 0;
    return inside / all;
}

// Less of a stroke than this inside its finding: not certain whose it is.
const SURE = 0.65;

// The finding's block with most of the stroke (page coordinates).
function owner(st, blocks) {
    let best = null, most = -1;
    for (const b of blocks) {
        if (b.index === 0) continue;
        const s = share(st, b.y, b.y + b.h);
        if (s > most) { best = b; most = s; }
    }
    return best;
}

// Whether a stroke of block own (in its coordinates) lies on the line to block
// b of the same page: not surely own's, and a real part of it beside b.
function onLine(st, own, b) {
    const y = b.y - own.y;
    return share(st, 0, own.h) < SURE && share(st, y, y + b.h) >= (1 - SURE) / 2;
}

function shifted(st, dy) {
    const a = st.slice();
    for (let i = 1; i < a.length; i += 2) a[i] = Math.round((a[i] + dy) * 10) / 10;
    return a;
}

function key(strokes) {     // changes when the ink does
    const s = JSON.stringify(strokes);
    let a = 5381, b = 52711;
    for (let i = 0; i < s.length; i++) {
        const c = s.charCodeAt(i);
        a = (a * 33 ^ c) >>> 0;
        b = (b * 31 + c) >>> 0;
    }
    return strokes.length + "-" + a.toString(36) + b.toString(36);
}
