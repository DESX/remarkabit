// Shows a handwritten name saved by SignaturePad, scaled to fit.
// sig: { w, h, s: [[x0, y0, x1, y1, ...], ...] } in the pad's pixels.
import QtQuick

Canvas {
    id: view
    property var sig: null
    property real lineWidth: 4
    onSigChanged: requestPaint()
    onWidthChanged: requestPaint()
    onHeightChanged: requestPaint()
    onPaint: {
        const ctx = getContext("2d");
        ctx.reset();
        if (!sig || !sig.s || sig.s.length === 0) return;
        // Fit the ink's own bounding box, so a small name still reads well.
        let x0 = 1e9, y0 = 1e9, x1 = -1e9, y1 = -1e9;
        for (const st of sig.s) for (let i = 0; i + 1 < st.length; i += 2) {
            x0 = Math.min(x0, st[i]); x1 = Math.max(x1, st[i]);
            y0 = Math.min(y0, st[i + 1]); y1 = Math.max(y1, st[i + 1]);
        }
        const pad = lineWidth;
        const bw = Math.max(x1 - x0, 1), bh = Math.max(y1 - y0, 1);
        const k = Math.min((width - 2 * pad) / bw, (height - 2 * pad) / bh, 1.5);
        const dx = (width - bw * k) / 2 - x0 * k, dy = (height - bh * k) / 2 - y0 * k;
        ctx.strokeStyle = "black";
        ctx.fillStyle = "black";
        ctx.lineWidth = lineWidth;
        ctx.lineCap = "round";
        ctx.lineJoin = "round";
        for (const st of sig.s) {
            if (st.length < 2) continue;
            if (st.length === 2) {
                ctx.beginPath();
                ctx.arc(st[0] * k + dx, st[1] * k + dy, lineWidth / 2, 0, 2 * Math.PI);
                ctx.fill();
                continue;
            }
            ctx.beginPath();
            ctx.moveTo(st[0] * k + dx, st[1] * k + dy);
            for (let i = 2; i + 1 < st.length; i += 2) ctx.lineTo(st[i] * k + dx, st[i + 1] * k + dy);
            ctx.stroke();
        }
    }
}
