package tag

import (
	"context"
	"unicode"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/text"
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

// BlockInfo is a block as the role function sees it.
type BlockInfo struct {
	// Page is the extraction of the block's page, PageIndex its index.
	Page       *text.PageText
	PageIndex  int
	BlockIndex int
	// Block is the block itself.
	Block *text.Block
}

type tagFigure struct {
	page int
	rect device.Rect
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
	rowScope        Scope
	colScope        Scope
	figures         []tagFigure
	isLabel         func(string) bool
	customize       func(*Element, *BlockInfo)
}

// Option changes what Tag and PlanTags build.
type Option interface {
	applyTag(*tagCfg)
}

type tagOpt func(*tagCfg)

func (f tagOpt) applyTag(c *tagCfg) { f(c) }

// WithTitle sets the document title written to the information dictionary.
func WithTitle(s string) Option { return tagOpt(func(c *tagCfg) { c.title = s }) }

// WithLanguage sets the document language written to the catalog.
func WithLanguage(s string) Option { return tagOpt(func(c *tagCfg) { c.language = s }) }

// WithSplitListBlocks sets whether a block of several list items is cut into items at
// each line that starts with a label word (default true). Off, a block is one item.
func WithSplitListBlocks(on bool) Option { return tagOpt(func(c *tagCfg) { c.splitBlocks = on }) }

// WithSplitListLabels sets whether the first word of a list item becomes its Lbl when
// it is a label (default true). Off, the label stays in the LBody.
func WithSplitListLabels(on bool) Option { return tagOpt(func(c *tagCfg) { c.splitLabels = on }) }

// WithLinks sets whether link annotations get Link elements (default true).
func WithLinks(on bool) Option { return tagOpt(func(c *tagCfg) { c.links = on }) }

// WithAnnotations sets whether annotations other than links and widgets get Annot
// elements (default true).
func WithAnnotations(on bool) Option { return tagOpt(func(c *tagCfg) { c.annots = on }) }

// WithKeepHeadersAndFooters keeps running headers and footers as content, asking the
// role function about them (default false: they become pagination artifacts).
func WithKeepHeadersAndFooters() Option {
	return tagOpt(func(c *tagCfg) { c.keepHF = true })
}

// WithTableHeaderRows sets how many leading rows of a table are header cells (default 1).
func WithTableHeaderRows(n int) Option { return tagOpt(func(c *tagCfg) { c.headerRows = n }) }

// WithTableHeaderColumns sets how many leading cells of every row are header cells (default 0).
func WithTableHeaderColumns(n int) Option { return tagOpt(func(c *tagCfg) { c.headerCols = n }) }

// WithHeaderRowScope sets the scope of header row cells (default ScopeColumn).
func WithHeaderRowScope(s Scope) Option { return tagOpt(func(c *tagCfg) { c.rowScope = s }) }

// WithHeaderColumnScope sets the scope of header column cells (default ScopeRow).
func WithHeaderColumnScope(s Scope) Option {
	return tagOpt(func(c *tagCfg) { c.colScope = s })
}

// WithFigure adds a Figure of the images and paths inside area on the page, with the
// alternate text, placed before the first block of its page that lies lower.
func WithFigure(page int, area device.Rect, alt string) Option {
	return tagOpt(func(c *tagCfg) { c.figures = append(c.figures, tagFigure{page, area, alt}) })
}

// WithListLabel replaces the test for a list label word (default: a bullet, a number
// such as "1." or "(2)", a letter such as "a)", a Roman numeral such as "iv.").
func WithListLabel(f func(word string) bool) Option {
	return tagOpt(func(c *tagCfg) { c.isLabel = f })
}

// WithCustomize sets a function called for every element the happy path creates
// (including L, LI, Lbl, LBody, TR, TH, TD and Link), with the block it came from and
// before the element gets children. Use it to set Alt, Lang, ActualText, Scope, RowSpan
// or ColSpan. The block is nil for an Annot element; elements made for figures do not
// go through it.
func WithCustomize(f func(e *Element, b *BlockInfo)) Option {
	return tagOpt(func(c *tagCfg) { c.customize = f })
}

func newTagCfg(opts []Option) *tagCfg {
	c := &tagCfg{splitBlocks: true, splitLabels: true, links: true, annots: true, headerRows: 1, rowScope: ScopeColumn, colScope: ScopeRow}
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

// Tag plans and applies tagging for the extraction pages: PlanBlocks followed by Apply.
// The result's Warnings begin with the plan's.
func Tag(doc *onepdf.Document, pages []*text.PageText, role func(BlockInfo) BlockRole, opts ...Option) (*Result, error) {
	return TagContext(context.Background(), doc, pages, role, opts...)
}

// TagContext is Tag with cancellation.
func TagContext(ctx context.Context, doc *onepdf.Document, pages []*text.PageText, role func(BlockInfo) BlockRole, opts ...Option) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	plan, err := PlanBlocksContext(ctx, doc, pages, role, opts...)
	if err != nil {
		return nil, err
	}
	return ApplyContext(ctx, doc, plan)
}

// tagLinkSpan is the words of one line a link covers.
type tagLinkSpan struct {
	line, w0, w1 int
}

type tagLink struct {
	annot *onepdf.Annotation
	block int
	spans []tagLinkSpan
	made  bool
}

// tagPager is the state of the happy path while it walks the pages.
type tagPager struct {
	d       *onepdf.Document
	plan    *Plan
	cfg     *tagCfg
	role    func(BlockInfo) BlockRole
	curList *Element
	table   *Element
	rows    int // rows the current table has
	links   map[int][]*tagLink
}

// PlanTags builds a plan from the roles the function gives each block, without changing
// the document. It asks the function about every block that is not a running header or
// footer (unless they are kept), in page order. Add to the plan or change it with the
// plan API before applying it. The pages must come from d with their glyphs kept.
func PlanBlocks(doc *onepdf.Document, pages []*text.PageText, role func(BlockInfo) BlockRole, opts ...Option) (*Plan, error) {
	return PlanBlocksContext(context.Background(), doc, pages, role, opts...)
}

// PlanTagsContext is PlanTags that stops when ctx is done, between pages, and
// returns ctx's error and no plan.
func PlanBlocksContext(ctx context.Context, doc *onepdf.Document, pages []*text.PageText, role func(BlockInfo) BlockRole, opts ...Option) (*Plan, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newTagCfg(opts)
	if role == nil {
		return nil, argErr("a role function is required")
	}
	plan := NewPlan(doc)
	plan.Title, plan.Language = cfg.title, cfg.language
	pg := &tagPager{d: doc, plan: plan, cfg: cfg, role: role, links: map[int][]*tagLink{}}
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

func (pg *tagPager) custom(e *Element, b *BlockInfo) {
	if pg.cfg.customize != nil {
		pg.cfg.customize(e, b)
	}
}

func (pg *tagPager) add(parent *Element, role Role, b *BlockInfo, content ...Content) (*Element, error) {
	var e *Element
	var err error
	if parent == nil {
		e, err = pg.plan.Add(role, content...)
	} else {
		e, err = parent.Add(role, content...)
	}
	if err != nil {
		return nil, err
	}
	pg.custom(e, b)
	return e, nil
}

func (pg *tagPager) page(pt *text.PageText) error {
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
		e, err := pg.plan.Add(Figure, Graphics(pt.Index, f.rect))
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
		tb := &BlockInfo{Page: pt, PageIndex: pt.Index, BlockIndex: bi, Block: blk}
		if !pg.cfg.keepHF && (blk.Role == text.Header || blk.Role == text.Footer) {
			kind := ArtifactHeader
			if blk.Role == text.Footer {
				kind = ArtifactFooter
			}
			if err := pg.plan.Artifact(Block(pt, bi), kind); err != nil {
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
