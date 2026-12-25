// Shared state for one app's pen input and ink (each app loads its own copy of
// this library from its own resources).
//  - pens: the app's PenInputs (an app may have several, e.g. a board and a
//    signature pad); TapAreas ask them whether the pen is in use.
//  - inks: the app's InkLayers; PenInput asks them to retract palm samples.
//  - sampleId: the id of the pen sample PenInput is delivering right now, so an
//    InkLayer can tag the points it adds with it (0 when none).
.pragma library
var pens = [];
var inks = [];
var sampleId = 0;
var _lastId = 0;
// A new sample id, unique across all of the app's PenInputs.
function nextId() { return ++_lastId; }

function _add(list, x) { if (list.indexOf(x) < 0) list.push(x); }
function _remove(list, x) { const i = list.indexOf(x); if (i >= 0) list.splice(i, 1); }
function add(p) { _add(pens, p); }
function remove(p) { _remove(pens, p); }
function addInk(i) { _add(inks, i); }
function removeInk(i) { _remove(inks, i); }

// Is the pen down, hovering or just used on any of the app's PenInputs?
function near() { return pens.some(p => p.penNear); }

// Is a stroke being drawn right now?
function writing() { return pens.some(p => p.penIsDown); }

// How many ink items the app's InkLayers have in the scene (more = slower frames).
function items() { let n = 0; for (const i of inks) n += i.items; return n; }

// Is (x, y) in `item` inside a palm or finger region right now?
function touchEcho(item, x, y) {
    return pens.some(p => { const q = p.mapFromItem(item, x, y); return p.inPalmRegion(q.x, q.y); });
}

// Remove the ink that came from these pen samples ({id: true}), in every layer.
function retract(ids) {
    let n = 0;
    for (const i of inks) n += i.retract(ids);
    return n;
}
