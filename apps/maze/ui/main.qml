// Maze: draw a line with the pen from the dot to the star, like in a notebook.
// Touching a wall shows a bump and erases the last stretch of the line, so the
// child carries on from a safe point. AppLoad app for the reMarkable 2.
import QtQuick
import "ink"
import "BuildInfo.js" as BuildInfo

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
        { name: "Easy",   cols: 5,  rows: 7,  forgive: 1.0 },
        { name: "Medium", cols: 8,  rows: 11, forgive: 0.7 },
        { name: "Hard",   cols: 12, rows: 16, forgive: 0.45 }
    ]
    property int level: 0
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
        const n = cols * rows;
        const w = new Array(n).fill(15);
        const seen = new Array(n).fill(false);
        const stack = [0];
        seen[0] = true;
        while (stack.length > 0) {
            const c = stack[stack.length - 1];
            const x = c % cols, y = Math.floor(c / cols);
            const options = [];
            if (y > 0 && !seen[c - cols]) options.push([c - cols, 1, 4]);
            if (x < cols - 1 && !seen[c + 1]) options.push([c + 1, 2, 8]);
            if (y < rows - 1 && !seen[c + cols]) options.push([c + cols, 4, 1]);
            if (x > 0 && !seen[c - 1]) options.push([c - 1, 8, 2]);
            if (options.length === 0) { stack.pop(); continue; }
            const o = options[Math.floor(Math.random() * options.length)];
            w[c] &= ~o[1];
            w[o[0]] &= ~o[2];
            seen[o[0]] = true;
            stack.push(o[0]);
        }
        walls = w;
        ink.clear();
        doodle.clear();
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
            ox: ox, oy: oy, cell: cell, cols: cols, rows: rows, walls: walls }));
    }

    function newMaze(lv) {
        if (lv !== undefined) level = lv;
        generate();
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

    // Both ink layers cover the board, so both switch to the clean waveform.
    function eraseFree() {
        ink.cleanRefresh();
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
        if (dist(x, y, cx(goalCell), cy(goalCell)) <= cell * 0.38) won = true;
    }

    function bumped(px, py) {
        drawing = false;
        bumps++;
        bump.x = px - bump.width / 2;
        bump.y = py - bump.height / 2;
        bump.visible = true;
        bumpTimer.restart();
        doodle.cleanRefresh();
        ink.rollback(rollbackDistance);
        console.log("[remarkabit] maze bump " + bumps + " path now " + Math.round(ink.length) + "px at move " + penInput.moves + " y=" + Math.round(py));
    }

    // ---- top bar ----------------------------------------------------------------
    component BigButton: Rectangle {
        id: btn
        property string label
        property bool selected: false
        signal tapped
        height: 120
        radius: 18
        border.width: 5
        border.color: "black"
        color: selected ? "black" : "white"
        Text {
            anchors.centerIn: parent
            text: btn.label
            color: btn.selected ? "white" : "black"
            font.pixelSize: 44
            font.bold: true
        }
        TapArea { anchors.fill: parent; pen: penInput; debug: root.debug; onTapped: btn.tapped() }
    }

    Row {
        id: bar
        anchors.top: parent.top
        anchors.topMargin: 30
        anchors.horizontalCenter: parent.horizontalCenter
        spacing: 22
        Repeater {
            model: root.levels.length
            BigButton {
                width: 230
                label: root.levels[index].name
                selected: root.level === index
                onTapped: root.newMaze(index)
            }
        }
        BigButton { width: 300; label: "New maze"; onTapped: root.newMaze() }
        BigButton { width: 200; label: "Close"; onTapped: root.close() }
    }

    Text {
        id: tip
        anchors.top: bar.bottom
        anchors.topMargin: 18
        anchors.horizontalCenter: parent.horizontalCenter
        font.pixelSize: 36
        text: root.won ? "" : bump.visible ? "Bump! Carry on from the end of your line."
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

        InkLayer {
            id: ink
            objectName: "ink"
            anchors.fill: parent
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
        onTriggered: { ink.cleanRefresh(); doodle.cleanRefresh(); bump.visible = false; }
    }

    // ---- "you did it" -----------------------------------------------------------
    Rectangle {
        visible: root.won
        anchors.horizontalCenter: board.horizontalCenter
        anchors.verticalCenter: board.verticalCenter
        width: 900
        height: 560
        radius: 30
        color: "white"
        border.width: 8
        border.color: "black"
        Column {
            anchors.centerIn: parent
            spacing: 50
            Text {
                anchors.horizontalCenter: parent.horizontalCenter
                text: "You did it!"
                font.pixelSize: 110
                font.bold: true
            }
            BigButton {
                anchors.horizontalCenter: parent.horizontalCenter
                width: 460
                label: "Play again"
                onTapped: root.newMaze()
            }
        }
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
        generate();
    }
}
