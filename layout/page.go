package layout

import (
	"context"
	"fmt"
	"iter"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Size is a page size in points.
type Size struct{ W, H float64 }

// Common page sizes (portrait, in points). ISO sizes are exact millimetre
// conversions (1 pt = 1/72 in); the US sizes are whole inches.
var (
	A0        = mmSize(841, 1189)
	A1        = mmSize(594, 841)
	A2        = mmSize(420, 594)
	A3        = mmSize(297, 420)
	A4        = mmSize(210, 297)
	A5        = mmSize(148, 210)
	A6        = mmSize(105, 148)
	B4        = mmSize(250, 353)
	B5        = mmSize(176, 250)
	Letter    = Size{612, 792}
	Legal     = Size{612, 1008}
	Tabloid   = Size{792, 1224}
	Executive = Size{522, 756}
)

// mmSize converts millimetres to points.
func mmSize(w, h float64) Size { return Size{float64(w * 72 / 25.4), float64(h * 72 / 25.4)} }

// Section is a run of pages with one size, margin and set of repeated
// content. Each section starts on a new page.
type Section struct {
	// Size is the page size; the zero value means A4.
	Size   Size
	Margin Insets
	// Direction overrides the document's base direction when not Auto.
	Direction Direction
	// Header and Footer repeat on every page and their height comes off the
	// content area. FirstHeader/FirstFooter replace them on the section's
	// first page, EvenHeader/EvenFooter on pages with an even displayed
	// number (a first page counts as first). A nil slot uses the next
	// fallback; an empty [Spacer] gives no header.
	Header, Footer           Element
	FirstHeader, FirstFooter Element
	EvenHeader, EvenFooter   Element
	// Background and Foreground are laid out at the full page size on every
	// page, under and over the content; they are artifacts.
	Background, Foreground Element
	Content                Element
	// NumberStyle, StartNumber and LabelPrefix set the displayed page number
	// and label. StartNumber 0 continues from the previous section (1 for
	// the first).
	NumberStyle NumberStyle
	StartNumber int
	LabelPrefix string
	Name        string
	// Print, when set, replaces the document's print geometry for the section.
	Print *Print
}

// Document is a list of sections laid out on pages.
type Document struct {
	// Fonts is the font registry text resolves against.
	Fonts *Fonts
	// Direction is the base direction of every section that sets none.
	Direction Direction
	// DefaultStyle is the style all text starts from.
	DefaultStyle TextStyle
	Options      Options
	// Print is the print geometry of every section that sets none.
	Print    *Print
	Sections []*Section
	// ResolveContents lays the document out in passes, up to four, until the
	// bookmarks and their page labels stop changing, so a [TableOfContents]
	// can list them. Pages are then not streamed: all are laid out before the
	// first is yielded. Without it a TableOfContents is an error.
	ResolveContents bool
}

// Page is one laid-out page: a tree of placed nodes ready to draw.
type Page struct {
	// Info describes the page; Info.Index counts from zero.
	Info  PageInfo
	roots []*Node
	// needsTotals is true when something on the page draws the page count.
	needsTotals bool
	ctx         *Context
}

// NeedsTotals reports whether the page shows the document's or the
// section's page count, which is known only after the last page is laid
// out. [Document.Render] holds such pages back until then.
func (p *Page) NeedsTotals() bool { return p.needsTotals }

// Draw paints the page onto c. total is the number of pages of the document
// and sectionTotal that of the page's section (only needed when
// [Page.NeedsTotals] is true).
func (p *Page) Draw(c Canvas, total, sectionTotal int) { p.draw(c, total, sectionTotal, false) }

// draw paints the page; with deferred set the counts are drawn through the
// canvas's deferred drawings, to be filled in later.
func (p *Page) draw(c Canvas, total, sectionTotal int, deferred bool) {
	p.drawOn(c, total, sectionTotal, deferred, &p.ctx.denv, false)
}

// drawOn is draw recording into env; late says the page is drawn after the last one was laid out.
func (p *Page) drawOn(c Canvas, total, sectionTotal int, deferred bool, env *drawEnv, late bool) {
	ds := &DrawState{Page: p.Info, Total: total, SectionTotal: sectionTotal, late: late}
	if _, ok := c.(DeferredCanvas); ok && deferred && p.needsTotals {
		ds.deferred = true
	}
	if cc, ok := c.(*contentsCollector); ok {
		ds.toc = cc.add
	} else {
		ds.env = env
	}
	for _, n := range p.roots {
		n.Draw(c, ds, 0, 0)
	}
}

// freeze records, in every node, what layout has decided about its tag, so that drawing the
// page reads nothing that the layout of a later page changes.
func (p *Page) freeze() {
	stack := append(make([]*Node, 0, 32), p.roots...)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n.tagFinal = n.Tag != nil && n.Tag.final
		stack = append(stack, n.Children...)
	}
}

// Run is one layout of a document. Pages are produced one at a time, so a
// consumer can draw and drop each before the next is laid out. A Run is not
// safe for concurrent use.
type Run struct {
	doc    *Document
	ctx    *Context
	total  int
	secTot []int
}

// Begin prepares a layout run. Nothing is laid out until Pages is ranged
// over. The font registry must not change while the run is in use.
func (d *Document) Begin() *Run {
	eng := NewEngine(d.Fonts)
	eng.Defaults = d.DefaultStyle
	if eng.Defaults.Palette == nil && d.Options.ColorPalette != PaletteDefault {
		p := d.Options.ColorPalette
		eng.Defaults.Palette = &p
	}
	r := &Run{doc: d, ctx: NewContext(eng, d.Options), secTot: make([]int, len(d.Sections))}
	r.ctx.resolve = d.ResolveContents
	return r
}

// Diagnostics returns the notes recorded so far: layout decisions that were
// not errors.
func (r *Run) Diagnostics() []Diagnostic { return r.ctx.Diagnostics() }

// Total is the number of pages laid out so far.
func (r *Run) Total() int { return r.total }

// SectionTotal is the number of pages laid out so far in section i.
func (r *Run) SectionTotal(i int) int {
	if i < 0 || i >= len(r.secTot) {
		return 0
	}
	return r.secTot[i]
}

// Warnings lists characters no font had, from every paragraph shaped.
func (r *Run) Warnings() []string { return r.ctx.warnings }

// Pages lays the document out page by page. A layout error ends the sequence
// with one non-nil error: an [OverflowError] (errors.Is ErrOverflow), ErrLimit,
// ErrFontNotRegistered or ErrInvalid.
func (r *Run) Pages() iter.Seq2[*Page, error] {
	if r.doc.ResolveContents {
		return r.resolvedPages()
	}
	return r.pages()
}

func (r *Run) pages() iter.Seq2[*Page, error] {
	return func(yield func(*Page, error) bool) {
		d, ctx := r.doc, r.ctx
		maxPages := ctx.opts.maxPages()
		number := 0
		var prev *Section
		for si, sec := range d.Sections {
			if sec == nil {
				continue
			}
			size := sec.Size
			if size.W <= 0 || size.H <= 0 {
				size = A4
			}
			dir := sec.Direction
			if dir == Auto {
				dir = d.Direction
			}
			ctx.dir = dir
			rtl := dir == RTL
			ml, mr := sec.Margin.lr(rtl)
			mt, mb := sec.Margin.Top, sec.Margin.Bottom
			cw := size.W - ml - mr
			if cw <= 0 || size.H-mt-mb <= 0 || bad(size.W) || bad(size.H) {
				yield(nil, fmt.Errorf("%w: page size %.2f x %.2f with margins leaves no room", ErrInvalid, size.W, size.H))
				return
			}
			start := sec.StartNumber
			labelStart := false
			switch {
			case start > 0:
				number = start
				labelStart = true
			case prev == nil:
				number = 1
				labelStart = sec.NumberStyle != Decimal || sec.LabelPrefix != ""
			default:
				number++
				labelStart = sec.NumberStyle != prev.NumberStyle || sec.LabelPrefix != prev.LabelPrefix
			}
			prev = sec
			print := sec.Print
			if print == nil {
				print = d.Print
			}
			if print != nil {
				if err := print.validate(); err != nil {
					yield(nil, err)
					return
				}
			}
			var elem Element = sec.Content
			if elem == nil {
				elem = Spacer{}
			}
			empty := 0
			for secPage := 0; ; secPage++ {
				if r.total >= maxPages {
					yield(nil, fmt.Errorf("%w: more than %d pages", ErrLimit, maxPages))
					return
				}
				info := PageInfo{Index: r.total, Section: si, Number: number, Width: size.W, Height: size.H, Direction: dir,
					NumberStyle: sec.NumberStyle, LabelPrefix: sec.LabelPrefix, StartNumber: sec.StartNumber,
					LabelStart: labelStart && secPage == 0, Print: print}
				info.Label = sec.LabelPrefix + formatPageNumber(number, sec.NumberStyle)
				ctx.page = info
				ctx.repeat = secPage > 0
				ctx.totals = false
				ctx.push("Page["+strconv.Itoa(info.Index)+"]", -1)
				page := &Page{Info: info, ctx: ctx}
				pick := func(first, even, plain Element) Element {
					switch {
					case secPage == 0 && first != nil:
						return first
					case number%2 == 0 && secPage != 0 && even != nil:
						return even
					case number%2 == 0 && secPage == 0 && first == nil && even != nil:
						return even
					}
					return plain
				}
				place := func(name string, e Element, y0 float64, kind ArtifactKind) (float64, bool) {
					ctx.noContents++
					r := ctx.Layout(name, -1, e, Constraint{W: cw, H: inf})
					ctx.noContents--
					if ctx.Err() != nil {
						return 0, false
					}
					if r.Node != nil {
						n := &Node{X: ml, Y: y0, W: r.W, H: r.H, Artifact: true, ArtifactKind: kind, Children: []*Node{r.Node}, Name: name}
						page.roots = append(page.roots, n)
					}
					return r.H, true
				}
				full := func(name string, e Element, kind ArtifactKind) bool {
					if e == nil {
						return true
					}
					w, h, ox, oy := size.W, size.H, 0.0, 0.0
					if name == "Background" && print.bleedOn() {
						// A background runs into the bleed: it is laid out over the trim size
						// grown by the bleed on each side.
						w += print.Bleed.Left + print.Bleed.Right
						h += print.Bleed.Top + print.Bleed.Bottom
						ox, oy = -print.Bleed.Left, -print.Bleed.Top
					}
					ctx.noContents++
					r := ctx.Layout(name, -1, e, Constraint{W: w, H: h, AtTop: true})
					ctx.noContents--
					if ctx.Err() != nil {
						return false
					}
					if r.Node != nil {
						page.roots = append(page.roots, &Node{X: ox, Y: oy, W: r.W, H: r.H, Artifact: true, ArtifactKind: kind, Children: []*Node{r.Node}, Name: name})
					}
					return true
				}
				fail := func() {
					ctx.pop()
					yield(nil, ctx.Err())
				}
				if !full("Background", sec.Background, ArtifactBackground) {
					fail()
					return
				}
				// Header and footer are laid out first: their height decides
				// the room for the content. The content node goes between
				// them in drawing order.
				ctx.pv, ctx.usesValues = nil, false
				hh, ok := 0.0, true
				hdrAt, hdrN := len(page.roots), 0
				if h := pick(sec.FirstHeader, sec.EvenHeader, sec.Header); h != nil {
					if hh, ok = place("Header", h, mt, ArtifactPagination); !ok {
						fail()
						return
					}
					hdrN = len(page.roots) - hdrAt
				}
				fh := 0.0
				var footerNode *Node
				if f := pick(sec.FirstFooter, sec.EvenFooter, sec.Footer); f != nil {
					// Measure at the top to learn the height, then move.
					nb := len(page.roots)
					if fh, ok = place("Footer", f, 0, ArtifactPagination); !ok {
						fail()
						return
					}
					if len(page.roots) > nb {
						// Drawn after the content, so reading order is header, body, footer.
						footerNode = page.roots[nb]
						footerNode.Y = size.H - mb - fh
						page.roots = page.roots[:nb]
					}
				}
				contentH := size.H - mt - mb - hh - fh
				if contentH <= 0 {
					ctx.Fail(&OverflowError{Path: ctx.pathString() + " > Header", AvailW: cw, AvailH: size.H - mt - mb, NeedW: cw, NeedH: hh + fh,
						Reason: fmt.Errorf("header and footer leave no room for content on a %.2f pt page", size.H)})
					fail()
					return
				}
				ctx.repeat = false
				res := ctx.Layout("Content", -1, elem, Constraint{W: cw, H: contentH, AtTop: true})
				if ctx.Err() != nil {
					fail()
					return
				}
				if res.Status == NoFit {
					ctx.Overflow(Constraint{W: cw, H: contentH, AtTop: true}, res.W, res.H)
					fail()
					return
				}
				if res.Node != nil {
					res.Node.X += ml
					res.Node.Y += mt + hh
					page.roots = append(page.roots, res.Node)
				}
				pd, perr := ctx.state.collect(res.Node)
				if perr != nil {
					ctx.Fail(perr)
					fail()
					return
				}
				if ctx.usesValues {
					// The header and footer show what the body recorded: lay them out
					// again now that it is known, in the room already measured.
					ctx.pv = pd
					ctx.repeat = secPage > 0
					if h := pick(sec.FirstHeader, sec.EvenHeader, sec.Header); h != nil {
						tail := append([]*Node(nil), page.roots[hdrAt+hdrN:]...)
						page.roots = page.roots[:hdrAt]
						if _, ok := place("Header", h, mt, ArtifactPagination); !ok {
							fail()
							return
						}
						page.roots = append(page.roots, tail...)
					}
					if f := pick(sec.FirstFooter, sec.EvenFooter, sec.Footer); f != nil {
						nb := len(page.roots)
						if _, ok := place("Footer", f, 0, ArtifactPagination); !ok {
							fail()
							return
						}
						footerNode = nil
						if len(page.roots) > nb {
							footerNode = page.roots[nb]
							footerNode.Y = size.H - mb - fh
							page.roots = page.roots[:nb]
						}
					}
				}
				if footerNode != nil {
					page.roots = append(page.roots, footerNode)
				}
				ctx.repeat = secPage > 0
				if !full("Foreground", sec.Foreground, ArtifactBackground) {
					fail()
					return
				}
				ctx.pop()
				page.needsTotals = ctx.totals
				page.freeze()
				r.total++
				r.secTot[si]++
				if !yield(page, nil) {
					return
				}
				if res.Next == nil {
					break
				}
				if res.Node == nil && res.H == 0 {
					empty++
					if empty > 2 {
						yield(nil, fmt.Errorf("%w: three empty pages in a row at page %d", ErrNoProgress, info.Index))
						return
					}
				} else {
					empty = 0
				}
				elem = res.Next
				number++
			}
		}
	}
}

func bad(f float64) bool { return f != f || f > 1e7 }

// Render lays the document out and draws every page onto the target, in
// order. Pages that show a page total are held back until the count is known
// (and every page after them, so the order is kept); other pages are drawn as
// soon as they are laid out. It returns the diagnostics of the run.
func (d *Document) Render(t Target) ([]Diagnostic, error) {
	return d.RenderContext(context.Background(), t)
}

// RenderContext is [Document.Render] that stops when ctx is done, between pages
// and every few elements within a page, returning an error that wraps
// ctx.Err(). Nothing is drawn for the page being laid out.
//
// When more than one processor is available the next page is laid out while the
// current one is drawn, up to renderDepth pages ahead. The output is the same
// either way. The consequence for custom elements is that an element's Layout
// and the Paint function of a node it made on an earlier page may run at the
// same time, so they must not share state without synchronisation.
func (d *Document) RenderContext(ctx context.Context, t Target) ([]Diagnostic, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	run := d.Begin()
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	run.ctx.done = lctx
	env := &drawEnv{limit: d.Options.noteLimit(), fonts: d.Fonts, defaults: run.ctx.Engine.Defaults}

	// Layout runs ahead on its own goroutine when it can run beside drawing.
	var pages iter.Seq2[*Page, error] = run.Pages()
	join := func() {}
	if !serialRender && runtime.GOMAXPROCS(0) > 1 {
		env.separate = true
		pages, join = pipeline(run, cancel)
	}
	defer join()
	fail := func(err error) ([]Diagnostic, error) {
		join()
		return mergeNotes(run.ctx.diags, env.notes, env.limit), err
	}

	var pending []*Page
	dt, deferred := t.(DeferredTarget)
	drawPage := func(p *Page, total, sec int, late bool) error {
		c := t.BeginPage(p.Info)
		p.drawOn(c, total, sec, deferred, env, late)
		return t.EndPage()
	}
	for p, err := range pages {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return fail(err)
		}
		if !deferred && (len(pending) > 0 || p.needsTotals) {
			pending = append(pending, p)
			continue
		}
		if err := drawPage(p, 0, 0, false); err != nil {
			return fail(err)
		}
	}
	join()
	for _, p := range pending {
		if err := drawPage(p, run.Total(), run.SectionTotal(p.Info.Section), true); err != nil {
			return fail(err)
		}
	}
	if deferred {
		secs := make([]int, len(d.Sections))
		for i := range secs {
			secs[i] = run.SectionTotal(i)
		}
		if err := dt.SetCounts(run.Total(), secs); err != nil {
			return fail(err)
		}
	}
	env.checkAnchors()
	return mergeNotes(run.ctx.diags, env.notes, env.limit), nil
}

// renderDepth is how many laid-out pages wait for drawing at most: enough to keep the drawing
// goroutine fed, few enough that memory stays bounded by a handful of pages.
const renderDepth = 4

// serialRender turns the overlap of layout and drawing off, for the test that compares them.
var serialRender bool

// laidOut is a page, or the error that ended the layout, or the panic of the goroutine that laid
// it out.
type laidOut struct {
	page  *Page
	err   error
	panic any
	died  bool
}

// pipeline runs the layout of run on its own goroutine and returns the pages it lays out as a
// sequence, with a function that stops the goroutine and waits for it. A panic in layout is
// raised again in the goroutine that ranges over the sequence. The returned join is safe to
// call more than once; after it, nothing of the run is in use by another goroutine.
func pipeline(run *Run, cancel context.CancelFunc) (iter.Seq2[*Page, error], func()) {
	ch := make(chan laidOut, renderDepth)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(ch)
		defer func() {
			if r := recover(); r != nil {
				select {
				case ch <- laidOut{died: true, panic: r}:
				case <-stop:
				}
			}
		}()
		for p, err := range run.Pages() {
			select {
			case ch <- laidOut{page: p, err: err}:
			case <-stop:
				return
			}
		}
	}()
	var once sync.Once
	join := func() {
		once.Do(func() {
			close(stop)
			cancel()
			<-done
		})
	}
	seq := func(yield func(*Page, error) bool) {
		for it := range ch {
			if it.died {
				join()
				panic(it.panic)
			}
			if !yield(it.page, it.err) {
				return
			}
		}
	}
	return seq, join
}

// PageNumberText is one line of text with the page number or counts in it.
// Format may hold {page} (the page's number in its section's style), {total}
// (the document's page count) and {sectionTotal} (the section's, in its
// style); {{ and }} are literal braces. An unknown placeholder or an
// unbalanced brace is an [ErrInvalid] error at layout.
//
// A format with only {page} is ordinary text of the final string. With a
// count in it the counts are unknown while pages are laid out: the line
// reserves room for ReservedDigits digits (4 by default) per count, and is
// shaped and aligned by its real width when the page is drawn. Text wider
// than its box starts at the start edge and overflows.
type PageNumberText struct {
	Format string
	Style  TextStyle
	// Align is where the line sits in its box. The zero value, AlignStart,
	// means AlignEnd here (page numbers usually sit at the end); use AlignLeft
	// or AlignRight for a fixed side.
	Align          Alignment
	ReservedDigits int
}

type pnPart struct {
	lit  string
	kind int // 0 literal, 1 page, 2 total, 3 section total
}

func parseFormat(f string) ([]pnPart, error) {
	var parts []pnPart
	var lit strings.Builder
	for i := 0; i < len(f); i++ {
		switch f[i] {
		case '{':
			if i+1 < len(f) && f[i+1] == '{' {
				lit.WriteByte('{')
				i++
				continue
			}
			j := strings.IndexByte(f[i:], '}')
			if j < 0 {
				return nil, fmt.Errorf("%w: unbalanced brace in %q", ErrInvalid, f)
			}
			name := f[i+1 : i+j]
			k := 0
			switch name {
			case "page":
				k = 1
			case "total":
				k = 2
			case "sectionTotal":
				k = 3
			default:
				return nil, fmt.Errorf("%w: unknown placeholder {%s}", ErrInvalid, name)
			}
			if lit.Len() > 0 {
				parts = append(parts, pnPart{lit: lit.String()})
				lit.Reset()
			}
			parts = append(parts, pnPart{kind: k})
			i += j
		case '}':
			if i+1 < len(f) && f[i+1] == '}' {
				lit.WriteByte('}')
				i++
				continue
			}
			return nil, fmt.Errorf("%w: unbalanced brace in %q", ErrInvalid, f)
		default:
			lit.WriteByte(f[i])
		}
	}
	if lit.Len() > 0 {
		parts = append(parts, pnPart{lit: lit.String()})
	}
	return parts, nil
}

// text makes the line. With all set, every placeholder is the reserved number
// of zeros: the widest the line will be, which sizes a slot that offers no
// width.
func (p *PageNumberText) text(parts []pnPart, info PageInfo, total, secTotal int, reserved int, all bool) string {
	var b strings.Builder
	for _, pt := range parts {
		switch {
		case pt.kind == 0:
			b.WriteString(pt.lit)
		case all:
			b.WriteString(strings.Repeat("0", reserved))
		case pt.kind == 1:
			b.WriteString(formatPageNumber(info.Number, info.NumberStyle))
		case pt.kind == 2:
			if total == 0 {
				b.WriteString(strings.Repeat("0", reserved))
			} else {
				b.WriteString(strconv.Itoa(total))
			}
		case pt.kind == 3:
			if secTotal == 0 {
				b.WriteString(strings.Repeat("0", reserved))
			} else {
				b.WriteString(formatPageNumber(secTotal, info.NumberStyle))
			}
		}
	}
	return b.String()
}

// Layout implements [Element].
func (p *PageNumberText) Layout(ctx *Context, c Constraint) Result {
	parts, err := parseFormat(p.Format)
	if err != nil {
		ctx.Fail(err)
		return Result{Status: NoFit}
	}
	counts := false
	for _, pt := range parts {
		if pt.kind >= 2 {
			counts = true
		}
	}
	reserved := p.ReservedDigits
	if reserved <= 0 {
		reserved = 4
	}
	align := p.Align
	if align == AlignStart {
		align = AlignEnd
	}
	unbounded := !finite(c.W)
	if counts {
		ctx.totals = true
	}
	info := ctx.page
	key := ""
	if counts {
		key = fmt.Sprintf("pnt|%p", p)
		for _, pt := range parts {
			switch pt.kind {
			case 1:
				key += fmt.Sprintf("|page%d", info.Index)
			case 3:
				key += fmt.Sprintf("|sec%d", info.Section)
			}
		}
	}
	return ctx.oneLine(oneLine{name: "PageNumberText", style: p.Style, align: align, noteWhat: "page number text", deferKey: key,
		measure: p.text(parts, info, 0, 0, reserved, unbounded),
		text:    func(d *DrawState) string { return p.text(parts, d.Page, d.Total, d.SectionTotal, reserved, false) }}, c)
}

// MinMax implements [MinMaxer].
func (p *PageNumberText) MinMax(ctx *Context) (float64, float64) {
	r := ctx.Layout("PageNumberText", -1, p, Constraint{W: inf, H: inf})
	return r.W, r.W
}

func (ctx *Context) dirForText() Direction {
	if ctx.dir == RTL {
		return RTL
	}
	return Auto
}
