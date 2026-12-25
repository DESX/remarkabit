# Can the tablet read handwriting by itself?

2026-12-24. Measured on public handwriting only; the tablet was not touched and no private writing was used.

**Short answer: it can, but not well enough to replace the PC.** @SHORT@

**Recommendation: a quick draft on the tablet, with the PC correcting it.** The draft shows what the tablet
made of each line while you write; what is typed into a Claude tab stays the PC's reading. The draft goes to
an agent only when you tap it to say it is right, for example when the PC cannot be reached.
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

@SPEED@
