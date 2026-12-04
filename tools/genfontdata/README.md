# genfontdata

Generates the tables in `internal/fontdata` from public data. Run it from the repository root with Python 3
(standard library only), then format the Go output:

    tar xf Core14_AFMs.tar -C afm/
    python3 tools/genfontdata/afm2json.py afm/ > core14-widths.json
    python3 tools/genfontdata/gen.py --spec iso32000-1.txt --agl agl-aglfn/ --cmaps cmap-resources/ \
        --core14 core14-widths.json --cff 5176.txt --out internal/fontdata
    gofmt -w internal/fontdata

Inputs, all downloaded once:

- `iso32000-1.txt`: the text of ISO 32000-1 (`pdftotext` of the PDF Association's copy); Annex D gives the Latin, Expert,
  Symbol and ZapfDingbats encodings.
- `agl-aglfn/`: `glyphlist.txt` and `zapfdingbats.txt` from https://github.com/adobe-type-tools/agl-aglfn (BSD-3-Clause).
- `cmap-resources/`: https://github.com/adobe-type-tools/cmap-resources (BSD-3-Clause), unpacked.
- `core14-widths.json`: the advance widths of Adobe's Core 14 AFM files by glyph name and by built-in code, written by
  `afm2json.py` from the unpacked AFM files (Adobe's `Core14_AFMs.tar`).
- `5176.txt`: `pdftotext -layout` of Adobe Technical Note 5176 (CFF); appendices A to C give the standard strings,
  the predefined encodings and the Expert charsets.

The generator is deterministic: the same inputs give the same bytes. The notices for the data are in
`THIRD-PARTY-NOTICES.md`.
