package onepdf

import (
	"context"
	"slices"
	"sort"
	"strconv"
)

// pageopsFanOut is the most kids a page tree node gets when the tree is rebuilt (ISO 32000-2 7.7.3.2).
const pageopsFanOut = 32

// ImportOption configures ImportPages and Merge.
type ImportOption interface {
	applyImport(*importConfig)
}

type importOptionFunc func(*importConfig)

func (f importOptionFunc) applyImport(c *importConfig) { f(c) }

type importConfig struct {
	at        int
	outlines  bool
	fields    bool
	structure bool
}

func newImportConfig(opts []ImportOption) importConfig {
	c := importConfig{at: -1, outlines: true, fields: true, structure: true}
	for _, o := range opts {
		if o != nil {
			o.applyImport(&c)
		}
	}
	return c
}

// WithImportAt sets where the imported pages go: their index in the target afterwards. The default is the
// end. An index outside 0 to the page count is ErrArgument.
func WithImportAt(index int) ImportOption {
	return importOptionFunc(func(c *importConfig) { c.at = index })
}

// WithImportOutlines sets whether the source's outline items that lead to imported pages are appended to the
// target's outline. The default is true.
func WithImportOutlines(on bool) ImportOption {
	return importOptionFunc(func(c *importConfig) { c.outlines = on })
}

// WithImportFields sets whether the form fields of the imported pages' widgets are merged into the target's
// form. The default is true. With false the widgets still come along as plain annotations that draw
// their stored appearance.
func WithImportFields(on bool) ImportOption {
	return importOptionFunc(func(c *importConfig) { c.fields = on })
}

// WithImportStructure sets whether the tagged-PDF structure of the imported pages is added to the target's
// structure tree. The default is true.
func WithImportStructure(on bool) ImportOption {
	return importOptionFunc(func(c *importConfig) { c.structure = on })
}

// pageopsPageList returns the page dictionaries in order.
func (d *Document) pageopsPageList() []*Dict {
	pages := d.pagesFlat().pages
	out := make([]*Dict, len(pages))
	for i, p := range pages {
		out[i] = p.dict
	}
	return out
}

// pageopsSetPages makes pages the document's page list in that order. The page tree is rebuilt with at
// most 32 kids per node; every page that was part of the old tree keeps the values it inherited by
// writing them on itself (ISO 32000-2 7.7.3.4), so no page changes what it shows.
func (d *Document) pageopsSetPages(pages []*Dict) error {
	cat := d.Catalog()
	if cat == nil {
		return editErr("the document has no catalog")
	}
	root, _ := cat.Get("Pages").(*Dict)
	if root == nil || root.Ref().IsZero() {
		return editErr("the document has no page tree")
	}
	// A file whose catalog is also its only page tree node reads as one page, the catalog. That page cannot
	// be listed under a parent without turning the catalog into a page, so such a file is not edited.
	for _, pd := range pages {
		if ty, _ := pd.Name("Type"); pd == cat || ty == "Catalog" || (!pd.Ref().IsZero() && pd.Ref() == cat.Ref()) {
			return editErr("the catalog is used as a page")
		}
	}
	// /Type /Page is required on every page (ISO 32000-2 7.7.3.3). A damaged file can have pages without it
	// or with another name; readers count a tree leaf only by that type, so write it.
	for _, pd := range pages {
		if ty, _ := pd.Name("Type"); ty != "Page" {
			if err := pd.Set("Type", Name("Page")); err != nil {
				return err
			}
		}
	}
	cur := d.pagesFlat().pages
	byDict := make(map[*Dict]*Page, len(cur))
	for _, p := range cur {
		byDict[p.dict] = p
	}
	shared := map[*Dict]Ref{}
	fresh := map[*Dict]bool{}
	for _, pd := range pages {
		p := byDict[pd]
		if p == nil {
			continue
		}
		for _, in := range [...]struct {
			key string
			v   Object
		}{{"Resources", p.inhRes}, {"MediaBox", p.inhMedia}, {"CropBox", p.inhCrop}, {"Rotate", p.inhRotate}} {
			if in.v == nil || pd.Has(in.key) {
				continue
			}
			v := in.v
			if sd, ok := v.(*Dict); ok {
				r, done := shared[sd]
				if !done {
					cp, err := editClone(sd)
					if err != nil {
						return err
					}
					if r, err = d.AddObject(cp); err != nil {
						return err
					}
					shared[sd] = r
				}
				v = r
			} else if a, ok := v.(*Array); ok {
				cp, err := editClone(a)
				if err != nil {
					return err
				}
				v = cp
			}
			if err := pd.Set(in.key, v); err != nil {
				return err
			}
			fresh[pd] = true
		}
	}
	nodes := make([]*Dict, len(pages))
	refs := make([]Ref, len(pages))
	counts := make([]int64, len(pages))
	for i, pd := range pages {
		r := pd.Ref()
		if r.IsZero() {
			var err error
			if r, err = d.AddObject(pd); err != nil {
				return err
			}
			o, _ := d.Object(r.Number)
			pd, _ = o.(*Dict)
		}
		nodes[i], refs[i], counts[i] = pd, r, 1
	}
	leaves := slices.Clone(nodes)
	rootRef := root.Ref()
	// A damaged tree can make the root node itself the only page. Pages need a parent that is not one of
	// them (ISO 32000-2 7.7.3.2), so the old root becomes an ordinary page under a new root.
	if i := slices.IndexFunc(refs, func(r Ref) bool { return r.Number == rootRef.Number }); i >= 0 {
		for _, k := range [...]string{"Kids", "Count"} {
			if err := nodes[i].Delete(k); err != nil {
				return err
			}
		}
		if err := nodes[i].Set("Type", Name("Page")); err != nil {
			return err
		}
		nr := NewDict()
		nr.set("Type", Name("Pages"))
		r, err := d.AddObject(nr)
		if err != nil {
			return err
		}
		if err := cat.Set("Pages", r); err != nil {
			return err
		}
		o, _ := d.Object(r.Number)
		root, _ = o.(*Dict)
		rootRef = r
		if root == nil {
			return editErr("the page tree cannot be rebuilt")
		}
	}
	for len(nodes) > pageopsFanOut {
		var nn []*Dict
		var nr []Ref
		var nc []int64
		for i := 0; i < len(nodes); i += pageopsFanOut {
			j := min(i+pageopsFanOut, len(nodes))
			kids := NewArray()
			var total int64
			for k := i; k < j; k++ {
				kids.push(refs[k])
				total += counts[k]
			}
			nd := NewDict()
			nd.set("Type", Name("Pages"))
			nd.set("Kids", kids)
			nd.set("Count", Int(total))
			r, err := d.AddObject(nd)
			if err != nil {
				return err
			}
			o, _ := d.Object(r.Number)
			dd, _ := o.(*Dict)
			for k := i; k < j; k++ {
				if err := pageopsSetParent(nodes[k], r); err != nil {
					return err
				}
			}
			nn, nr, nc = append(nn, dd), append(nr, r), append(nc, total)
		}
		nodes, refs, counts = nn, nr, nc
	}
	kids := NewArray()
	var total int64
	for i := range nodes {
		kids.push(refs[i])
		total += counts[i]
		if err := pageopsSetParent(nodes[i], rootRef); err != nil {
			return err
		}
	}
	if err := root.Set("Kids", kids); err != nil {
		return err
	}
	if err := root.Set("Count", Int(total)); err != nil {
		return err
	}
	d.pageopsInstall(leaves, cur, fresh)
	return nil
}

func pageopsSetParent(n *Dict, parent Ref) error {
	if r, ok := n.Raw("Parent").(Ref); ok && r.Number == parent.Number {
		return nil
	}
	return n.Set("Parent", parent)
}

// pageopsRollback gives back the object numbers from mark on, as if the operation had not started.
func (d *Document) pageopsRollback(mark int) {
	d.mu.Lock()
	for n := mark; n < d.ed.next; n++ {
		delete(d.ed.pinned, n)
		delete(d.ed.dirty, n)
		delete(d.ed.freed, n)
	}
	d.ed.next = mark
	d.objects = mark
	d.mu.Unlock()
	d.editInvalidate()
}

func (d *Document) pageopsNext() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ed.next
}

// pageopsRaiseVersion raises the document's version to v when it is lower, through the catalog's /Version
// entry (ISO 32000-2 7.7.2).
func (d *Document) pageopsRaiseVersion(v string) error {
	if _, ok := parseVersion(v); !ok || !versionLess(d.currentVersion(), v) {
		return nil
	}
	return d.Catalog().Set("Version", Name(v))
}

// ---- reordering ----------------------------------------------------------------------------------

// MovePage moves a page so that it is page index to afterwards. Both indexes count from 0 and must be
// pages of the document, else ErrArgument. The document must be opened with WithEditing.
//
// Pages views taken earlier (Page, Pages, Outline, Form and the like) are out of date afterwards: take
// them again.
func (d *Document) MovePage(from, to int) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	n := d.PageCount()
	if from < 0 || from >= n || to < 0 || to >= n {
		return argErr("page index out of range 0..%d", n-1)
	}
	pages := d.pageopsPageList()
	pd := pages[from]
	pages = append(pages[:from:from], pages[from+1:]...)
	pages = append(pages[:to:to], append([]*Dict{pd}, pages[to:]...)...)
	return d.pageopsSetPages(pages)
}

// ReorderPages puts the pages in a new order: order[i] is the current index of the page that becomes page
// i. order must be a permutation of 0 to PageCount-1, else ErrArgument.
func (d *Document) ReorderPages(order []int) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	n := d.PageCount()
	if len(order) != n {
		return argErr("the new order has %d entries for %d pages", len(order), n)
	}
	seen := make([]bool, n)
	for _, o := range order {
		if o < 0 || o >= n {
			return argErr("page index %d out of range 0..%d", o, n-1)
		}
		if seen[o] {
			return argErr("page index %d appears twice", o)
		}
		seen[o] = true
	}
	pages := d.pageopsPageList()
	out := make([]*Dict, n)
	for i, o := range order {
		out[i] = pages[o]
	}
	return d.pageopsSetPages(out)
}

// ---- removing ------------------------------------------------------------------------------------

// RemovePage removes the page at index and repairs what led to it: see RemovePages.
func (d *Document) RemovePage(index int) error { return d.RemovePages(index) }

// ---- duplicating ---------------------------------------------------------------------------------

// DuplicatePage inserts a copy of the page right after it. The copy has its own annotation objects and
// shares content and resources with the original; a widget joins its field as one more widget. An
// index out of range is ErrArgument. Views taken earlier are out of date afterwards.
func (d *Document) DuplicatePage(index int) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	pages := d.pagesFlat().pages
	if index < 0 || index >= len(pages) {
		return argErr("page index %d out of range 0..%d", index, len(pages)-1)
	}
	list := d.pageopsPageList()
	mark := d.pageopsNext()
	c := newPageopsCopier(context.Background(), d, d)
	c.share, c.fields = true, true
	c.initUsedNames()
	nr, err := c.copyPage(pages[index], map[*Dict]Ref{})
	if err == nil {
		err = c.drain()
	}
	if err == nil {
		err = c.attachFields()
	}
	if err == nil {
		o, _ := d.Object(nr.Number)
		nd, _ := o.(*Dict)
		out := append(list[:index+1:index+1], append([]*Dict{nd}, list[index+1:]...)...)
		err = d.pageopsSetPages(out)
	}
	if err != nil {
		d.pageopsRollback(mark)
		return err
	}
	return nil
}

// ---- importing -----------------------------------------------------------------------------------

// ImportPages copies pages of src into the document: the pages at indexes, in that order (nil means every
// page), placed at WithImportAt or at the end. src may be any document, read-only, encrypted or the document
// itself; it is not changed and not referred to afterwards.
//
// A page brings its content, resources and annotations, each as its own copy, and the entries it
// inherited from the page tree. Links follow their pages and lose a destination that was left behind;
// outline items, form fields, named destinations, page labels and tagged-PDF structure of the imported
// pages are merged (see the Import options). Form fields whose name is taken get "_2", "_3" and so
// on. A source with /NeedAppearances gets its text and choice fields' appearances generated and stored,
// instead of setting the flag on the target. The version is raised to the source's when that is
// higher. Article threads, thumbnails, document JavaScript and the source's metadata are not carried.
//
// An index out of range, or an insertion index out of range, is ErrArgument; a limit is ErrLimit. A
// failure while the pages are copied leaves the document unchanged. Pages, outlines and other views
// taken before the call are out of date afterwards: take them again.
func (d *Document) ImportPages(src *Document, indexes []int, opts ...ImportOption) error {
	return d.ImportPagesContext(context.Background(), src, indexes, opts...)
}

// ImportPagesContext is ImportPages that stops with ctx.Err() when ctx is done.
func (d *Document) ImportPagesContext(ctx context.Context, src *Document, indexes []int, opts ...ImportOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if src == nil {
		return argErr("no source document")
	}
	cfg := newImportConfig(opts)
	srcPages := src.pagesFlat().pages
	sel := indexes
	if sel == nil {
		sel = make([]int, len(srcPages))
		for i := range sel {
			sel[i] = i
		}
	}
	for _, i := range sel {
		if i < 0 || i >= len(srcPages) {
			return argErr("source page index %d out of range 0..%d", i, len(srcPages)-1)
		}
	}
	cur := d.pagesFlat().pages
	at := cfg.at
	if at < 0 && cfg.at != -1 || at > len(cur) {
		return argErr("insertion index %d out of range 0..%d", cfg.at, len(cur))
	}
	if at == -1 {
		at = len(cur)
	}
	if len(sel) == 0 {
		return nil
	}
	mark := d.pageopsNext()
	// The target's page tree is rewritten once, by pageopsSetPages, which installs the new flattened
	// tree; the many edits before it add objects that are not pages.
	err := d.pageopsHold(func() error { return d.pageopsImport(ctx, src, srcPages, cur, sel, at, cfg) })
	if err != nil {
		d.pageopsRollback(mark)
	}
	return err
}

func (d *Document) pageopsImport(ctx context.Context, src *Document, srcPages, cur []*Page, sel []int, at int, cfg importConfig) error {
	c := newPageopsCopier(ctx, src, d)
	c.fields, c.structure = cfg.fields, cfg.structure
	// Labels are read before anything changes.
	labels := d.pageopsLabelsFor(cur, src, srcPages, sel, at)
	c.srcDropTree(srcPages)
	chosen := make([]*Page, len(sel))
	for i, s := range sel {
		chosen[i] = srcPages[s]
	}
	if c.fields {
		c.markFields(chosen)
		c.prepareForm()
	}
	if c.structure {
		c.prepareStructure(chosen)
	}
	sharedRes := map[*Dict]Ref{}
	newPages := make([]Ref, len(chosen))
	for i, p := range chosen {
		r, err := c.copyPage(p, sharedRes)
		if err != nil {
			return err
		}
		newPages[i] = r
		c.instances = append(c.instances, pageopsInstance{p, r})
	}
	if err := c.drain(); err != nil {
		return err
	}
	if c.fields {
		if err := c.attachFields(); err != nil {
			return err
		}
		if err := c.drain(); err != nil {
			return err
		}
	}
	if cfg.outlines {
		if err := c.importOutlines(); err != nil {
			return err
		}
		if err := c.drain(); err != nil {
			return err
		}
	}
	if c.structure {
		if err := c.importStructure(); err != nil {
			return err
		}
		if err := c.drain(); err != nil {
			return err
		}
	}
	if err := c.writeOCGs(); err != nil {
		return err
	}
	if err := c.drain(); err != nil {
		return err
	}
	if err := c.writeDests(); err != nil {
		return err
	}
	list := d.pageopsPageList()
	add := make([]*Dict, len(newPages))
	for i, r := range newPages {
		o, _ := d.Object(r.Number)
		add[i], _ = o.(*Dict)
		if add[i] == nil {
			return editErr("a copied page is missing")
		}
	}
	out := append(list[:at:at], append(add, list[at:]...)...)
	if err := d.pageopsSetPages(out); err != nil {
		return err
	}
	if err := d.pageopsWriteLabels(labels); err != nil {
		return err
	}
	return d.pageopsRaiseVersion(src.currentVersion())
}

// srcDropTree notes the page tree objects of the source: nothing may reach them through a reference.
func (c *pageopsCopier) srcDropTree(pages []*Page) {
	for _, p := range pages {
		if n := p.dict.Ref().Number; n > 0 {
			c.srcDrop[n] = true
		}
	}
	cat := c.src.Catalog()
	if cat == nil {
		return
	}
	root, _ := cat.Get("Pages").(*Dict)
	if root == nil {
		return
	}
	seen := map[*Dict]bool{root: true}
	if n := root.Ref().Number; n > 0 {
		c.srcDrop[n] = true
	}
	stack := []*Dict{root}
	for len(stack) > 0 && len(seen) < 1<<22 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		kids := n.Array("Kids")
		if kids == nil {
			continue
		}
		for i := 0; i < kids.Len(); i++ {
			k, _ := kids.Get(i).(*Dict)
			if k == nil || seen[k] || !k.Has("Kids") {
				continue
			}
			seen[k] = true
			if num := k.Ref().Number; num > 0 {
				c.srcDrop[num] = true
			}
			stack = append(stack, k)
		}
	}
}

// pageopsInstance is a source page and the copy made of it.
type pageopsInstance struct {
	src  *Page
	copy Ref
}

// ---- merging and splitting -------------------------------------------------------------------------

// Merge returns a new document holding all pages of docs in order. Each source is imported as ImportPages
// does, with the same options; the result is a PDF 1.7 document in memory with no document information
// (set it with SetInfo), and its limits are those of the first source. The sources are not changed and
// may be closed once Merge returns. At least one source is needed, else ErrArgument.
func Merge(docs []*Document, opts ...ImportOption) (*Document, error) {
	return MergeContext(context.Background(), docs, opts...)
}

// MergeContext is Merge that stops with ctx.Err() when ctx is done.
func MergeContext(ctx context.Context, docs []*Document, opts ...ImportOption) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(docs) == 0 {
		return nil, argErr("nothing to merge")
	}
	for _, s := range docs {
		if s == nil {
			return nil, argErr("a source document is nil")
		}
	}
	out, err := New(WithLimits(docs[0].limits))
	if err != nil {
		return nil, err
	}
	for _, s := range docs {
		if err := out.ImportPagesContext(ctx, s, nil, opts...); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PageRange is a run of pages: Count pages from the zero-based index Start.
type PageRange struct {
	Start, Count int
}

// Split returns one new document per range, each holding those pages as ImportPages copies them.
// Ranges may overlap and come in any order. A range that is empty or leaves the document is
// ErrArgument; no document is returned then. The parts do not refer to src.
func Split(src *Document, ranges ...PageRange) ([]*Document, error) {
	return SplitContext(context.Background(), src, ranges...)
}

// SplitContext is Split that stops with ctx.Err() when ctx is done.
func SplitContext(ctx context.Context, src *Document, ranges ...PageRange) ([]*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if src == nil {
		return nil, argErr("no source document")
	}
	n := src.numPages()
	for _, r := range ranges {
		if r.Start < 0 || r.Count <= 0 || r.Start > n-r.Count {
			return nil, argErr("page range %d+%d leaves the %d pages of the document", r.Start, r.Count, n)
		}
	}
	parts := make([]*Document, 0, len(ranges))
	for _, r := range ranges {
		idx := make([]int, r.Count)
		for i := range idx {
			idx[i] = r.Start + i
		}
		part, err := New(WithLimits(src.limits))
		if err != nil {
			return nil, err
		}
		if err := part.ImportPagesContext(ctx, src, idx); err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// SplitEvery splits src into parts of perPart pages, the last one possibly shorter. perPart below 1 is
// ErrArgument. A document with no pages gives no parts.
func SplitEvery(src *Document, perPart int) ([]*Document, error) {
	return SplitEveryContext(context.Background(), src, perPart)
}

// SplitEveryContext is SplitEvery that stops with ctx.Err() when ctx is done.
func SplitEveryContext(ctx context.Context, src *Document, perPart int) ([]*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if src == nil {
		return nil, argErr("no source document")
	}
	if perPart < 1 {
		return nil, argErr("pages per part must be at least 1, got %d", perPart)
	}
	n := src.numPages()
	var ranges []PageRange
	for s := 0; s < n; s += perPart {
		ranges = append(ranges, PageRange{s, min(perPart, n-s)})
	}
	return SplitContext(ctx, src, ranges...)
}

// ---- page labels -----------------------------------------------------------------------------------

// pageopsLabel is the label of one page: its range's style and prefix and the page's number in it.
type pageopsLabel struct {
	style  LabelStyle
	prefix string
	num    int
}

// pageopsLabelSet is the labels of a whole page list, and whether any source had a label tree.
type pageopsLabelSet struct {
	pages []pageopsLabel
	any   bool
}

func pageopsLabelsOf(d *Document, n int) ([]pageopsLabel, bool) {
	out := make([]pageopsLabel, n)
	pl := d.PageLabels()
	var ranges []LabelRange
	if pl != nil {
		ranges = pl.Ranges()
	}
	ri := -1
	for i := 0; i < n; i++ {
		for ri+1 < len(ranges) && ranges[ri+1].FirstPage <= i {
			ri++
		}
		if ri < 0 {
			out[i] = pageopsLabel{style: LabelDecimal, num: i + 1}
			continue
		}
		r := ranges[ri]
		out[i] = pageopsLabel{style: r.Style, prefix: r.Prefix, num: max(r.Start, 1) + i - r.FirstPage}
	}
	return out, pl != nil
}

// pageopsLabelsFor computes the labels the target has after an import.
func (d *Document) pageopsLabelsFor(cur []*Page, src *Document, srcPages []*Page, sel []int, at int) pageopsLabelSet {
	dl, dAny := pageopsLabelsOf(d, len(cur))
	sl, sAny := pageopsLabelsOf(src, len(srcPages))
	set := pageopsLabelSet{any: dAny || sAny}
	set.pages = append(set.pages, dl[:at]...)
	for _, s := range sel {
		set.pages = append(set.pages, sl[s])
	}
	set.pages = append(set.pages, dl[at:]...)
	return set
}

// pageopsWriteLabels writes the shortest list of label ranges for the pages, or nothing when no
// document that took part had labels.
func (d *Document) pageopsWriteLabels(set pageopsLabelSet) error {
	if !set.any {
		return nil
	}
	nums := NewArray()
	for i, l := range set.pages {
		if i > 0 {
			p := set.pages[i-1]
			if p.style == l.style && p.prefix == l.prefix && l.num == p.num+1 {
				continue
			}
		}
		e := NewDict()
		if l.style != LabelNone {
			e.set("S", Name(string(rune(l.style))))
		}
		if l.prefix != "" {
			e.set("P", TextString(l.prefix))
		}
		if l.num != 1 {
			e.set("St", Int(l.num))
		}
		nums.push(Int(i))
		nums.push(e)
	}
	cat := d.Catalog()
	if nums.Len() == 0 {
		return cat.Delete("PageLabels")
	}
	root := NewDict()
	root.set("Nums", nums)
	return cat.Set("PageLabels", root)
}

// ---- form ---------------------------------------------------------------------------------------

// initUsedNames records the top-level field names of the target.
func (c *pageopsCopier) initUsedNames() {
	form := c.dst.Catalog().Dict("AcroForm")
	if form == nil {
		return
	}
	fields := form.Array("Fields")
	for i := 0; fields != nil && i < fields.Len(); i++ {
		if f, ok := fields.Get(i).(*Dict); ok {
			if s, ok := f.Text("T"); ok {
				c.usedNames[s.Text()] = true
			}
		}
	}
}

// prepareForm reads the source form: the names the target already uses, the source's defaults and which
// default resource names must change to stay free in the target.
func (c *pageopsCopier) prepareForm() {
	c.initUsedNames()
	c.srcForm = c.src.Catalog().Dict("AcroForm")
	if c.srcForm == nil {
		return
	}
	c.bakeApp = c.srcForm.BoolOr("NeedAppearances", false)
	dform := c.dst.Catalog().Dict("AcroForm")
	if dform == nil || dform.Dict("DR") == nil || c.srcForm.Dict("DR") == nil {
		return
	}
	// A font name of the source's /DR that the target's /DR uses already gets a free name; the default
	// appearance strings of the imported fields are rewritten to it (ISO 32000-2 12.7.4.3).
	dfonts := dform.Dict("DR").Dict("Font")
	sfonts := c.srcForm.Dict("DR").Dict("Font")
	if dfonts == nil || sfonts == nil {
		return
	}
	for _, k := range sfonts.Keys() {
		if dfonts.Has(k) {
			if c.drRename == nil {
				c.drRename = map[string]string{}
			}
			c.drRename[k] = pageopsFreeName(k, func(n string) bool { return dfonts.Has(n) || sfonts.Has(n) })
		}
	}
}

func pageopsFreeName(base string, taken func(string) bool) string {
	for k := 2; ; k++ {
		n := base + "_" + strconv.Itoa(k)
		if !taken(n) {
			return n
		}
	}
}

// attachFields adds the copied top-level fields to the target's /AcroForm /Fields, in the source's
// order, merges the default resources and sets what the target's form needs.
func (c *pageopsCopier) attachFields() error {
	if len(c.rootFields) == 0 {
		return nil
	}
	cat := c.dst.Catalog()
	form := cat.Dict("AcroForm")
	if form == nil {
		if err := cat.Set("AcroForm", NewDict()); err != nil {
			return err
		}
		form = cat.Dict("AcroForm")
	}
	if form.Array("Fields") == nil {
		if err := form.Set("Fields", NewArray()); err != nil {
			return err
		}
	}
	fields := form.Array("Fields")
	rootSet := map[Ref]bool{}
	for _, r := range c.rootFields {
		rootSet[r] = true
	}
	added := map[Ref]bool{}
	add := func(r Ref) error {
		if rootSet[r] && !added[r] {
			added[r] = true
			return fields.Append(r)
		}
		return nil
	}
	if c.srcForm != nil && !c.share {
		sf := c.srcForm.Array("Fields")
		for i := 0; sf != nil && i < sf.Len(); i++ {
			r, ok := sf.Raw(i).(Ref)
			if !ok {
				continue
			}
			if nr, ok := c.m[r.Number]; ok {
				if err := add(nr); err != nil {
					return err
				}
			}
			for _, w := range c.widgetInst[r.Number] {
				if err := add(w); err != nil {
					return err
				}
			}
		}
	}
	for _, r := range c.rootFields {
		if err := add(r); err != nil {
			return err
		}
	}
	if c.share {
		return nil
	}
	if form.Has("XFA") {
		if err := form.Delete("XFA"); err != nil {
			return err
		}
	}
	if c.needApp {
		if err := form.Set("NeedAppearances", Bool(true)); err != nil {
			return err
		}
	}
	return c.mergeDR(form)
}

// mergeDR adds the source form's default resources to the target's.
func (c *pageopsCopier) mergeDR(form *Dict) error {
	if c.srcForm == nil {
		return nil
	}
	sdr := c.srcForm.Dict("DR")
	if sdr == nil {
		return nil
	}
	if form.Dict("DR") == nil {
		if err := form.Set("DR", NewDict()); err != nil {
			return err
		}
	}
	ddr := form.Dict("DR")
	cats := sdr.Keys()
	sort.Strings(cats)
	for _, cat := range cats {
		sub := sdr.Dict(cat)
		if sub == nil {
			continue
		}
		if ddr.Dict(cat) == nil {
			if err := ddr.Set(cat, NewDict()); err != nil {
				return err
			}
		}
		dsub := ddr.Dict(cat)
		for _, name := range sub.Keys() {
			v, err := c.value(sub.Raw(name), 1)
			if err != nil {
				return err
			}
			if v == nil {
				continue
			}
			target := name
			if dsub.Has(name) {
				if cat == "Font" && c.drRename[name] != "" {
					target = c.drRename[name]
				} else {
					target = pageopsFreeName(name, dsub.Has)
				}
			}
			if err := dsub.Set(target, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeOCGs registers the optional content groups the copied content uses in the target's
// /OCProperties, hidden when the source's default configuration hides them.
func (c *pageopsCopier) writeOCGs() error {
	if len(c.ocgs) == 0 {
		return nil
	}
	cat := c.dst.Catalog()
	if cat.Dict("OCProperties") == nil {
		props := NewDict()
		props.set("OCGs", NewArray())
		props.set("D", NewDict())
		if err := cat.Set("OCProperties", props); err != nil {
			return err
		}
	}
	props := cat.Dict("OCProperties")
	if props.Array("OCGs") == nil {
		if err := props.Set("OCGs", NewArray()); err != nil {
			return err
		}
	}
	if props.Dict("D") == nil {
		if err := props.Set("D", NewDict()); err != nil {
			return err
		}
	}
	listed := map[int]bool{}
	ocgs := props.Array("OCGs")
	for i := 0; i < ocgs.Len(); i++ {
		if r, ok := ocgs.Raw(i).(Ref); ok {
			listed[r.Number] = true
		}
	}
	// Effective default visibility in the source (ISO 32000-2 8.11.4.3): /BaseState, then the /OFF and /ON lists.
	srcBase, srcOn, srcOff := true, map[int]bool{}, map[int]bool{}
	if sp := c.src.Catalog().Dict("OCProperties"); sp != nil {
		if sd := sp.Dict("D"); sd != nil {
			if bs, _ := sd.Name("BaseState"); bs == "OFF" {
				srcBase = false
			}
			pageopsRefNumbers(sd.Array("ON"), srcOn)
			pageopsRefNumbers(sd.Array("OFF"), srcOff)
		}
	}
	dstBase := true
	if bs, _ := props.Dict("D").Name("BaseState"); bs == "OFF" {
		dstBase = false
	}
	for _, g := range c.ocgs {
		if listed[g.ref.Number] {
			continue
		}
		listed[g.ref.Number] = true
		if err := ocgs.Append(g.ref); err != nil {
			return err
		}
		visible := srcBase
		if srcOff[g.num] {
			visible = false
		} else if srcOn[g.num] {
			visible = true
		}
		if visible == dstBase {
			continue
		}
		key := "OFF"
		if visible {
			key = "ON"
		}
		d := props.Dict("D")
		if d.Array(key) == nil {
			if err := d.Set(key, NewArray()); err != nil {
				return err
			}
		}
		if err := d.Array(key).Append(g.ref); err != nil {
			return err
		}
	}
	return nil
}

// pageopsRefNumbers adds the object numbers of the references in arr to set.
func pageopsRefNumbers(arr *Array, set map[int]bool) {
	if arr == nil {
		return
	}
	for i := 0; i < arr.Len(); i++ {
		if r, ok := arr.Raw(i).(Ref); ok {
			set[r.Number] = true
		}
	}
}
