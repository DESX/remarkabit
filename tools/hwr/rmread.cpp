// rmread: reads handwriting on the tablet itself (prototype; not deployed, nothing calls it yet).
//
//   rmread MODEL [threads] [pitch] < in > out       MODEL.param and MODEL.bin, from accuscan2ncnn.py
//
// in:  one JSON array of strokes per input line, as chat.send carries them: [[x,y,x,y,...], ...]
// out: one JSON object per input line: {"text": "...", "lines": [{"text", "sure", "w", "ms"}], "ms", "peak_mb"}
//      sure: the lowest probability of any letter on that line, 0 to 1. Low means: let the PC read it.
// pitch: distance of the pad's ruled lines; without it all strokes are one line of writing.
#include <algorithm>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <iostream>
#include <string>
#include <vector>
#include <sys/resource.h>
#include "net.h"

using Stroke = std::vector<float>;
using Strokes = std::vector<Stroke>;
static const int H = 64, MAXW = 1024;  // the network's input height, and the longest line it was trained on
static const float PEN = 0.05f, PAD = 0.08f;  // pen width and margin, as shares of the height

static bool parse(const std::string &s, Strokes &out) {
    int depth = 0;
    for (const char *p = s.c_str(); *p;) {
        if (*p == '[') { if (++depth > 2) return false; if (depth == 2) out.emplace_back(); p++; }
        else if (*p == ']') { if (--depth < 0) return false; p++; }
        else if (strchr(" \t\r\n,", *p)) p++;
        else {
            char *e; float v = strtof(p, &e);
            if (e == p || depth != 2 || !std::isfinite(v) || std::fabs(v) > 1e5f) return false;
            out.back().push_back(v); p = e;
        }
    }
    for (auto &t : out) if (t.size() % 2) return false;
    out.erase(std::remove_if(out.begin(), out.end(), [](const Stroke &t) { return t.empty(); }), out.end());
    return depth == 0;
}

struct Box { float x0 = 1e9, y0 = 1e9, x1 = -1e9, y1 = -1e9;
    void add(const Stroke &s) { for (size_t i = 0; i + 1 < s.size(); i += 2) { x0 = std::min(x0, s[i]); x1 = std::max(x1, s[i]); y0 = std::min(y0, s[i+1]); y1 = std::max(y1, s[i+1]); } } };

// Strokes grouped into written lines. Tall-enough strokes start or join the line whose middle is nearest;
// small ones (dots, commas, crossbars) then go to the nearest line, so an i's dot never makes a line of its own.
static std::vector<Strokes> split(const Strokes &in, float pitch) {
    if (pitch <= 0) return {in};
    struct L { float sum = 0; int n = 0; Strokes s; float mid() const { return sum / n; } };
    std::vector<L> ls;
    std::vector<float> mid(in.size()); std::vector<bool> tall(in.size());
    std::vector<size_t> order(in.size());
    bool any = false;
    for (size_t i = 0; i < in.size(); i++) { Box b; b.add(in[i]); mid[i] = (b.y0 + b.y1) / 2; tall[i] = b.y1 - b.y0 > pitch * 0.2f; any |= tall[i]; order[i] = i; }
    std::stable_sort(order.begin(), order.end(), [&](size_t a, size_t b) { return mid[a] < mid[b]; });
    std::vector<int> at(in.size(), -1);
    for (size_t i : order) if (tall[i] || !any) {
        if (ls.empty() || mid[i] - ls.back().mid() > pitch * 0.55f) ls.emplace_back();
        ls.back().sum += mid[i]; ls.back().n++; at[i] = (int)ls.size() - 1;
    }
    for (size_t i = 0; i < in.size(); i++) {
        if (at[i] < 0) { at[i] = 0; for (size_t k = 1; k < ls.size(); k++) if (std::fabs(ls[k].mid() - mid[i]) < std::fabs(ls[at[i]].mid() - mid[i])) at[i] = (int)k; }
        ls[at[i]].s.push_back(in[i]);
    }
    std::vector<Strokes> out;
    for (auto &l : ls) out.push_back(l.s);
    return out;
}

// One written line, drawn straight at the network's size: paper -1, ink +1, soft edges.
static ncnn::Mat draw(const Strokes &line) {
    Box b; for (auto &s : line) b.add(s);
    float size = std::max({b.y1 - b.y0, (b.x1 - b.x0) / 40, 1e-3f});
    float sy = H * (1 - 2 * PAD) / size, m = H * PAD, sx = sy;
    int w = (int)((b.x1 - b.x0) * sx + 2 * m) + 1;
    if (w > MAXW) { sx *= (MAXW - 2 * m - 1) / ((b.x1 - b.x0) * sx); w = MAXW; }
    w = (w + 3) / 4 * 4;
    ncnn::Mat im(w, H); im.fill(-1.f);
    const float r = PEN * H / 2;
    for (auto &s : line) for (size_t i = 0; i + 1 < s.size(); i += 2) {
        size_t j = i ? i - 2 : i;
        float ax = (s[j] - b.x0) * sx + m, ay = (s[j+1] - b.y0) * sy + m, bx = (s[i] - b.x0) * sx + m, by = (s[i+1] - b.y0) * sy + m;
        float dx = bx - ax, dy = by - ay, d2 = dx * dx + dy * dy;
        int y1 = std::min(H - 1, (int)(std::max(ay, by) + r + 1)), x1 = std::min(w - 1, (int)(std::max(ax, bx) + r + 1));
        for (int y = std::max(0, (int)(std::min(ay, by) - r - 1)); y <= y1; y++) {
            float *row = im.row(y);
            for (int x = std::max(0, (int)(std::min(ax, bx) - r - 1)); x <= x1; x++) {
                float px = x + .5f, py = y + .5f, t = d2 > 0 ? std::min(1.f, std::max(0.f, ((px - ax) * dx + (py - ay) * dy) / d2)) : 0.f;
                float c = r + .5f - std::hypot(px - ax - t * dx, py - ay - t * dy);
                row[x] = std::max(row[x], 2 * std::min(1.f, std::max(0.f, c)) - 1);
            }
        }
    }
    return im;
}

static std::string quote(const std::string &s) { std::string o = "\""; for (char c : s) { if (c == '"' || c == '\\') o += '\\'; o += c; } return o + "\""; }
static double now() { return std::chrono::duration<double, std::milli>(std::chrono::steady_clock::now().time_since_epoch()).count(); }

int main(int argc, char **argv) {
    if (argc < 2) { fprintf(stderr, "usage: rmread MODEL [threads] [pitch] < strokes\n"); return 2; }
    ncnn::Net net;
    net.opt.num_threads = argc > 2 ? atoi(argv[2]) : 2;
    float pitch = argc > 3 ? atof(argv[3]) : 0;
    std::string base = argv[1];
    if (net.load_param((base + ".param").c_str()) || net.load_model((base + ".bin").c_str())) { fprintf(stderr, "rmread: cannot load %s\n", argv[1]); return 1; }
    std::string in;
    while (std::getline(std::cin, in)) {
        Strokes all;
        if (!parse(in, all) || all.empty()) { printf("{\"error\": \"no strokes\"}\n"); fflush(stdout); continue; }
        double start = now(); std::string text, parts;
        for (auto &line : split(all, pitch)) {
            double t0 = now();
            ncnn::Mat im = draw(line), out;
            ncnn::Extractor ex = net.create_extractor();
            ex.input("in", im.reshape(im.w, im.h, 1));
            if (ex.extract("out", out)) { fprintf(stderr, "rmread: out of memory\n"); return 1; }
            std::string got; float sure = 1; int prev = 0;
            for (int t = 0; t < out.h; t++) {
                const float *v = out.row(t); int k = (int)(std::max_element(v, v + out.w) - v);
                if (k && k != prev) { float z = 0; for (int c = 0; c < out.w; c++) z += std::exp(v[c] - v[k]); sure = std::min(sure, 1 / z); got += (char)(31 + k); }
                prev = k;
            }
            char buf[96]; snprintf(buf, sizeof buf, ", \"sure\": %.2f, \"w\": %d, \"ms\": %.0f}", got.empty() ? 0.f : sure, im.w, now() - t0);
            parts += (parts.empty() ? "" : ", ") + ("{\"text\": " + quote(got)) + buf;
            text += (text.empty() || got.empty() ? "" : " ") + got;
        }
        struct rusage u; getrusage(RUSAGE_SELF, &u);
        printf("{\"text\": %s, \"lines\": [%s], \"ms\": %.0f, \"peak_mb\": %.1f}\n", quote(text).c_str(), parts.c_str(), now() - start, u.ru_maxrss / 1024.0);
        fflush(stdout);
    }
}
