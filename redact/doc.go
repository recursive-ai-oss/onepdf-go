// Package redact removes content from a PDF document for good.
//
// Apply clears the areas you give it; ApplyAnnotations does the same for the
// /Redact annotations the file already holds. Both rewrite the pages: glyphs,
// vector paths, shadings and image samples under an area are removed from the
// content, annotations and form values there are cleared, and text that stands
// in for removed content (alternate text, tag titles) goes with it. Nothing is
// hidden under a box. The interpreter reads each page first, so fonts, widths,
// matrices and clips decide what lies under an area exactly as they decide what
// is drawn.
//
// Streams that a page uses through another object are not rewritten: when a soft-mask group, a tiling-pattern cell
// or a Type 3 glyph procedure draws under an area, the operator that paints with it (the object under the mask, the
// path or text filled with the pattern, the glyph) is removed whole. A form XObject is rewritten, in a copy when
// other pages share it.
//
// # Safety
//
// The document must have been opened with onepdf.WithEditing. Redaction fails
// closed: every page is planned before any is changed, and when a page's content
// cannot be read completely the call returns an *Error that matches ErrRedaction
// and the document is unchanged. After a redaction only a full Save is allowed;
// onepdf.Document.SaveIncremental would keep the removed bytes.
//
// # Options
//
// Options are values from With... constructors. The default removes what meets
// an area and keeps nothing of it; the options widen what is cleaned (metadata
// terms, embedded files, scripts, thumbnails) or soften it (WithClipOut,
// WithFullyContainedOnly, WithKeepAnnotations).
package redact
