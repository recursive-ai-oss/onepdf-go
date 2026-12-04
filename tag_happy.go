package onepdf

import (
	"context"
	"recursiveai.org/go/onepdf/internal/pagetext"
	"unicode"
)

// The happy path: the caller names what each block is, and the structure is built the
// way the rules below describe.
//
//   - Heading(n) is H1..H6, Paragraph is P, Figure is a Figure with alternate text.
//   - Consecutive list items (artifacts in between do not break the run) share one L;
//     each is an LI. A first word that is a bullet or a number becomes Lbl and the rest
//     LBody. A block of several items is cut at each line that starts with a label word.
//   - A table block is a Table: every line is a TR, every cell of a line a cell. The
//     first row is TH with scope Column, the others TD. A continued table adds rows to
//     the table before it, also across pages.
//   - Blocks the extraction flagged as running headers or footers become pagination
//     artifacts, and the role function is not asked about them.
//   - A link annotation gets a Link element holding the words its rectangle covers and
//     the annotation, inside the element of the block that holds most of them. The
//     annotation gets /Contents from the words when it has none.
//   - Any other annotation that is not a widget gets an Annot element.
//   - Anything else painted is an artifact.

type blockKind int

const (
	blockArtifact blockKind = iota
	blockHeading
	blockParagraph
	blockListItem
	blockTable
	blockTableContinued
	blockFigure
)

// BlockRole is the caller's decision about one block. The zero value is an artifact.
type BlockRole struct {
	kind  blockKind
	level int
	alt   string
}

// BlockHeading is a heading of level 1 to 6.
func BlockHeading(level int) BlockRole { return BlockRole{kind: blockHeading, level: level} }

// BlockParagraph is a paragraph.
func BlockParagraph() BlockRole { return BlockRole{kind: blockParagraph} }

// BlockListItem is one or more list items.
func BlockListItem() BlockRole { return BlockRole{kind: blockListItem} }

// BlockTable starts a table: every line is a row.
func BlockTable() BlockRole { return BlockRole{kind: blockTable} }

// BlockTableContinued adds body rows to the table before it, also across pages. Without
// a table before it, it starts a new one.
func BlockTableContinued() BlockRole { return BlockRole{kind: blockTableContinued} }

// BlockFigure is a figure with the given alternate text; it holds the block's own text.
func BlockFigure(alt string) BlockRole { return BlockRole{kind: blockFigure, alt: alt} }

// BlockArtifact is decoration. It is also what the zero BlockRole means.
func BlockArtifact() BlockRole { return BlockRole{} }

// TagBlockInfo is a block as the role function sees it.
type TagBlockInfo struct {
	// Page is the extraction of the block's page, PageIndex its index.
	Page       *pageTextData
	PageIndex  int
	BlockIndex int
	// Block is the block itself.
	Block *textBlock
}

type tagFigure struct {
	page int
	rect Rect
	alt  string
}

type tagCfg struct {
	title, language string
	splitBlocks     bool
	splitLabels     bool
	links           bool
	annots          bool
	keepHF          bool
	headerRows      int
	headerCols      int
	rowScope        TagScope
	colScope        TagScope
	figures         []tagFigure
	isLabel         func(string) bool
	customize       func(*TagElement, *TagBlockInfo)
}

// TagOption changes what Tag and PlanTags build.
type TagOption interface {
	applyTag(*tagCfg)
}

type tagOpt func(*tagCfg)

func (f tagOpt) applyTag(c *tagCfg) { f(c) }

// WithTagTitle sets the document title written to the information dictionary.
func WithTagTitle(s string) TagOption { return tagOpt(func(c *tagCfg) { c.title = s }) }

// WithTagLanguage sets the document language written to the catalog.
func WithTagLanguage(s string) TagOption { return tagOpt(func(c *tagCfg) { c.language = s }) }

// WithTagSplitListBlocks sets whether a block of several list items is cut into items at
// each line that starts with a label word (default true). Off, a block is one item.
func WithTagSplitListBlocks(on bool) TagOption { return tagOpt(func(c *tagCfg) { c.splitBlocks = on }) }

// WithTagSplitListLabels sets whether the first word of a list item becomes its Lbl when
// it is a label (default true). Off, the label stays in the LBody.
func WithTagSplitListLabels(on bool) TagOption { return tagOpt(func(c *tagCfg) { c.splitLabels = on }) }

// WithTagLinks sets whether link annotations get Link elements (default true).
func WithTagLinks(on bool) TagOption { return tagOpt(func(c *tagCfg) { c.links = on }) }

// WithTagAnnotations sets whether annotations other than links and widgets get Annot
// elements (default true).
func WithTagAnnotations(on bool) TagOption { return tagOpt(func(c *tagCfg) { c.annots = on }) }

// WithTagKeepHeadersAndFooters keeps running headers and footers as content, asking the
// role function about them (default false: they become pagination artifacts).
func WithTagKeepHeadersAndFooters() TagOption {
	return tagOpt(func(c *tagCfg) { c.keepHF = true })
}

// WithTagTableHeaderRows sets how many leading rows of a table are header cells (default 1).
func WithTagTableHeaderRows(n int) TagOption { return tagOpt(func(c *tagCfg) { c.headerRows = n }) }

// WithTagTableHeaderColumns sets how many leading cells of every row are header cells (default 0).
func WithTagTableHeaderColumns(n int) TagOption { return tagOpt(func(c *tagCfg) { c.headerCols = n }) }

// WithTagHeaderRowScope sets the scope of header row cells (default TagScopeColumn).
func WithTagHeaderRowScope(s TagScope) TagOption { return tagOpt(func(c *tagCfg) { c.rowScope = s }) }

// WithTagHeaderColumnScope sets the scope of header column cells (default TagScopeRow).
func WithTagHeaderColumnScope(s TagScope) TagOption {
	return tagOpt(func(c *tagCfg) { c.colScope = s })
}

// WithTagFigure adds a Figure of the images and paths inside area on the page, with the
// alternate text, placed before the first block of its page that lies lower.
func WithTagFigure(page int, area Rect, alt string) TagOption {
	return tagOpt(func(c *tagCfg) { c.figures = append(c.figures, tagFigure{page, area, alt}) })
}

// WithTagListLabel replaces the test for a list label word (default: a bullet, a number
// such as "1." or "(2)", a letter such as "a)", a Roman numeral such as "iv.").
func WithTagListLabel(f func(word string) bool) TagOption {
	return tagOpt(func(c *tagCfg) { c.isLabel = f })
}

// WithTagCustomize sets a function called for every element the happy path creates
// (including L, LI, Lbl, LBody, TR, TH, TD and Link), with the block it came from and
// before the element gets children. Use it to set Alt, Lang, ActualText, Scope, RowSpan
// or ColSpan. The block is nil for an Annot element; elements made for figures do not
// go through it.
func WithTagCustomize(f func(e *TagElement, b *TagBlockInfo)) TagOption {
	return tagOpt(func(c *tagCfg) { c.customize = f })
}

func newTagCfg(opts []TagOption) *tagCfg {
	c := &tagCfg{splitBlocks: true, splitLabels: true, links: true, annots: true, headerRows: 1, rowScope: TagScopeColumn, colScope: TagScopeRow}
	for _, o := range opts {
		if o != nil {
			o.applyTag(c)
		}
	}
	if c.isLabel == nil {
		c.isLabel = tagDefaultLabel
	}
	return c
}

// tagDefaultLabel reports whether a word is a bullet or a number: "•", "-", "1.", "(2)",
// "a)", "iv.".
func tagDefaultLabel(w string) bool {
	switch w {
	case "•", "-", "–", "—", "*", "·", "◦", "▪", "■", "●", "○", "‣", "⁃":
		return true
	}
	rs := []rune(w)
	if len(rs) < 2 {
		return false
	}
	if rs[0] == '(' && rs[len(rs)-1] == ')' {
		return tagLabelBody(rs[1 : len(rs)-1])
	}
	if last := rs[len(rs)-1]; last == '.' || last == ')' {
		body := rs[:len(rs)-1]
		if last == '.' {
			return tagLabelNumber(body) || tagLabelRoman(body)
		}
		return tagLabelBody(body)
	}
	return false
}

func tagLabelBody(b []rune) bool {
	return tagLabelNumber(b) || tagLabelRoman(b) || (len(b) == 1 && unicode.IsLetter(b[0]))
}

func tagLabelNumber(b []rune) bool {
	if len(b) == 0 || len(b) > 4 {
		return false
	}
	for _, r := range b {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func tagLabelRoman(b []rune) bool {
	if len(b) == 0 || len(b) > 6 {
		return false
	}
	lower, upper := true, true
	for _, r := range b {
		if !(r == 'i' || r == 'v' || r == 'x' || r == 'l' || r == 'c') {
			lower = false
		}
		if !(r == 'I' || r == 'V' || r == 'X' || r == 'L' || r == 'C') {
			upper = false
		}
	}
	return lower || upper
}

// Tag plans and applies tagging for the extraction pages: PlanTags followed by ApplyTags.
// The result's Warnings begin with the plan's.
func (d *Document) Tag(pages []*pageTextData, role func(TagBlockInfo) BlockRole, opts ...TagOption) (*TagResult, error) {
	return d.TagContext(context.Background(), pages, role, opts...)
}

// TagContext is Tag with cancellation.
func (d *Document) TagContext(ctx context.Context, pages []*pageTextData, role func(TagBlockInfo) BlockRole, opts ...TagOption) (*TagResult, error) {
	plan, err := d.PlanTagsContext(ctx, pages, role, opts...)
	if err != nil {
		return nil, err
	}
	return d.ApplyTagsContext(ctx, plan)
}

// tagLinkSpan is the words of one line a link covers.
type tagLinkSpan struct {
	line, w0, w1 int
}

type tagLink struct {
	annot *Annotation
	block int
	spans []tagLinkSpan
	made  bool
}

// tagPager is the state of the happy path while it walks the pages.
type tagPager struct {
	d       *Document
	plan    *TagPlan
	cfg     *tagCfg
	role    func(TagBlockInfo) BlockRole
	curList *TagElement
	table   *TagElement
	rows    int // rows the current table has
	links   map[int][]*tagLink
}

// PlanTags builds a plan from the roles the function gives each block, without changing
// the document. It asks the function about every block that is not a running header or
// footer (unless they are kept), in page order. Add to the plan or change it with the
// plan API before applying it. The pages must come from d with their glyphs kept.
func (d *Document) PlanTags(pages []*pageTextData, role func(TagBlockInfo) BlockRole, opts ...TagOption) (*TagPlan, error) {
	return d.PlanTagsContext(context.Background(), pages, role, opts...)
}

// PlanTagsContext is PlanTags that stops when ctx is done, between pages, and
// returns ctx's error and no plan.
func (d *Document) PlanTagsContext(ctx context.Context, pages []*pageTextData, role func(TagBlockInfo) BlockRole, opts ...TagOption) (*TagPlan, error) {
	cfg := newTagCfg(opts)
	if role == nil {
		return nil, argErr("a role function is required")
	}
	plan := d.NewTagPlan()
	plan.Title, plan.Language = cfg.title, cfg.language
	pg := &tagPager{d: d, plan: plan, cfg: cfg, role: role, links: map[int][]*tagLink{}}
	for _, pt := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := pg.page(pt); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func (pg *tagPager) hook(e *TagElement, b *TagBlockInfo) {
	if pg.cfg.customize != nil {
		pg.cfg.customize(e, b)
	}
}

func (pg *tagPager) add(parent *TagElement, role TagRole, b *TagBlockInfo, content ...TagContent) (*TagElement, error) {
	var e *TagElement
	var err error
	if parent == nil {
		e, err = pg.plan.Add(role, content...)
	} else {
		e, err = parent.Add(role, content...)
	}
	if err != nil {
		return nil, err
	}
	pg.hook(e, b)
	return e, nil
}

func (pg *tagPager) page(pt *pageTextData) error {
	if pt == nil {
		return argErr("a nil page text")
	}
	var figs []tagFigure
	for _, f := range pg.cfg.figures {
		if f.page == pt.Index {
			figs = append(figs, f)
		}
	}
	emitFig := func(f tagFigure) error {
		e, err := pg.plan.Add(TagFigure, TagGraphics(pt.Index, f.rect))
		if err != nil {
			return err
		}
		e.Alt = f.alt
		return nil
	}
	pg.findLinks(pt)
	for bi := range pt.Blocks {
		blk := &pt.Blocks[bi]
		// Figures by area come before the first block that lies lower.
		for len(figs) > 0 && blk.Bounds.Y1 < figs[0].rect.Y1 {
			pg.curList, pg.table = nil, nil
			if err := emitFig(figs[0]); err != nil {
				return err
			}
			figs = figs[1:]
		}
		tb := &TagBlockInfo{Page: pt, PageIndex: pt.Index, BlockIndex: bi, Block: blk}
		if !pg.cfg.keepHF && (blk.Role == pagetext.Header || blk.Role == pagetext.Footer) {
			kind := TagArtifactHeader
			if blk.Role == pagetext.Footer {
				kind = TagArtifactFooter
			}
			if err := pg.plan.Artifact(TagBlock(pt, bi), kind); err != nil {
				return err
			}
			pg.noteLinksOver(pt, bi, "a running header or footer")
			continue
		}
		role := pg.role(*tb)
		if err := pg.block(pt, bi, tb, role); err != nil {
			return err
		}
	}
	for _, f := range figs {
		if err := emitFig(f); err != nil {
			return err
		}
	}
	return pg.annotations(pt)
}
