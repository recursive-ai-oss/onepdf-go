# onepdf

[Website](https://recursiveai.org/onepdf/) · [Docs](https://recursiveai.org/onepdf/go/docs/) · [Cookbook](https://recursiveai.org/onepdf/go/cookbook/)

> [!WARNING]
> **Don't rely on `IsValid` for PDFs you receive.** In versions 1.0.0 and 1.0.1, it can be true for a PDF that was changed after it was signed. Until a fixed version is out, check PDFs from other people with another tool. Signing PDFs is not affected.

**Read, edit, sign and create PDFs in pure Go.** One library opens and repairs files, extracts text in reading order,
fills forms, signs, redacts, tags, converts to PDF/A and PDF/UA, and lays out new documents in code, with no cgo and no
converters to install. Files are treated as untrusted: it is written not to panic or hang on any input, and what it
allocates is bounded by limits you can change.

```go
doc, err := onepdf.OpenFile("form.pdf", onepdf.WithEditing())
if err != nil {
	log.Fatal(err)
}
err = doc.Form().Fill(map[string]any{"name": "Ada", "agree": true})
err = doc.SaveFile("filled.pdf")

s, err := text.Plain(doc) // the text, in reading order
```

```
go get recursiveai.org/go/onepdf
```

Go 1.24 or newer.

## Why onepdf

- **Everything in one pure-Go module.** Parse, repair, decrypt, extract, edit, sign, redact, tag and convert to PDF/A and
  PDF/UA, and generate tagged PDF from a layout engine; the alternatives cover a slice each.
- **Fast.** Saving a 300-page file takes 1.3 ms against pdfcpu's 13.8 ms; reading its metadata, 90 us against 8.6 ms;
  laying out a 50-page report, 14 ms against fpdf's 20 ms. Every row, the rows with no pure-Go competitor, and the method are in
  [Performance](docs/performance.md).
- **Safe on hostile files.** It never runs document code and never touches the network; limits bound memory and work.
- **Same output on every machine.** Installed fonts are used only if you ask, so a file renders the same everywhere.

## More

- [Guide](docs/guide.md): packages, examples for text, forms, signing, PDF/A, tagging, redaction and layout, fonts
- [Performance](docs/performance.md)
- API reference: `go doc recursiveai.org/go/onepdf` and [pkg.go.dev](https://pkg.go.dev/recursiveai.org/go/onepdf)

## Licence

Licensed under MIT OR Apache-2.0, (c) Recursive AI, LLC.
