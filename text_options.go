package onepdf

import "recursiveai.org/go/onepdf/internal/textlayout"

// TextOption configures text extraction. Options are values made by the With
// functions in this file; the defaults are the ones the family documents.
type TextOption interface {
	applyText(*textConfig)
}

type textConfig struct {
	opts        textlayout.Options
	parallelism int
	retain      *bool
}

type textOptionFunc func(*textConfig)

func (f textOptionFunc) applyText(c *textConfig) { f(c) }

func newTextConfig(opts []TextOption) textConfig {
	c := textConfig{opts: textlayout.DefaultOptions()}
	for _, o := range opts {
		if o != nil {
			o.applyText(&c)
		}
	}
	return c
}

// WithTextMode picks the plain-text form [PageText.Text] returns. The default
// is [TextReadingOrder]. Every form can be read afterwards with
// [PageText.TextIn], whatever the option says.
func WithTextMode(m TextMode) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.Mode = textlayout.Mode(m) })
}

// WithCollapseDuplicates sets whether a glyph with the same text, direction
// and size (within 5%) as an earlier one, whose origin is within 0.1 em on
// both axes, is dropped (fake bold, drop shadows). Default true.
func WithCollapseDuplicates(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.CollapseDuplicates = on })
}

// WithDecomposeLigatures sets whether the ligatures U+FB00 to U+FB06 become
// their letters. Default true.
func WithDecomposeLigatures(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.DecomposeLigatures = on })
}

// WithDetectHeadersAndFooters sets whether whole-document extraction flags
// running headers and footers (see [FlagHeadersAndFooters]). Default true.
func WithDetectHeadersAndFooters(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.DetectHeadersAndFooters = on })
}

// WithExcludeHeadersAndFooters leaves flagged blocks out of the reading-order
// text. Default false: they keep their place and role.
func WithExcludeHeadersAndFooters(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.ExcludeHeadersAndFooters = on })
}

// WithFoldCompatibilityForms sets whether presentation forms and
// compatibility characters (Kangxi and CJK radicals, CJK compatibility
// ideographs, Hebrew and Arabic presentation forms) become the characters
// they stand for. Default true.
func WithFoldCompatibilityForms(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.FoldCompatibilityForms = on })
}

// WithIncludeClippedAndOffPage keeps glyphs that the clip path removes and
// glyphs whose centre is more than a point outside the page. Default false.
func WithIncludeClippedAndOffPage(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.IncludeClippedAndOffPage = on })
}

// WithJoinHyphenatedWords joins a line that ends in a hyphen (-, U+00AD or
// U+2010) after a letter to a following line that starts with a lower-case
// letter, without the hyphen, in the reading-order text. Default false.
func WithJoinHyphenatedWords(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.JoinHyphenatedWords = on })
}

// WithRemoveBidiControls removes the directional formatting characters
// (U+202A to U+202E, U+2066 to U+2069, U+200E, U+200F, U+061C) from words,
// lines, blocks and every plain-text form. Default false, which keeps the
// document's text as it is.
//
// Set it before you display, compare, index or otherwise process text from a
// document you do not trust: bidirectional overrides and isolates can make
// text display differently from its logical order (CVE-2021-42574). U+200C
// and U+200D are never removed, and glyphs keep their text.
func WithRemoveBidiControls(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.RemoveBidiControls = on })
}

// WithUseStructureTree sets whether a tagged document is read in structure
// order when its tree covers the page (at least 90% of the visible glyphs
// carry a marked-content id the tree lists). Default true.
func WithUseStructureTree(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.opts.UseStructureTree = on })
}

// WithTextParallelism sets how many pages whole-document extraction runs at
// once. The default is the smaller of 4 and the number of CPUs; 1 runs
// serially. The result never depends on it.
func WithTextParallelism(n int) TextOption {
	return textOptionFunc(func(c *textConfig) { c.parallelism = n })
}

// WithRetainGlyphs sets whether [PageText.Glyphs] is kept. The default keeps
// glyphs for single pages and drops them in whole-document extraction, where
// glyphs of a long document would cost gigabytes; every plain-text form,
// words, lines and blocks are there either way, and [PageText.ReadGlyphs]
// reads them on request.
func WithRetainGlyphs(on bool) TextOption {
	return textOptionFunc(func(c *textConfig) { c.retain = &on })
}
