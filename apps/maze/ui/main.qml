// Maze: draw a line with the pen from the dot to the star, like in a notebook.
// Touching a wall shows a bump and erases the last stretch of the line, so the
// child carries on from a safe point; the erased stretch stays as a faint
// dotted trail, so at the end you can see every place you bumped.
// Mazes are numbered (maze N of a size is always the same maze), timed from
// the moment the pen touches the start, and kept in a records table, where a
// new best time is signed in handwriting. AppLoad app for the reMarkable 2.
import QtQuick
import "ink"
import "BuildInfo.js" as BuildInfo
import "MazeGen.js" as MazeGen

Rectangle {
    id: root
    anchors.fill: parent
    color: "white"

    // AppLoad contract.
    signal close
    function unloading() {}

    // Debugging: log pen events and show the build id in a corner.
    property bool debug: true
    // Desktop preview drives the board with synthesized mouse events.
    property bool acceptTouch: false

    // ---- settings ---------------------------------------------------------
    readonly property var levels: [
        // forgive: how far ink may overlap a wall before it counts (fraction of the ink's radius)
        // key: names the size in maze numbers and records; never change it.
        { name: "Easy",   key: "easy",   cols: 5,  rows: 7,  forgive: 1.0 },
        { name: "Medium", key: "medium", cols: 8,  rows: 11, forgive: 0.7 },
        { name: "Hard",   key: "hard",   cols: 12, rows: 16, forgive: 0.45 }
    ]
    property int level: 0
    property int mazeNumber: 1
    readonly property int cols: levels[level].cols
    readonly property int rows: levels[level].rows
    readonly property real rollbackDistance: 140   // px of line erased after a bump (~1.6 cm)

    // ---- state ----------------------------------------------------------------
    // walls[i] bits: 1 = north, 2 = east, 4 = south, 8 = west.
    property var walls: []
    property bool drawing: false
    property bool won: false
    property int bumps: 0
    readonly property int goalCell: cols * rows - 1

    // Timing: starts when the pen first touches the start circle.
    property real startedAt: 0          // Date.now() at the start, 0 = not started
    property real elapsed: 0            // ms, ticks while playing, final time once won

    // Records, saved on the tablet (see Store.qml):
    //   mazes[key] = { lv, n, plays, times: [{ms, at}], best, sig }   key = "easy-7"
    property var mazes: ({})
    property int recordsRev: 0          // bumped on every change, for bindings
    property bool newBest: false        // this finish set the maze's best time
    property bool signing: false        // the win card is asking for a name
    property bool cardHidden: false     // the win card is tucked away to look at the maze
    property real prevBest: 0           // the best time before this finish (0 = none)
    property var prevSig: null

    // ---- geometry ---------------------------------------------------------------
    readonly property real cell: Math.floor(Math.min(board.width / cols, board.height / rows))
    readonly property real ox: Math.floor((board.width - cell * cols) / 2)
    readonly property real oy: Math.floor((board.height - cell * rows) / 2)
    readonly property real wallWidth: Math.max(5, Math.round(cell / 14))
    readonly property real inkWidth: Math.max(9, Math.min(18, Math.round(cell * 0.14)))
    readonly property real startRadius: cell * 0.42      // where a first stroke may begin
    readonly property real resumeRadius: Math.max(45, cell * 0.3)
    function cx(c) { return ox + (c % cols + 0.5) * cell; }
    function cy(c) { return oy + (Math.floor(c / cols) + 0.5) * cell; }
    function dist(ax, ay, bx, by) { return Math.sqrt((ax - bx) * (ax - bx) + (ay - by) * (ay - by)); }

    function generate() {
        walls = MazeGen.generate(cols, rows, levels[level].key, mazeNumber);
        ink.clear();
        doodle.clear();
        fails.clear();
        startedAt = 0;
        elapsed = 0;
        newBest = false;
        signing = false;
        cardHidden = false;
        sigPadItem.clear();
        bumpTimer.stop();
        freeInk = false;
        strayed = false;
        drawing = false;
        won = false;
        bumps = 0;
        bump.visible = false;
        wallCanvas.requestPaint();
        Qt.callLater(logGeometry);
    }

    // For make ink-test: where the board is, in app coordinates.
    function logGeometry() {
        if (!debug) return;
        const p = board.mapToItem(root, 0, 0);
        console.log("[remarkabit] maze geometry " + JSON.stringify({
            build: BuildInfo.id, rootW: width, rootH: height, boardX: p.x, boardY: p.y,
            ox: ox, oy: oy, cell: cell, cols: cols, rows: rows, number: mazeNumber, walls: walls }));
    }

    // ---- which maze -------------------------------------------------------------
    function recordKey(lv, n) { return levels[lv].key + "-" + n; }
    function isFinished(lv, n) { return mazes[recordKey(lv, n)] !== undefined; }
    // The first maze after `after` at this size that was never finished.
    function nextNumber(lv, after) {
        let n = after + 1;
        while (isFinished(lv, n)) n++;
        return n;
    }
    // A size button: the first unfinished maze of that size.
    // New maze / Next maze (no argument): the next unfinished one after this.
    function newMaze(lv) {
        if (lv !== undefined) { level = lv; mazeNumber = nextNumber(lv, 0); }
        else mazeNumber = nextNumber(level, mazeNumber);
        generate();
    }
    // A given maze (from the records), or this one again.
    function playMaze(lv, n) {
        level = lv;
        mazeNumber = n;
        generate();
    }

    // ---- records ----------------------------------------------------------------
    // Unreadable records are never taken for empty ones and overwritten: the
    // bad value is copied to records.bad.<time>, and the last good one
    // (records.good, kept at every load and save) is loaded instead.
    function parseRecords(json) {
        const data = JSON.parse(json);
        if (!data || typeof data !== "object" || !data.mazes || typeof data.mazes !== "object")
            throw new Error("no mazes in it");
        return data.mazes;
    }
    function loadRecords() {
        if (!store.item) { console.log("[remarkabit] maze records: no store, not saving"); return; }
        const json = String(store.item.load() || "");
        if (json === "") mazes = {};
        else {
            try {
                mazes = parseRecords(json);
                if (String(store.item.load("records.good") || "") !== json) store.item.save(json, "records.good");
            } catch (e) {
                let bad = String(store.item.load("records.bad.last") || "");
                if (!bad || String(store.item.load(bad) || "") !== json) {     // one copy per bad value
                    bad = "records.bad." + Date.now();
                    store.item.save(json, bad);
                    store.item.save(bad, "records.bad.last");
                }
                console.log("[remarkabit] maze records unreadable (" + e + "): kept as " + bad);
                let good = {};
                try { good = parseRecords(String(store.item.load("records.good") || "")); }
                catch (e2) { console.log("[remarkabit] maze records: no good copy either (" + e2 + ")"); }
                mazes = good;
            }
        }
        recordsRev++;
        if (debug) console.log("[remarkabit] maze records " + Object.keys(mazes).length + " from " + store.item.path);
    }
    function saveRecords() {
        recordsRev++;
        if (!store.item) return;
        const json = JSON.stringify({ v: 1, mazes: mazes });
        store.item.save(json);
        store.item.save(json, "records.good");
    }

    function finish() {
        won = true;
        elapsed = Date.now() - startedAt;
        const ms = Math.round(elapsed);
        const key = recordKey(level, mazeNumber);
        const r = mazes[key] || { lv: level, n: mazeNumber, plays: 0, times: [], best: 0, sig: null };
        prevBest = r.plays > 0 ? r.best : 0;
        prevSig = r.sig || null;
        r.plays++;
        r.times.push({ ms: ms, at: Date.now() });
        if (r.times.length > 50) r.times.splice(0, r.times.length - 50);
        newBest = prevBest === 0 || ms < prevBest;
        if (newBest) { r.best = ms; r.sig = null; }
        mazes[key] = r;
        saveRecords();
        signing = newBest;
        console.log("[remarkabit] maze finished " + key + " in " + ms + "ms, plays " + r.plays + (newBest ? ", new best" : ""));
    }

    function saveSignature() {
        const r = mazes[recordKey(level, mazeNumber)];
        if (r && newBest) {
            r.sig = sigPadItem.signature();
            saveRecords();
        }
        signing = false;
    }

    // ---- collision ----------------------------------------------------------
    // Distance from (px,py) to the nearest wall around it, minus the wall's half width.
    function wallClearance(px, py) {
        const gx = Math.floor((px - ox) / cell), gy = Math.floor((py - oy) / cell);
        if (gx < 0 || gy < 0 || gx >= cols || gy >= rows) return -1;   // outside the maze
        let best = 1e9;
        for (let yy = Math.max(0, gy - 1); yy <= Math.min(rows - 1, gy + 1); yy++) {
            for (let xx = Math.max(0, gx - 1); xx <= Math.min(cols - 1, gx + 1); xx++) {
                const w = walls[yy * cols + xx], x0 = ox + xx * cell, y0 = oy + yy * cell;
                if (w & 1) best = Math.min(best, segDist(px, py, x0, y0, x0 + cell, y0));
                if (w & 4) best = Math.min(best, segDist(px, py, x0, y0 + cell, x0 + cell, y0 + cell));
                if (w & 8) best = Math.min(best, segDist(px, py, x0, y0, x0, y0 + cell));
                if (w & 2) best = Math.min(best, segDist(px, py, x0 + cell, y0, x0 + cell, y0 + cell));
            }
        }
        return best - wallWidth / 2;
    }
    // Distance from a point to an axis-aligned segment.
    function segDist(px, py, x0, y0, x1, y1) {
        const dx = Math.max(x0 - px, 0, px - x1), dy = Math.max(y0 - py, 0, py - y1);
        return Math.sqrt(dx * dx + dy * dy);
    }
    function hitsWall(px, py) {
        const r = inkWidth / 2;
        return wallClearance(px, py) < r - r * levels[level].forgive;
    }

    // ---- pen ------------------------------------------------------------------
    // The pen always leaves ink, wherever it touches. The maze rules only decide
    // what that ink means:
    //  - "path" (thick): started at the dot, or at the end of the path so far.
    //    It is checked against the walls, and a bump erases its last stretch.
    //  - "free" (thin): anywhere else, or after a bump until the pen comes back
    //    to the path's end. It shows under the nib so the pen never feels dead,
    //    but it never counts and is erased as soon as the pen lifts (or rejoins
    //    the path), so the board stays clean; a tip says where to start.
    property bool freeInk: false         // pen is down and drawing free ink
    property bool strayed: false         // free ink was drawn since the last path stroke

    function canJoin(x, y, r) {
        if (won) return false;
        if (!ink.hasStroke) return dist(x, y, cx(0), cy(0)) <= startRadius * r;
        return dist(x, y, ink.endPoint.x, ink.endPoint.y) <= resumeRadius * r;
    }

    function startPath(x, y) {
        if (!ink.hasStroke) ink.begin(cx(0), cy(0));
        if (startedAt === 0) { startedAt = Date.now(); elapsed = 0; }
        if (freeInk) eraseFree();
        freeInk = false;
        strayed = false;
        drawing = true;
        pathTo(x, y);
    }

    function startFree(x, y) {
        drawing = false;
        freeInk = true;
        strayed = true;
        doodle.begin(x, y);
    }

    function penDown(x, y) {
        if (canJoin(x, y, 1)) startPath(x, y);
        else startFree(x, y);
    }

    function penMove(x, y) {
        // After a cancel (the system took the pen) moves can still arrive, with
        // no pen-up to come that would erase free ink: ignore them.
        if (!penInput.penIsDown) return;
        if (drawing) { pathTo(x, y); return; }
        // Free ink coming back to where the path carries on joins it again.
        if (canJoin(x, y, 0.8)) { startPath(x, y); return; }
        if (freeInk) doodle.add(x, y);
        else startFree(x, y);
    }

    function penUp() {
        drawing = false;
        if (freeInk) eraseFree();
        freeInk = false;
    }

    // The ink layers all cover the board, so they all switch to the clean waveform.
    function cleanAll() {
        ink.cleanRefresh();
        doodle.cleanRefresh();
        fails.cleanRefresh();
    }
    function eraseFree() {
        cleanAll();
        doodle.clear();
    }

    // Extend the path towards the nib, in small steps so a fast stroke cannot
    // jump through a wall.
    function pathTo(x, y) {
        if (won) { ink.add(x, y); return; }     // finishing flourish over the star
        const sx = ink.endPoint.x, sy = ink.endPoint.y;
        const d = dist(sx, sy, x, y), step = inkWidth / 3;
        const n = Math.max(1, Math.ceil(d / step));
        for (let i = 1; i <= n; i++) {
            const px = sx + (x - sx) * i / n, py = sy + (y - sy) * i / n;
            if (hitsWall(px, py)) {
                if (i > 1) ink.add(sx + (x - sx) * (i - 1) / n, sy + (y - sy) * (i - 1) / n);
                bumped(px, py);
                startFree(x, y);        // the nib keeps inking, thin, until it is back at the ring
                return;
            }
        }
        ink.add(x, y);
        if (dist(x, y, cx(goalCell), cy(goalCell)) <= cell * 0.38) finish();
    }

    function bumped(px, py) {
        drawing = false;
        bumps++;
        bump.x = px - bump.width / 2;
        bump.y = py - bump.height / 2;
        bump.visible = true;
        bumpTimer.restart();
        cleanAll();
        keepFailure(px, py);
        ink.rollback(rollbackDistance);
        console.log("[remarkabit] maze bump " + bumps + " path now " + Math.round(ink.length) + "px at move " + penInput.moves + " y=" + Math.round(py));
    }

    // The stretch a bump is about to erase stays as a faint dotted trail up to
    // the wall, with a small cross where the line touched it.
    function keepFailure(px, py) {
        const pts = ink.points();
        if (pts.length === 0) return;
        const d = [0];
        for (let i = 1; i < pts.length; i++) d.push(d[i - 1] + dist(pts[i - 1].x, pts[i - 1].y, pts[i].x, pts[i].y));
        const target = Math.max(0, d[d.length - 1] - rollbackDistance);
        let k = pts.length - 1;
        while (k > 0 && d[k] > target) k--;     // the point the rollback keeps
        const line = [];
        for (let i = k; i < pts.length; i++) line.push({ x: pts[i].x, y: pts[i].y });
        line.push({ x: px, y: py });
        // A dot every `gap` px along the line, from the kept end to the wall.
        const gap = fails.thickness * 2.4;
        let carry = gap;                        // no dot on the kept end: the line carries on there
        for (let i = 1; i < line.length; i++) {
            const a = line[i - 1], b = line[i], len = dist(a.x, a.y, b.x, b.y);
            let t = carry;
            while (t <= len) {
                const x = a.x + (b.x - a.x) * t / len, y = a.y + (b.y - a.y) * t / len;
                fails.begin(x, y);
                fails.end();
                t += gap;
            }
            carry = t - len;
        }
        const s = Math.max(10, inkWidth * 0.8);
        fails.begin(px - s, py - s); fails.add(px + s, py + s); fails.end();
        fails.begin(px - s, py + s); fails.add(px + s, py - s); fails.end();
    }

    // ---- top bar ----------------------------------------------------------------
    Row {
        id: bar
        anchors.top: parent.top
        anchors.topMargin: 30
        anchors.horizontalCenter: parent.horizontalCenter
        spacing: 20
        Repeater {
            model: root.levels.length
            BigButton {
                width: 220
                label: root.levels[index].name
                selected: root.level === index
                onTapped: root.newMaze(index)
            }
        }
        BigButton { width: 280; label: "New maze"; onTapped: root.newMaze() }
        BigButton { objectName: "recordsButton"; width: 250; label: "Records"; onTapped: records.visible = true }
        BigButton { width: 190; label: "Close"; onTapped: root.close() }
    }

    // Under the buttons: the maze's number, a tip, and the clock.
    Text {
        id: numberLabel
        objectName: "numberLabel"
        anchors.left: parent.left
        anchors.leftMargin: 50
        anchors.verticalCenter: tip.verticalCenter
        text: "Maze " + root.mazeNumber
        font.pixelSize: 48
        font.bold: true
    }
    Text {
        id: clock
        objectName: "clock"
        anchors.right: parent.right
        anchors.rightMargin: 50
        anchors.verticalCenter: tip.verticalCenter
        text: MazeGen.formatTime(root.elapsed)
        font.pixelSize: 48
        font.bold: true
        color: root.startedAt > 0 ? "black" : "#909090"
    }
    Timer {
        interval: 1000
        repeat: true
        running: root.startedAt > 0 && !root.won
        onTriggered: root.elapsed = Date.now() - root.startedAt
    }

    Text {
        id: tip
        anchors.top: bar.bottom
        anchors.topMargin: 18
        anchors.horizontalCenter: parent.horizontalCenter
        height: 60
        verticalAlignment: Text.AlignVCenter
        font.pixelSize: 36
        font.bold: root.won
        TapArea {
            anchors.fill: parent
            enabled: root.won && root.cardHidden
            onTapped: root.cardHidden = false
        }
        text: root.won ? (root.cardHidden ? "You did it in " + MazeGen.formatTime(root.elapsed) + "! Tap here for the card." : "")
              : bump.visible ? "Bump! Carry on from the end of your line."
              : !ink.hasStroke ? (root.strayed ? "Start on the circle, then draw to the star."
                                               : "Put the pen on the circle and draw to the star.")
              : root.strayed && !root.drawing ? "Carry on from the end of your line." : ""
    }

    // ---- board ------------------------------------------------------------------
    Item {
        id: board
        objectName: "board"
        anchors.top: tip.bottom
        anchors.topMargin: 16
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: 40
        // Hidden under the records, so its fast pen waveform does not apply there.
        visible: !records.visible

        onWidthChanged: { wallCanvas.requestPaint(); Qt.callLater(root.logGeometry); }
        onHeightChanged: { wallCanvas.requestPaint(); Qt.callLater(root.logGeometry); }

        Canvas {
            id: wallCanvas
            anchors.fill: parent
            onPaint: {
                const ctx = getContext("2d");
                ctx.reset();
                if (root.walls.length !== root.cols * root.rows || root.cell <= 0) return;
                const s = root.cell, x0 = root.ox, y0 = root.oy;
                ctx.strokeStyle = "black";
                ctx.lineWidth = root.wallWidth;
                ctx.lineCap = "square";
                ctx.beginPath();
                for (let i = 0; i < root.walls.length; i++) {
                    const x = x0 + (i % root.cols) * s, y = y0 + Math.floor(i / root.cols) * s;
                    const w = root.walls[i];
                    if (w & 1) { ctx.moveTo(x, y); ctx.lineTo(x + s, y); }
                    if (w & 8) { ctx.moveTo(x, y); ctx.lineTo(x, y + s); }
                    if ((i % root.cols) === root.cols - 1 && (w & 2)) { ctx.moveTo(x + s, y); ctx.lineTo(x + s, y + s); }
                    if (Math.floor(i / root.cols) === root.rows - 1 && (w & 4)) { ctx.moveTo(x, y + s); ctx.lineTo(x + s, y + s); }
                }
                ctx.stroke();

                // Start: an open circle, so ink drawn inside it shows. Goal: a star.
                ctx.lineWidth = Math.max(5, s * 0.05);
                ctx.beginPath();
                ctx.arc(root.cx(0), root.cy(0), s * 0.26, 0, 2 * Math.PI);
                ctx.stroke();
                ctx.fillStyle = "black";
                const gx = root.cx(root.goalCell), gy = root.cy(root.goalCell), r = s * 0.34;
                ctx.beginPath();
                for (let k = 0; k < 10; k++) {
                    const a = -Math.PI / 2 + k * Math.PI / 5, rr = (k % 2 === 0) ? r : r * 0.45;
                    const px = gx + rr * Math.cos(a), py = gy + rr * Math.sin(a);
                    if (k === 0) ctx.moveTo(px, py); else ctx.lineTo(px, py);
                }
                ctx.closePath();
                ctx.fill();
            }
        }

        // Failed attempts: dotted, faint, under the line.
        InkLayer {
            id: fails
            objectName: "fails"
            anchors.fill: parent
            keepFirstPoint: true            // marks, not samples
            thickness: Math.max(5, Math.round(root.inkWidth * 0.5))
            color: "#808080"
        }

        InkLayer {
            id: ink
            objectName: "ink"
            anchors.fill: parent
            keepFirstPoint: true            // the path starts at the circle, whatever is retracted
            thickness: root.inkWidth
            color: "black"
        }

        // Free ink: thin, never counts (see "pen" above).
        InkLayer {
            id: doodle
            objectName: "doodle"
            anchors.fill: parent
            thickness: Math.max(4, Math.round(root.inkWidth / 3))
            color: "black"
        }

        // Where to carry on: a ring at the end of the rolled-back line, shown
        // only with a bump (it has no other meaning, so it never follows the pen).
        Rectangle {
            id: resumeRing
            visible: bump.visible && !root.won
            width: root.resumeRadius * 2
            height: width
            radius: width / 2
            x: (ink.hasStroke ? ink.endPoint.x : root.cx(0)) - width / 2
            y: (ink.hasStroke ? ink.endPoint.y : root.cy(0)) - height / 2
            color: "transparent"
            border.color: "black"
            border.width: 6
        }

        // Bump: a small burst where the line touched the wall.
        Item {
            id: bump
            visible: false
            width: root.inkWidth * 4
            height: width
            Repeater {
                model: 4
                Rectangle {
                    anchors.centerIn: parent
                    width: bump.width
                    height: Math.max(4, root.inkWidth / 3)
                    radius: height / 2
                    color: "black"
                    rotation: index * 45
                }
            }
        }

        PenInput {
            id: penInput
            objectName: "pen"
            anchors.fill: parent
            debug: root.debug
            acceptTouch: root.acceptTouch
            onDown: (x, y) => root.penDown(x, y)
            onMove: (x, y) => root.penMove(x, y)
            onUp: root.penUp()
        }
    }

    // The burst and the ring go away after a moment, erased in the clean waveform.
    Timer {
        id: bumpTimer
        interval: 1200
        onTriggered: { root.cleanAll(); bump.visible = false; }
    }

    // ---- "you did it" -----------------------------------------------------------
    Rectangle {
        id: winCard
        objectName: "winCard"
        visible: root.won && !root.cardHidden && !records.visible
        anchors.horizontalCenter: board.horizontalCenter
        anchors.verticalCenter: board.verticalCenter
        width: 1100
        height: winColumn.height + 120
        radius: 30
        color: "white"
        border.width: 8
        border.color: "black"
        // Taps on the card stay on the card.
        MouseArea { anchors.fill: parent }
        Column {
            id: winColumn
            anchors.centerIn: parent
            width: parent.width - 120
            spacing: 34
            Text {
                anchors.horizontalCenter: parent.horizontalCenter
                text: "You did it!"
                font.pixelSize: 110
                font.bold: true
            }
            Text {
                anchors.horizontalCenter: parent.horizontalCenter
                text: "Maze " + root.mazeNumber + " in " + MazeGen.formatTime(root.elapsed)
                font.pixelSize: 64
                font.bold: true
            }
            Text {
                anchors.horizontalCenter: parent.horizontalCenter
                visible: root.newBest
                text: root.prevBest > 0 ? "New best time! (was " + MazeGen.formatTime(root.prevBest) + ")"
                                        : "Your first time on this maze!"
                font.pixelSize: 48
            }

            // A new best: sign your name.
            Text {
                visible: root.signing
                anchors.horizontalCenter: parent.horizontalCenter
                text: "Write your name:"
                font.pixelSize: 48
                font.bold: true
            }
            SignaturePad {
                id: sigPadItem
                objectName: "sigPad"
                visible: root.signing
                width: parent.width
                height: 300
                debug: root.debug
                acceptTouch: root.acceptTouch
            }
            Row {
                visible: root.signing
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: 40
                BigButton { width: 300; label: "Clear"; onTapped: sigPadItem.clear() }
                BigButton {
                    objectName: "sigDone"
                    width: 300
                    label: "Done"
                    selected: !sigPadItem.empty
                    onTapped: root.saveSignature()
                }
            }

            // Otherwise: the best so far, and what next.
            Row {
                visible: !root.signing && !root.newBest && root.prevBest > 0
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: 24
                Text {
                    anchors.verticalCenter: parent.verticalCenter
                    text: "Best " + MazeGen.formatTime(root.prevBest)
                    font.pixelSize: 48
                }
                SignatureView {
                    visible: root.prevSig !== null
                    anchors.verticalCenter: parent.verticalCenter
                    width: 420
                    height: 120
                    sig: root.prevSig
                }
            }
            SignatureView {
                visible: !root.signing && root.newBest && sig !== null
                anchors.horizontalCenter: parent.horizontalCenter
                width: 600
                height: 150
                sig: { root.recordsRev; const r = root.mazes[root.recordKey(root.level, root.mazeNumber)]; return r && r.sig ? r.sig : null; }
            }
            Row {
                visible: !root.signing
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: 30
                BigButton { objectName: "seeMaze"; width: 310; fontSize: 40; label: "See my maze"; onTapped: root.cardHidden = true }
                BigButton { width: 300; fontSize: 40; label: "Try again"; onTapped: root.playMaze(root.level, root.mazeNumber) }
                BigButton { objectName: "nextMaze"; width: 300; fontSize: 40; label: "Next maze"; onTapped: root.newMaze() }
            }
        }
    }

    // ---- records ------------------------------------------------------------------
    Loader { id: store; source: "Store.qml" }

    Records {
        id: records
        objectName: "records"
        visible: false
        anchors.fill: parent
        levels: root.levels
        mazes: root.mazes
        rev: root.recordsRev
        onBack: visible = false
        onPlay: (lv, n) => { visible = false; root.playMaze(lv, n); }
    }

    Text {
        visible: root.debug
        anchors.left: parent.left
        anchors.bottom: parent.bottom
        anchors.margins: 6
        font.pixelSize: 18
        color: "#808080"
        text: "build " + BuildInfo.id
    }

    Component.onCompleted: {
        console.log("[remarkabit] build " + BuildInfo.app + " " + BuildInfo.id + " size " + width + "x" + height);
        loadRecords();
        newMaze(0);
    }
}
