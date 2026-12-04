# onepdf benchmarks

A separate module (`recursiveai.org/go/onepdf/bench`) that times onepdf against the pure-Go PDF libraries and, where no Go library does the job, against the C# library of the same family. It reaches the library through `replace ../`, so the library's own `go.mod` stays free of every competitor.

```
bench/run.sh                      # build, generate inputs, check, time, write results/
COUNT=6 bench/run.sh              # benchstat-sized runs
ROWS='Open|Text' bench/run.sh     # only the rows whose benchmark name matches
```

`run.sh` resolves every path from its own directory and keeps its caches under `bench/.cache`, so it runs the same on a machine that has no git. It needs Go 1.26 (the competitors require it) and, for the C# floor rows, a .NET 10 SDK. It writes:

| File | Content |
|---|---|
| `results/machine.txt` | CPU, cores, Go version, load and memory before, during (every 15 s) and after the run |
| `results/correctness.txt` | the one-iteration pass that checks every row |
| `results/bench.txt`, `benchstat.txt` | `go test -bench` output, for `benchstat` |
| `results/csharp.json`, `csharp.txt` | the C# reference's medians for the floor rows |
| `results/table.md` | onepdf against the best Go competitor per row, and against C# where there is none |

Numbers from a run on a shared machine are indicative. Publishable rows need an otherwise idle machine and at least six runs.

## Inputs

`go run ./cmd/gen -out inputs` writes every workload from fixed seeds with a small PDF writer of its own, so the content is byte-identical on every machine and no library under test decides what the files say. They are not committed. The Flate compression of the streams, the AES-256 copy and the signed copy are written with onepdf, the way any user would.

| File | Content |
|---|---|
| `small.pdf`, `pages1000.pdf`, `broken.pdf` | one page; 1,000 short pages; three pages with a wrong `startxref`, which a reader has to repair by scanning |
| `metadata.pdf` | `text300.pdf` with an Info dictionary (title, author, subject, keywords, creator, producer, dates) and an XMP packet that repeats the title and the author |
| `text300.pdf`, `aes256.pdf` | 300 born-digital pages of 40 lines; the same document encrypted with AES-256 (empty user password) |
| `cjk.pdf` | 100 pages of Han text in a Type 0 font with a predefined CMap and `/ToUnicode` |
| `vector.pdf`, `textpage.pdf` | a map-like page of 5,000 paths; a dense page of 70 kerned lines |
| `form.pdf` | 100 text fields without appearance streams |
| `part000.pdf` … `part099.pdf` | 100 three-page documents to merge |
| `signed.pdf`, `signer.der` | `text300.pdf` signed under a throwaway root, and that root, for the C# verify row |

The layout rows build the same documents (an invoice, a 50-page report, a 10,000-row table, a 500-page book, and 32 invoices at once) with onepdf's layout engine drawing into its streaming writer, and with fpdf, gopdf and maroto. Every engine embeds the same font, Liberation Sans Regular (SIL OFL 1.1, `../fonts/data/LiberationSans-Regular.ttf`, the face onepdf's layout uses by default), and uses regular weight throughout, headings included, so no engine needs a second face. The font file is read once per process; each render then parses and embeds it, which is part of the timed work. Each engine goes through its own TrueType route: onepdf's font registry, fpdf's UTF-8 route (`AddUTF8FontFromBytes`), gopdf's `AddTTFFontData` and maroto's custom-font route (`WithCustomFonts` with an `entity.CustomFont` of the same bytes). `BENCH_FONT` points all four at another file. The onepdf row shapes text and embeds a font subset; the others do not shape.

## What a row checks before it is timed

Each benchmark runs once with the check before the timer starts, and a library whose answer differs is not timed:

- Page counts equal the generator's.
- Extracted text equals the generator's words after all white space is removed (a competitor needs at least 99 % of the characters).
- Words with positions: the count equals the generator's.
- Metadata: the page count, and the Info and XMP title and author, equal the generator's.
- Every writer's output (save, merge, rotate, import, encrypt, fill, flatten, sign, convert, layout) is opened again with onepdf and checked: page count, rotation, encryption, field values, signature validity, or the text on the last page.
- Layout outputs must have a page count within a factor of two of onepdf's, since engines flow text differently.

A row a library cannot do is marked n/a with the reason, printed as an `NA` line and listed in `results/table.md`. The reasons are specific (no flatten, no incremental save, text does not match), and none is a wish to avoid a row.

## The C# floor

`reference/` is a .NET console over the published `RecursiveAI.OnePdf` 1.26.0 packages, public API only, with a lock file. It times the same workloads on the same files at the same parallelism (`BENCH_PAR`, `DOTNET_PROCESSOR_COUNT`) and writes medians to JSON. Rows with no pure-Go competitor (words with positions, parallel extraction, interpretation, PDF/A conversion, signature verification) are judged against it.

## Competitors

pdfcpu, ledongthuc/pdf, dslipak/pdf, go-pdf/fpdf, signintech/gopdf, johnfercher/maroto and digitorus/pdfsign, at the versions in `go.mod`, used only through their documented APIs.

## Fuzz campaign

`tools/fuzz/campaign.sh <list-file> <minutes>` runs the targets of a list (`tools/fuzz/targets.txt`, regenerated by `tools/fuzz/targets.sh`), several at a time, and writes a summary and a copy of every crashing input.
