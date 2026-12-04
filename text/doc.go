// Package text extracts the text of PDF pages: glyphs with their geometry,
// words, lines and blocks in reading order, and the plain text in three forms.
//
// The happy path is [Plain] for a whole document and [Extract] or [Page] when
// you want the structure. [NewExtractor] reads the structure tree once and
// serves pages one at a time or all together. [AnalyzeGlyphs] runs the same
// layout analysis on glyphs you supply, without a document, and [JSON] writes
// the language-neutral extraction form that every OnePDF library shares.
//
// Extraction follows the family's Unicode chain: /ToUnicode, then the
// encoding and its glyph names, then the embedded font's cmap, then the
// predefined CMaps, and U+FFFD with the glyph kept as the last resort. There
// is no OCR. Text that a page draws invisibly (render mode 3, OCR layers) is
// included and flagged, and text outside the clip or the page is left out
// unless [WithIncludeClippedAndOffPage] says otherwise.
//
// Extraction interprets the page without annotation appearances. A page that
// shows more glyphs than the document's limit fails with an error matching
// [onepdf.ErrLimit]. Options follow one rule: a WithX() with no argument turns
// on something that is off by default, a WithX(bool) sets something that is on
// by default.
//
// Everything in a result is derived from the file's bytes and the options, so
// the same input gives the same output at any degree of parallelism.
package text
