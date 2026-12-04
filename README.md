# onepdf-go

A pure-Go PDF library: no cgo, no bindings, no WebAssembly. It reads, repairs and decrypts PDFs, reads their structure and
text, interprets pages into a drawing device, and writes, edits, signs, redacts, tags, converts to PDF/A and PDF/UA, and lays
out documents. Files are treated as untrusted: the library is written not to panic or hang on any input, and what it allocates is
bounded by limits you can change. It never runs document code and never touches the network.

```
go get recursiveai.org/go/onepdf
```

Go 1.24 or later.

## Packages

| Import path | What it is for |
|---|---|
| `recursiveai.org/go/onepdf` | Open, repair and decrypt; objects, pages, metadata, outlines, forms, annotations; save, merge, split and page edits; content creation. |
| `.../onepdf/device` | The drawing device the interpreter drives, with the geometry, path, colour and glyph types it passes. |
| `.../onepdf/device/displaylist` | Records, replays and serialises the calls a device receives. |
| `.../onepdf/text` | Text extraction: glyphs, words, lines and blocks in reading order, plain text, the shared JSON form. |
| `.../onepdf/tag` | Tagging an untagged file, and reading and editing structure trees. |
| `.../onepdf/pdfa` | PDF/A checks, preparation, conformance saves and conversion of existing files. |
| `.../onepdf/pdfua` | PDF/UA checks, preparation and conformance saves. |
| `.../onepdf/redact` | Removing content for good. |
| `.../onepdf/sign` | Verifying and writing digital signatures, timestamps and two-phase signing. |
| `.../onepdf/layout` | Laying out documents in code: text, boxes, tables, lists, pages, headers and footers, tagged PDF output. |
| `.../onepdf/layout/hyphen` | Hyphenation patterns for the layout engine. |
| `.../onepdf/fonts` | A nested module with substitute fonts (Liberation, Noto); see *Fonts*. |

Each package has two layers: a short happy path (open, extract, fill, save) built on a low layer you can use directly
(objects, the content-stream interpreter and its device, the writer).

## Examples

The snippets are the examples in `readme_example_test.go`, which `go test` runs. `doc` is an `*onepdf.Document` from
`onepdf.OpenFile(path)` or `onepdf.OpenBytes(data)`; add `onepdf.WithEditing()` to change it.

### Extract text

```go
doc, err := onepdf.OpenFile("letter.pdf")
if err != nil {
	log.Fatal(err)
}
s, err := text.Plain(doc) // reading order; text.Extract gives words, lines and blocks
```

### Fill a form and save

```go
doc, _ := onepdf.OpenFile("form.pdf", onepdf.WithEditing())
err := doc.Form().Fill(map[string]any{"name": "Ada", "agree": true})
err = doc.SaveFile("filled.pdf")
```

### Sign

```go
cred, err := sign.NewCredential(cert, key) // an *x509.Certificate and its RSA or ECDSA key
doc, _ := onepdf.OpenFile("in.pdf", onepdf.WithEditing())
res, err := sign.Sign(doc, out, cred, sign.WithReason("I approve"))

report, err := sign.Verify(signedDoc, sign.WithTrustAnchors(root)) // report.Signatures[i].IsValid
```

### Convert to PDF/A

```go
res, err := pdfa.Convert(ctx, dst, src, size) // PDF/A-2b; res.Changes lists what was repaired
```

### Tag an untagged file

```go
doc, _ := onepdf.OpenFile("in.pdf", onepdf.WithEditing())
pages, _ := text.Extract(doc, text.WithRetainGlyphs(true))
_, err := tag.Tag(doc, pages, func(b tag.BlockInfo) tag.BlockRole {
	if b.BlockIndex == 0 {
		return tag.BlockHeading(1) // you choose every role
	}
	return tag.BlockParagraph()
}, tag.WithLanguage("en"))
```

### Redact

```go
doc, _ := onepdf.OpenFile("in.pdf", onepdf.WithEditing())
res, err := redact.Apply(doc, []redact.Region{{Page: 0, Rect: area}}) // glyphs, paths and pixels under area are gone
err = doc.Save(out)
```

### Lay out a document

```go
fonts := layout.NewFonts()
fonts.Add(fontBytes, layout.FontSpec{Family: "Mono"})
doc := &layout.Document{
	Fonts:        fonts,
	DefaultStyle: layout.TextStyle{Size: 12},
	Sections: []*layout.Section{{
		Size:    layout.A4,
		Margin:  layout.All(layout.Mm(20)),
		Content: layout.Text("Hello from layout."),
	}},
}
_, err := doc.WritePDF(out, layout.WithTitle("Hello"), layout.WithLanguage("en"))
```

The PDF is tagged by default. `layout.WithSaveOptions` takes the save options of the core package, so a PDF/A or PDF/UA file
is `layout.WithSaveOptions(pdfa.WithPDFA())` or `layout.WithSaveOptions(pdfua.WithPDFUA())`.

## Fonts

A font the file does not embed is drawn, and a stand-in is embedded on request, from a *font provider*. There are three
sources, asked in this order:

1. the document's own provider (`doc.SetFontProvider`);
2. the providers registered for the process (`onepdf.RegisterFontProvider`, or `fonts.Register()` from the
   `recursiveai.org/go/onepdf/fonts` module, which carries Liberation, Noto Sans Math and Noto Sans Symbols);
3. the fonts installed on the machine, **only if you ask**: `onepdf.OpenFile(path, onepdf.WithSystemFonts())`.

**Installed fonts are off by default**, so the same file gives the same output on every machine. `WithSystemFonts()`
turns them on for one document (`doc.SystemFonts()` reports it); the library then reads the platform's font directories and
the ones listed in `ONEPDF_FONT_DIRS`, and nothing else. `onepdf.SystemFontProvider(dirs...)` gives the same lookup as a
provider you can register or hand to one call.

## Performance

Each row times the same workload on the same file, after checking that every library produced the same answer (page counts,
extracted text, a reopened output). Where a pure-Go library can do the row, onepdf is compared with the fastest one; where none
can, with the C# library of the same family (RecursiveAI.OnePdf 1.26.0). Ratios below 1 mean onepdf is faster. Time is the
median of six runs; allocations are per operation.

| Row | onepdf | fastest pure-Go competitor | onepdf / Go | C# 1.26.0 | onepdf / C# | allocs (onepdf / competitor) |
|---|---:|---|---:|---:|---:|---:|
| Open, 1 page | 2.8 µs | ledongthuc/pdf 6.0 µs | 0.47 | 4.7 µs | 0.60 | 37 / 123 |
| Open, 1,000 pages | 268.5 µs | ledongthuc/pdf 466.2 µs | 0.58 | 1.41 ms | 0.19 | 53 / 11,881 |
| Open, needs repair | 13.4 µs | pdfcpu 102.2 µs | 0.13 | | | 201 / 853 |
| Read Info, XMP and page count, 300 pages | 90.4 µs | pdfcpu 8.57 ms | 0.01 | 397.3 µs | 0.23 | 324 / 78,356 |
| Read every object, 300 pages | 5.27 ms | pdfcpu 11.30 ms | 0.47 | | | 15,416 / 52,892 |
| Read every object, 1,000 pages | 8.12 ms | pdfcpu 20.80 ms | 0.39 | | | 50,686 / 167,419 |
| Interpret, 5,000-path page | 3.03 ms | none | | 3.68 ms | 0.82 | 129 |
| Interpret, dense text page | 596.8 µs | none | | 1.11 ms | 0.54 | 750 |
| Save, 300 pages | 1.41 ms | pdfcpu 14.30 ms | 0.10 | | | 16,717 / 71,730 |
| Incremental save | 24.8 µs | none | | | | 107 |
| Encrypt (AES-256 save) | 4.19 ms | pdfcpu 7.45 ms | 0.56 | | | 19,449 / 69,714 |
| Merge 100 documents | 5.84 ms | pdfcpu 11.59 ms | 0.50 | | | 75,461 / 105,914 |
| Split, 300 pages | 15.83 ms | pdfcpu 65.28 ms | 0.24 | | | 76,762 / 346,008 |
| Rotate every page | 1.62 ms | pdfcpu 10.63 ms | 0.15 | | | 17,688 / 193,652 |
| Import 100 pages | 1.17 ms | pdfcpu 9.61 ms | 0.12 | | | 14,772 / 99,199 |
| Fill 100 form fields | 1.24 ms | pdfcpu 4.94 ms | 0.25 | | | 12,507 / 40,405 |
| Flatten 100 form fields | 1.30 ms | none | | | | 13,078 |
| Sign | 1.12 ms | digitorus/pdfsign 1.52 ms | 0.74 | | | 782 / 515 |
| Verify a signature | 265.6 µs | digitorus/pdfsign 394.2 µs | 0.67 | 1.10 ms | 0.24 | 374 / 716 |
| Convert to PDF/A | 661.5 µs | none | | 1.01 ms | 0.65 | 2,077 |

No pure-Go library appends an incremental update to an edited document, flattens forms, converts to PDF/A, decrypts AES-256 for
extraction, or returns words with bounds, so those rows are timed alone or against C#. Competitors that fail a row's check are
listed as not applicable in the benchmark module's `results/table.md` rather than timed.

### Text extraction

| Row | onepdf | fastest pure-Go competitor | onepdf / Go | C# 1.26.0 | onepdf / C# | allocs (onepdf / competitor) |
|---|---:|---|---:|---:|---:|---:|
| Plain text, content order, 300 pages | 71.10 ms | dslipak/pdf 127.56 ms | 0.56 | | | 52,905 / 3,077,914 |
| Plain text, reading order, 300 pages | 156.35 ms | none | | 178.63 ms | 0.88 | 156,209 |
| Words with positions, 300 pages | 151.34 ms | none | | 237.22 ms | 0.64 | 153,777 |
| Plain text, reading order, 300 pages, 4 workers | 45.24 ms | none | | 53.58 ms | 0.84 | 156,607 |
| Plain text, 100 CJK pages (Type 0 font, predefined CMap) | 64.84 ms | none | | | | 606,711 |
| Plain text, AES-256, 300 pages | 157.04 ms | none | | | | 158,317 |

The pure-Go competitors (ledongthuc/pdf, dslipak/pdf) return text in content order with no reading-order analysis, so the
content-order row is the like-for-like comparison with them; on the reading-order rows onepdf does more work than they do and
is compared with C#. Neither competitor extracts the CJK file (ledongthuc fails, dslipak returns the wrong characters) or opens the
AES-256 file. C# is the floor for words and the parallel row; its words time varied between 186 and 237 ms across runs on the same
machine, so that ratio is the least stable one here.

### Layout

The same documents laid out by onepdf's layout engine and by go-pdf/fpdf, signintech/gopdf and johnfercher/maroto: an invoice, a
50-page report (tables, headers, footers), a 10,000-row table, a 500-page justified book, and 32 invoices at once. Every engine
embeds the same font, Liberation Sans Regular, in regular weight only, and each render parses and embeds it. Only onepdf shapes
text (ligatures, kerning, bidirectional and complex scripts) and writes a tagged structure tree; the others place glyphs by
advance width and write an untagged file. The onepdf column is the default, tagged output; the last column is the same layout
with tagging switched off, shown for information.

| Row | onepdf (tagged) | fastest competitor | onepdf / competitor | allocs (onepdf / competitor) | onepdf, untagged |
|---|---:|---|---:|---:|---:|
| Invoice, 1 page | 1.40 ms | gopdf 2.25 ms | 0.62 | 4,328 / 7,783 | 1.14 ms |
| Report, 50 pages | 21.44 ms | fpdf 21.24 ms | **1.01** | 122,722 / 193,766 | 17.16 ms |
| Table, 10,000 rows | 65.87 ms | fpdf 73.64 ms | 0.89 | 539,893 / 654,848 | 44.65 ms |
| Book, 500 pages | 76.49 ms | maroto 157.35 ms | 0.49 | 168,950 / 2,585,709 | 73.27 ms |
| 32 invoices at once | 11.92 ms | gopdf 16.06 ms | 0.74 | 138,804 / 249,349 | 9.84 ms |

The report and the table are close to fpdf, so those two rows were run a second time in the same session: the report took
23.30 ms against fpdf's 20.86 ms (1.12) and the table 67.83 ms against 63.26 ms (1.07). With tagging on, onepdf is level with fpdf to 12% behind on the report and between 11% ahead and 7% behind on the table, so
those two rows are a tie within the noise of this machine; untagged it is ahead of fpdf on both (report 0.81 to 0.83, table 0.61
to 0.71). Tagging writes the structure tree, marked-content sequences and a parent tree, which is where the difference goes.

**Method.** AMD Ryzen 9 7950X3D (16 cores, 32 threads), Linux, Go 1.26.8, .NET 10, an otherwise idle machine (load average
at most 2.3 during the runs), `GOMAXPROCS=8`, `-benchtime=1s -count=6`, reporting medians. The C# library runs on the same
files with 8 processors. The inputs are generated from fixed seeds; the harness, the competitors' versions and how to rerun it
are in [`bench/README.md`](bench/README.md).

Licensed under MIT OR Apache-2.0, (c) Recursive AI, LLC.
