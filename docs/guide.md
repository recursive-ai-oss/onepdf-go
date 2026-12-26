# onepdf: guide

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
| `.../onepdf/redact` | Removing what is drawn in given areas of a page. |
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
res, err := redact.Apply(doc, []redact.Region{{Page: 0, Rect: area}}) // removes glyphs, paths and pixels under area from the page; see below for what stays
err = doc.Save(out)
```

#### What redaction leaves in the file

**Known problem in 1.0.0 to 1.0.3.** `redact` cleans the page content, but the removed text can still be in these places
of the saved file. The ways around were run on test files with all four versions; use them on a document opened with
`WithEditing`, before `Save`. They are no proof that a particular file is clean, so search the saved file again before
you pass it on, not only its page text.

| What stays | Way around |
|---|---|
| The XFA copy of a form, for example in the IRS Form W-9 | `doc.Catalog().Dict("AcroForm").Delete("XFA")` and `doc.Catalog().Delete("NeedsRendering")`, if the file has a form |
| Tagged content in a form XObject; tags of removed links, fields and attachments; tag titles | Search for the text first, then `tag.Remove(doc)`, then `redact.Apply`: without tags the reading order can change and a phrase may not be found. The file loses its structure for screen readers |
| Tooltip, choices and attached file of annotations kept with `WithKeepAnnotations` | Don't keep them: removing is the default |
| Other widgets of a cleared field, also on other pages | Add a region over every widget of the field |
| Scripts on bookmarks, even with `WithRemoveJavaScript` | `doc.Catalog().Delete("Outlines")`, which removes all bookmarks |
| Document properties (title, subject, author, keywords), unless you name the text | `redact.WithMetadataTerms("the text")` clears every property that contains it |
| XMP values written with entities (`Smith &amp; Co`) | `doc.Catalog().Delete("Metadata")` |
| A page's `/PieceInfo` and `/Metadata` | Delete both from each page's `Dict()` |
| `/PieceInfo` of a form XObject | None tested |

A damaged file whose page tree is lost can open with no pages. `redact.ApplyAnnotations` then does nothing and reports no
error, so check the page count.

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
