# Can the tablet read handwriting by itself?

2026-12-24. Measured on public handwriting only; the tablet was not touched and no private writing was used.

**Short answer: it can, but not well enough to replace the PC.** A 4.8 MB reader fits: about 1 second for half
a line, 2 seconds for a full one on one of the tablet's two cores (estimated), and some 50 to 90 MB of memory while it works. On clear, plain English it got about 1
word in 8 wrong where today's reader, Claude, got none; on hard lines every second word against 1 in 30.

**Recommendation: a quick draft on the tablet, with the PC correcting it.** The draft shows what the tablet
made of each line while you write; what is typed into a Claude tab stays the PC's reading. The draft itself
goes to an agent only when you tap it to say it is right, for example when the PC's reading fails or takes long.
Reading everything on the tablet is not worth it today: the message goes to an agent on the PC anyway, so the PC
has to be reachable, and a wrong word in an instruction costs more than the seconds saved.

## Every step from pen to action, today

| Step | Where it runs | Code |
|---|---|---|
| Pen position, pressure and tip, read from the digitizer | tablet | `link/cmd/rmlink-agent/penstream.go` |
| Telling pen from palm | tablet | `lib/ink` (`PenInput`) |
| Ink on the screen | tablet | `lib/ink` (`InkLayer`) |
| Strokes, draft of the pad, undo, dragging in Diagram | tablet | `apps/chat`, `apps/diagram` |
| Record of the last pen events, for finding faults | tablet, never sent | `link/cmd/rmlink-agent/inkrec.go` |
| Send: strokes as numbers, encrypted | tablet to PC, through Cloudflare, which cannot read them | `rmlink-agent/apps.go`, `link/internal/wire` |
| Strokes drawn as a picture | PC | `rmlink-bridge/chat.go`, `render` |
| **Picture to text** | **Anthropic's servers**, called by the PC (`claude -p --model sonnet`) | `rmlink-bridge/chat.go`, `transcribe` |
| Typing the text into the tab, checks, following the reply | PC | `link/internal/tabs` |
| The agent's work | PC and Anthropic's servers | Claude Code |
| Reply on the screen, pages, answering a question by tapping | tablet, content from the PC | `apps/chat` |
| Sketches in Draw mode and Diagram strokes | kept as strokes on the PC; no reading | `rmlink-bridge/diagram.go`, `shared.go` |

So everything you feel while writing is already on the tablet. Only the reading and what follows it is not. Note that
the reading is not done by the PC itself either: the picture of the writing goes from the PC to Anthropic.

## What reMarkable's own conversion does

It needs Wi-Fi and a reMarkable account, says reMarkable's help page
([published 2026-11-12](https://support.remarkable.com/articles/Knowledge/Convert-handwritten-notes-into-text)); the page does
not say where the reading happens. The strongest evidence that it is a server: rmfakecloud, which stands in for reMarkable's
cloud, has to provide the conversion itself and does so by calling MyScript's cloud, `cloud.myscript.com`
([its settings](https://ddvk.github.io/rmfakecloud/install/configuration/), read 2026-12-24; code `internal/hwr/client.go`).
There is therefore no reader on the tablet that our apps could borrow.

## Readers that could run on the tablet

The reMarkable 2 has two Cortex-A7 cores at 1.2 GHz
([CNX Software, 2020-03-18](https://www.cnx-software.com/2020/03/18/remarkable-2-is-a-399-e-paper-tablet-with-pressure-sensitive-pen/),
which names the i.MX 7Dual as the likely chip) and 1 GB of memory shared with xochitl.

| Reader | Reads | Weights | Licence | Tried |
|---|---|---|---|---|
| [AccuScan](https://github.com/shashank11yadav/AccuScan) (2026-12-22) | drawn line | 4.8 MB | MIT; trained on GNHK (CC BY 4.0) and open fonts | yes, **chosen** |
| [PP-OCRv6 small](https://huggingface.co/PaddlePaddle/PP-OCRv6_small_rec_onnx), and tiny | drawn line | 21 MB, 4.5 MB | Apache 2.0 | yes |
| [Rnote handwriting model](https://github.com/anyhowfeel/rnote-handwriting-model) v1 (2026-12-11), PP-OCRv6 small trained further on BRUSH | drawn line | 21 MB | unclear, see below | yes |
| [OnlineHTR](https://github.com/PellelNitram/OnlineHTR) (weights 2024-05), after Google's 2019 design | strokes | 1 MB | code MIT; trained on IAM-OnDB, which is for non-commercial research | yes |
| [InkCommons](https://huggingface.co/InkCommons/inkcommons-recognition-preview) M2.10 (2026-12) | strokes | 1 MB + 2.6 MB letter model | MIT | yes |
| [Google's reader](https://arxiv.org/abs/1902.10525) (2019), sold as ML Kit Digital Ink | strokes | about 20 MB a language | closed, [Android and iOS only](https://developers.google.com/ml-kit/vision/digital-ink-recognition/android) | cannot run here |
| MyScript iink | strokes | not found | commercial; its platform pages could not be opened on 2026-12-24, and nothing found names 32-bit ARM Linux | no |

Reading strokes instead of pictures should be better: Google reports 4.0% wrong characters on IAM-OnDB for the 2019 design with
language models, 5.9% without (Table 3). But no freely available stroke reader found here comes near that on other people's writing.

**Runtimes for 32-bit ARM.** ncnn was used: it builds as one static program, has hand-written code for this processor, and publishes
timings measured on an i.MX7 Dual ([its benchmark page](https://github.com/Tencent/ncnn/blob/master/benchmark/README.md), release
2026-10-20). ONNX Runtime lists ARM32v7 as buildable, and "experimental" in places
([build page](https://onnxruntime.ai/docs/build/inferencing.html), read 2026-12-24), with no ready-made file from Microsoft found.
LiteRT (TFLite) documents a 32-bit ARM build ([page](https://developers.google.com/edge/litert/build/arm), read 2026-12-24);
no good reader in its format turned up. Plain C or Go would work but be slower than ncnn.

**Data for training our own.** IAM-OnDB (registration) and [BRUSH](https://github.com/brownvc/decoupled-style-descriptors) are both
non-commercial only. BRUSH adds that models trained on it may not be released under Apache or MIT; the Rnote model is under
Apache 2.0 and says the authors gave permission. The two statements conflict, so that model is not chosen here.
GNHK (CC BY 4.0) is free but is photographs, not strokes.

## Measured: how well they read

Wrong words, ignoring case and punctuation; in brackets, counting them. Smaller is better.

| Reader | Plain English, 13 lines (51 words) | Hard lines, BRUSH (first 60; 150 words) | BRUSH, 200 lines (511 words) |
|---|---|---|---|
| **Claude Sonnet, as today** | **0%** (0%) | **3%** (9%) | not run |
| AccuScan | 12% (14%) | 54% (63%) | 58% (69%) |
| PP-OCRv6 small | 22% (24%) | 36% (45%) | 44% (55%) |
| Rnote model | 24% (28%) | 24% (37%), partly its own training data | 32% (42%), same |
| PP-OCRv6 tiny | 49% (53%) | 52% (64%) | 61% (74%) |
| OnlineHTR | 18% (22%), probably its own training data | | 80% (93%), first 100 lines |
| InkCommons | 78% (84%) | | 106% (119%) |

How to read this:
- The 13 plain lines are the IAM-OnDB samples in [handwriting-synthesis](https://github.com/sjvasquez/handwriting-synthesis). 51 words
  is a small test: one word is 2 points. They are public, so Claude may have seen them in training.
- BRUSH is deliberately hard: odd words, symbols and capitals ("Monk. SHILLING*"). Your messages are likely nearer the first column, but
  they also hold names, file names and commands, which small readers get wrong. **Your own handwriting was not measured.**
- None of the small readers used a dictionary, except InkCommons, which used its own letter model. Over 100% means more edits than words.
  InkCommons' own page reports 23% wrong characters for the one person it was tuned on; my stroke timing for it was made up, which may cost it something.
- Claude was asked for 10 lines per picture, one answer per line; the bridge sends one message and asks for joined sentences.

## Measured: speed and memory

`tools/hwr/rmread.cpp` with AccuScan's network runs as a real ARMv7 program under `qemu-arm` (Cortex-A7 mode). An emulator's time is not
the tablet's, so ncnn's reference networks were run in the same way, whose times on an i.MX7 Dual (Cortex-A7, 1.0 GHz) are published.
One thread:

| Reference network | Emulated, CPU s | Published on the i.MX7 Dual, s | Real s per emulated s |
|---|---|---|---|
| squeezenet | 4.36 | 0.409 | 0.094 |
| mobilenet | 10.61 | 0.708 | 0.067 |
| mobilenet_v3 | 5.50 | 0.408 | 0.074 |
| resnet18 | 16.79 | 1.247 | 0.074 |

With 0.067 to 0.094 (all **estimates**, never run on a tablet; one core at 1.0 GHz):

| Reader | Emulated, CPU s | Estimated on the tablet |
|---|---|---|
| AccuScan, half a line (512 px wide at the network's 64 px height) | 13.2 | 0.9 to 1.2 s |
| **AccuScan, a full line of the pad (1024 px)** | 25.9 | **1.7 to 2.4 s** |
| PP-OCRv6 small or Rnote, full line (960 px at 48 px) | 50.7 | 3.4 to 4.8 s |
| PP-OCRv6 tiny, full line | 10.2 | 0.7 to 1.0 s |

- Two threads made the published networks 1.7 to 1.9 times faster, and the tablet's clock is 1.2 GHz, not 1.0. Against that, xochitl
  needs time too, and AccuScan's LSTM layers are not in any reference network. So the draft should use one core at low priority,
  and read each line while the next one is being written.
- Memory of `rmread` in the emulator: 45 MB with the network loaded, 47 to 78 MB at its peak on lines 280 to 740 px wide. An empty
  program under the emulator takes 5 MB of that. A full line was not measured; expect up to 90 MB.
- On disk: 3.6 MB program (static, needs nothing on the tablet) and 8.1 MB network.
- Claude took 7 to 10 seconds for a picture of 10 lines, on the PC.

## The three choices

| | For | Against |
|---|---|---|
| All on the tablet | no picture of the writing goes to Anthropic; free; works without a link | about 1 word in 8 wrong at best; the text goes to an agent on the PC anyway |
| **Draft on the tablet, PC corrects** | you see each line read 1 to 3 s after writing it, and a badly formed word can be rewritten before Send; something to send when the PC's reading fails | more to build and keep working; two readings can differ |
| As it is | nothing to do; the best reading | nothing to see until after Send |

If keeping writing away from Anthropic is the wish, there is a fourth way that was not tested: a larger open reader on this PC. That has far more
room than the tablet. The text itself still goes to Anthropic, because the agent is Claude.

## The prototype

`rmread` reads strokes in exactly the form pen chat sends them, splits them into written lines, and answers with text, how sure it is of
its least certain letter, and the time taken. **Nothing uses it yet and it is not on the tablet.** What was checked: the
converted network gives the same letters as the original on a test picture; the ARM program read all 13 plain lines like the PC version, except one word
more wrong (7 of 51 instead of 6); two pages of four lines each, written 130 px apart like the pad's ruling, were split into the right lines; bad input gives an
error, not a crash. Slanting or crowded lines were not tried.

"Sure" helps only partly: misread lines scored 0.41 to 0.67 but one 0.99, right ones 0.64 to 0.99. It can mark doubtful lines but cannot decide that the PC
is not needed.

Next steps, in this order:
1. Read the user's own writing with it, on this PC only, and count the errors. That decides whether the draft is worth showing.
2. If at most about 1 word in 8 is wrong: have `rmlink-agent` start `rmread` on demand (`nice 19`, one thread, stopped after a minute unused)
   and answer a local `chat.draft` call; pen chat shows the draft in small grey text above the pad.
3. On the tablet, measure the time, the memory left for xochitl and whether ink still follows the pen while it reads.
4. If it is not good enough: train AccuScan's network further on stroke-drawn lines. Corrections from the PC's readings are the best material, and stay here.

## Repeating this

Nothing downloaded is in the repo; the public repo holds only our own code. In a folder DIR (here `~/.cache/remarkabit/hwr`):
`accuscan/model.onnx` from AccuScan's `web/public/models`; `ppocr6small/`, `ppocr6tiny/` and `brush3/` with `inference.onnx` and `.yml` from the links above;
`dl/brush/x/BRUSH` unpacked; `dl/iam/style-*-{strokes,chars}.npy` from handwriting-synthesis; OnlineHTR's weights as `dl/onlinehtr/weights.npz`
(the checkpoint's LSTM and linear arrays) and `alphabet.json`. BRUSH files are Python pickles; `eval.py` refuses anything in them but numpy arrays.

```
python tools/hwr/accuscan2ncnn.py DIR/accuscan/model.onnx DIR/conv/acc
python tools/hwr/eval.py --home DIR --set iam --models accuscan-ncnn,small --show 13
remote --pull .tools/hwr/target/out 'bash tools/hwr/build.sh'      # ARM program and speed ratios, 2 minutes plus the queue
qemu-arm-static -cpu cortex-a7 rmread DIR/conv/acc 1 130 < strokes.jsonl
```

`build.sh` needs in `.tools/hwr`: Arm's GNU toolchain 13.3 for `arm-none-linux-gnueabihf` (`armgcc.tar.xz`), ncnn 20261020 (`ncnn.tgz`), Ubuntu's
`qemu-arm-static`, and `models/`: `acc.param` and `.bin` as above, plus Rnote's and PP-OCRv6 tiny's models converted with `pnnx` for sizes 320 and 640
(`b3.ncnn.*`, `tiny.ncnn.*`).

