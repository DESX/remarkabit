// Numbered mazes: maze #N of a given size is always the same maze, because
// the generator is driven by a seeded random number generator instead of
// Math.random(). Do not change the hash, the generator or the order of the
// neighbour checks: that would renumber every maze (and orphan the records).
.pragma library

// FNV-1a over the key's characters: a 32-bit seed.
function seedFor(key, n) {
    const s = key + "#" + n;
    let h = 0x811c9dc5;
    for (let i = 0; i < s.length; i++) {
        h ^= s.charCodeAt(i);
        h = Math.imul(h, 0x01000193) >>> 0;
    }
    return h >>> 0;
}

// mulberry32: small, fast, and identical on every JavaScript engine.
function rng(seed) {
    let a = seed >>> 0;
    return function () {
        a = (a + 0x6D2B79F5) >>> 0;
        let t = a;
        t = Math.imul(t ^ (t >>> 15), t | 1);
        t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
        return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
}

// Depth-first maze. walls[i] bits: 1 = north, 2 = east, 4 = south, 8 = west.
function generate(cols, rows, key, n) {
    const rand = rng(seedFor(key + ":" + cols + "x" + rows, n));
    const count = cols * rows;
    const w = new Array(count).fill(15);
    const seen = new Array(count).fill(false);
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
        const o = options[Math.floor(rand() * options.length)];
        w[c] &= ~o[1];
        w[o[0]] &= ~o[2];
        seen[o[0]] = true;
        stack.push(o[0]);
    }
    return w;
}

// "1:05" (minutes:seconds), or "0:42".
function formatTime(ms) {
    const s = Math.floor(ms / 1000);
    const m = Math.floor(s / 60), r = s % 60;
    return m + ":" + (r < 10 ? "0" : "") + r;
}
