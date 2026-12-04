// Package layout lays out documents: styled text shaped with onefont, boxes,
// columns, rows, layers, lists and tables, split over pages with keep rules,
// widow and orphan control, repeated headers and footers and page numbers.
// It decides where everything goes and draws it onto a [Canvas]. [Document.WritePDF]
// and [Document.PDF] are the short way to a PDF file; [Document.Render] and
// [Document.RenderPDF] are the low layer, for a canvas or a writer of your own.
//
// # Writing a PDF
//
// WritePDF streams a tagged PDF to an io.Writer, one page at a time, and PDF
// returns the same file as an editable [onepdf.Document] for what only the core
// can do to a finished file: signing, page operations, a conformance save,
// encryption. Both take [PDFOption] values; [WithSaveOptions] carries the save
// options of the root package, so a PDF/A file is [WithSaveOptions] with the
// option from package onepdf/pdfa (pdfa.WithPDFA), a PDF/UA file the one from
// onepdf/pdfua (pdfua.WithPDFUA), and an encrypted file onepdf.WithEncryption.
// Output is tagged by default; [Options].Untagged turns the structure tree off.
//
// The tag roles layout asks for are values of package onepdf/tag.
//
// # Elements
//
// A document is a tree of [Element] values. Every element answers one
// question: placed in this much room, what do you take? ([Element.Layout]).
// The answer is a [Result]: Complete, Partial (with the continuation that
// starts the next page), NoFit (nothing placed, try again with more room) or
// Break (a page break was asked for), plus the size taken and a [Node], the
// placed box with its children. Elements hold properties and no layout state,
// so one element may appear twice and a tree may be laid out again; two runs
// give the same output.
//
// The elements are [TextBlock] (a [Paragraph] of styled spans), [Box] (margin,
// border, padding, background, rounded corners, opacity, size limits, aspect
// ratio and alignment), [Column], [Row], [Layers], [List], [Table], [Image],
// [Spacer], [Rotate], [Scale], [Translate], [WithDirection], and the page
// rules [PageBreak], [KeepTogether], [KeepWithNext], [EnsureSpace] and
// [Heading]. [Tagged] and [Artifact] set the structure of their child.
// [PageNumberText] shows the page number and the page counts.
//
// Custom elements are supported: any type with a Layout method can sit in the
// tree, and [Element] documents the contract. The custom element example
// shows one.
//
// A [Document] holds [Section]s, each with a page size, margins, header,
// footer, first-page and even-page variants, background, foreground and
// content. [Document.Begin] lays pages out one at a time ([Run.Pages]), so a
// caller can draw and drop each before the next is laid out;
// [Document.Render] draws every page onto a [Target].
//
// # Paragraphs
//
// [Engine] is the paragraph engine and works without the element tree. It
// normalises text (line ends become '\n', tabs become spaces, other controls
// and U+FFFC are dropped, soft hyphens are removed and remembered), cuts each
// line of text into runs of one bidi level (UAX #9) and one shaping group,
// shapes them with onefont (fonts chosen per grapheme cluster from the style's
// families and the registry's fallback families), breaks lines by first fit
// over the UAX #14 opportunities plus soft hyphens and [Hyphenator] points,
// aligns and justifies, and computes line boxes. [Shaped.Layout] gives lines
// for any width; [ParagraphLayout.Split] cuts them at a line boundary.
// Knuth-Plass total-fit breaking is not part of this package yet.
//
// # The drawing interface
//
// [Canvas] is everything layout needs from a writer. Coordinates are page
// coordinates in points, origin at the top-left corner, y down; a PDF writer
// maps y to pageHeight - y.
//
//   - [GlyphRun] is one run of glyphs in one font, size and colour: glyph IDs
//     with absolute positions in display order (offsets of the shaper, letter
//     spacing and justification included), the run's text in logical order and
//     its [Cluster] list. A cluster ties a stretch of text to the glyphs drawn
//     for it and says whether it is Simple (one character, one glyph, which a
//     /ToUnicode map expresses exactly) or needs /ActualText. This maps onto
//     a device glyph run, or onto a PDF text object using a Type 0 font with
//     Identity-H (glyph ID = CID), /W from the advances and /ToUnicode from the
//     clusters. A line-end hyphen is a run of its own with Hyphen set and text
//     U+00AD.
//   - FillRect, FillRoundedRect, StrokeRoundedRect and Line draw backgrounds,
//     borders (solid, dashed, dotted), underline and strike-through.
//   - Image draws a caller-supplied source; the engine never decodes.
//   - Save, Restore, Concat, ClipRect, ClipRoundedRect and SetOpacity carry
//     graphics state for rotate, scale, clipping and opacity.
//   - BeginTag and EndTag bracket a structure element ([Tag] roles are
//     the standard types of package onepdf/tag: P, H1 to H6, Table, THead,
//     TBody, TFoot, TR, TH, TD, L, LI, Lbl, LBody, Figure, Link, Div). Every call with the same *Tag is one
//     element, including its pieces on later pages. BeginArtifact and
//     EndArtifact bracket decoration and repeated page content, and no tag is
//     opened inside an artifact.
//   - Link records a link annotation rectangle for a styled span, one per
//     line it covers; Anchor and Bookmark record destinations and outline
//     entries.
//
// A [Target] receives pages in order: BeginPage returns the canvas for the
// page and EndPage completes it, so a streaming writer can finish each page.
// [PageInfo] carries the page's number, label and the data for page-label
// ranges.
//
// # Limits and errors
//
// Nesting depth, page count and paragraph length are bounded ([Options],
// [MaxParagraphChars]) and exceeding one is an error that wraps [ErrLimit].
// An element that cannot fit an empty page is an [OverflowError] naming the
// element ("Page[3] > Content > Table > Row 14 > Cell 2 > Image") with the
// room offered and needed. Invalid input (a table with no columns, a zero
// scale) wraps [ErrInvalid]; text in a family no registered font provides
// wraps [ErrFontNotRegistered]. Nothing here panics on any element tree or
// text, and nothing recurses deeper than the nesting limit.
package layout
