package sign

// What an appearance paints, and what follows from that: whether an added
// annotation shows nothing, and whether a field was empty when the document was
// signed. These are lists of what is known to be harmless, not judgements: what
// the lists do not settle is not confirmed.

import (
	"math"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/lex"
)

// maxFormDepth bounds the forms drawn by forms that are looked into.
const maxFormDepth = 8

// look is one of the tests an appearance stream is put to.
type look uint8

const (
	// paintsNothing: nothing is painted, not even an empty string.
	paintsNothing look = iota
	// fillDraws: text and paths from the stream itself, as filling a field draws.
	fillDraws
)

// showed reports whether field num, which is no check box or radio button,
// showed something in the signed revision, on any widget of its field.
func (st *stepper) showed(num int) bool {
	first, _ := st.signed.doc.Object(num)
	top := dictOf(first)
	// A widget without a name of its own belongs to its parent's field.
	for i := 0; top != nil && i < maxFieldParents; i++ {
		if _, ok := top.Text("T"); ok {
			break
		}
		p := top.Dict("Parent")
		if p == nil {
			break
		}
		top = p
	}
	tree := st.shownUnder(top)
	return tree.shown || !tree.seen[num] && st.shownUnder(dictOf(first)).shown
}

// shownTree is what going through a field and all below it found.
type shownTree struct {
	shown bool
	seen  map[int]bool
}

// shownUnder goes through d once, however many of its widgets ask.
func (st *stepper) shownUnder(d *onepdf.Dict) shownTree {
	root := d.Ref().Number
	if tree, ok := st.shown[root]; ok && root != 0 {
		return tree
	}
	tree := shownTree{seen: map[int]bool{}}
	stack := []*onepdf.Dict{d}
	for len(stack) > 0 && !tree.shown {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !st.spend(1) {
			tree.shown = true
			return tree
		}
		if d == nil {
			continue
		}
		if n := d.Ref().Number; n != 0 {
			if tree.seen[n] {
				continue
			}
			tree.seen[n] = true
		}
		stack = append(stack, st.below(st.signed, d)...)
		// A selected entry, or an appearance that paints.
		tree.shown = d.Array("I").Len() > 0 || !st.appearances(d, paintsNothing)
	}
	if root != 0 && !st.ranOut() {
		if st.shown == nil {
			st.shown = map[int]shownTree{}
		}
		st.shown[root] = tree
	}
	return tree
}

// box reports a check box or radio button.
func (fi *fieldInfo) box() bool { return fi.ft == "Btn" && fi.ff&fieldPushButton == 0 }

// appearanceStreams calls f for the streams of d's appearances, normal,
// rollover and down, in every state, until it returns false.
func (st *stepper) appearanceStreams(d *onepdf.Dict, f func(*onepdf.Stream) bool) bool {
	ap := d.Dict("AP")
	for _, k := range []string{"N", "R", "D"} {
		switch n := ap.Get(k).(type) {
		case *onepdf.Stream:
			if !f(n) {
				return false
			}
		case *onepdf.Dict:
			for name := range n.All() {
				if !st.spend(1) {
					return false
				}
				if s, ok := n.Get(name).(*onepdf.Stream); ok && !f(s) {
					return false
				}
			}
		}
	}
	return true
}

// appearances reports whether every appearance of d passes the test.
func (st *stepper) appearances(d *onepdf.Dict, test look) bool {
	return st.appearanceStreams(d, func(s *onepdf.Stream) bool {
		return st.passes(s, test, 0)
	})
}

// operands is what stands before the next operator of a content stream; an
// array or a dictionary counts as one.
type operands struct {
	count, numbers      int
	first, last         lex.Kind
	firstName, lastName string
	depth               int
	dicts               uint64 // which of the open containers are dictionaries
}

// add takes a token that is no operator, raw being how it is written. It reports
// false for one that viewers could read in more than one way.
func (o *operands) add(tok lex.Token, raw []byte) bool {
	switch tok.Kind {
	case lex.ArrayClose, lex.DictClose:
		if o.depth == 0 {
			return false
		}
		o.depth--
		return (o.dicts>>o.depth&1 != 0) == (tok.Kind == lex.DictClose)
	case lex.BraceOpen, lex.BraceClose:
		return false
	case lex.Int, lex.Real:
		if !lex.PlainNumber(raw) {
			return false
		}
	}
	if o.depth == 0 {
		name := ""
		switch tok.Kind {
		case lex.Name:
			name = string(tok.Bytes)
		case lex.Int, lex.Real:
			o.numbers++
		}
		if o.count == 0 {
			o.first, o.firstName = tok.Kind, name
		}
		o.count++
		o.last, o.lastName = tok.Kind, name
	}
	if tok.Kind == lex.ArrayOpen || tok.Kind == lex.DictOpen {
		if o.depth == 64 {
			return false
		}
		o.dicts &^= 1 << o.depth
		if tok.Kind == lex.DictOpen {
			o.dicts |= 1 << o.depth
		}
		o.depth++
	}
	return true
}

// used forgets the operands an operator has taken.
func (o *operands) used() { *o = operands{} }

// oneName reports that the operands are one name and nothing else.
func (o *operands) oneName() bool { return o.count == 1 && o.last == lex.Name }

// isConstant reports a keyword that is an operand.
func isConstant(word []byte) bool {
	switch string(word) {
	case "true", "false", "null":
		return true
	}
	return false
}

// rectangle reads four finite numbers as a rectangle that has an area, its
// lower left corner first.
func rectangle(a *onepdf.Array) (r [4]float64, ok bool) {
	if a.Len() != 4 {
		return r, false
	}
	for i := range r {
		r[i] = a.Real(i, math.NaN())
		if math.IsNaN(r[i]) || math.IsInf(r[i], 0) {
			return r, false
		}
	}
	r = [4]float64{min(r[0], r[2]), min(r[1], r[3]), max(r[0], r[2]), max(r[1], r[3])}
	return r, r[0] < r[2] && r[1] < r[3]
}

// redrawEntries are what a viewer can build a widget's look from.
var redrawEntries = []string{"V", "DV", "RV", "MK", "Opt", "AS"}

// signatureField reports a signature field, or a widget of one, by its own type
// or the one it inherits.
func signatureField(d *onepdf.Dict) bool {
	for i := 0; d != nil && i < maxFieldParents; i++ {
		if t, ok := d.Name("FT"); ok {
			return t == "Sig"
		}
		d = d.Dict("Parent")
	}
	return false
}

// bare reports that a field or widget has none of the entries a viewer could
// redraw it from. A signature dictionary as a signature field's value draws
// nothing; any other value counts.
func bare(d *onepdf.Dict) bool {
	sig := signatureField(d)
	for _, k := range redrawEntries {
		if has(d, k) && !(sig && k == "V" && signatureValues(d)) {
			return false
		}
	}
	return true
}

// signatureValues reports that every value d has, its own or inherited, is a
// signature dictionary.
func signatureValues(d *onepdf.Dict) bool {
	for i := 0; d != nil && i < maxFieldParents; i++ {
		// A stream is not one, though it has a dictionary.
		if v, _ := d.Get("V").(*onepdf.Dict); d.Has("V") && !signatureDict(v) {
			return false
		}
		d = d.Dict("Parent")
	}
	return d == nil
}

// signatureDict reports a dictionary that says it is a signature or holds one.
func signatureDict(d *onepdf.Dict) bool {
	t, _ := d.Name("Type")
	return d != nil && (t == "Sig" || t == "DocTimeStamp" || d.Get("Contents") != nil)
}

// widgetShowsNothing is the test for a widget, or a field: nothing to redraw it
// from, no area, and no appearance. A signature field may have appearances that
// paint nothing. With an area, viewers draw marks of their own for some,
// whatever the appearance holds.
func (st *stepper) widgetShowsNothing(d *onepdf.Dict) bool {
	switch {
	case !bare(d) || hasArea(d):
		return false
	case !d.Has("AP"):
		return true
	case !signatureField(d) || !streamAppearances(d.Dict("AP")):
		return false
	}
	return st.appearances(d, paintsNothing)
}

// streamAppearances reports an /AP whose normal appearance is one stream, or a
// viewer makes up its own, and whose other entries are streams too.
func streamAppearances(ap *onepdf.Dict) bool {
	if _, ok := ap.Get("N").(*onepdf.Stream); !ok {
		return false
	}
	for k := range ap.All() {
		if _, ok := ap.Get(k).(*onepdf.Stream); !ok {
			return false
		}
	}
	return true
}

// fieldShowsNothing is the test for a field added since signing, which need
// not be a widget itself.
func (st *stepper) fieldShowsNothing(d *onepdf.Dict) bool {
	if !d.Has("Subtype") && !d.Has("Rect") {
		return bare(d) && !d.Has("AP")
	}
	return st.widgetShowsNothing(d)
}

// signatureShowsNothing is the test for the widget of a signature or time-stamp
// added later. The field shows nothing only if it, when it is itself a widget,
// and every widget below it do; what cannot be read or gone through shows something.
func (st *stepper) signatureShowsNothing(d *onepdf.Dict) bool {
	seen := map[int]bool{}
	stack := []*onepdf.Dict{d}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if d == nil || !st.spend(1) {
			return false
		}
		if n := d.Ref().Number; n != 0 {
			if seen[n] {
				continue
			}
			seen[n] = true
		}
		if d.Has("Subtype") || d.Has("Rect") {
			if !st.widgetShowsNothing(d) {
				return false
			}
		} else if !bare(d) {
			return false
		}
		if !d.Has("Kids") {
			continue
		}
		kids := d.Array("Kids")
		if kids == nil || !st.spend(kids.Len()>>2) {
			return false
		}
		for i := range kids.Len() {
			stack = append(stack, dictOf(kids.Get(i)))
		}
	}
	return true
}

// fieldTree calls f for d and every field and widget below it until it returns
// false. What cannot be read or gone through fails.
func (st *stepper) fieldTree(d *onepdf.Dict, f func(*onepdf.Dict) bool) bool {
	seen := map[int]bool{}
	stack := []*onepdf.Dict{d}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if d == nil || !st.spend(1) {
			return false
		}
		if n := d.Ref().Number; n != 0 {
			if seen[n] {
				continue
			}
			seen[n] = true
		}
		if !f(d) {
			return false
		}
		if !d.Has("Kids") {
			continue
		}
		kids := d.Array("Kids")
		if kids == nil || !st.spend(kids.Len()>>2) {
			return false
		}
		for i := range kids.Len() {
			stack = append(stack, dictOf(kids.Get(i)))
		}
	}
	return true
}

// fieldTreeShowsNothing is the test for a field that an update put in the form,
// whether or not a page lists it or its widgets.
func (st *stepper) fieldTreeShowsNothing(d *onepdf.Dict) bool {
	return st.fieldTree(d, st.fieldShowsNothing)
}

// treeSelfContained is selfContained for a field and all below it.
func (st *stepper) treeSelfContained(d *onepdf.Dict) bool {
	return st.fieldTree(d, st.selfContained)
}

// selfContained reports that every name d's appearances use is found in the
// resources of the stream that uses it, and so on in the forms, patterns, soft
// masks and Type 3 glyphs they draw with. A name looked up elsewhere can be
// given a new meaning by a later update.
func (st *stepper) selfContained(d *onepdf.Dict) bool {
	done := map[onepdf.Object]bool{}
	return st.appearanceStreams(d, func(s *onepdf.Stream) bool {
		return signatureValues(d) && isForm(s.Dict()) && st.namesFound(s, s.Dict().Dict("Resources"), 0, done)
	})
}

func (st *stepper) namesFound(s *onepdf.Stream, res *onepdf.Dict, depth int, done map[onepdf.Object]bool) bool {
	if done[s] {
		return true
	}
	if depth > maxFormDepth {
		return false
	}
	done[s] = true
	if otherData(s.Dict()) {
		return false
	}
	data, err := s.Decode()
	if err != nil || !st.spend(1+len(data)>>6) {
		return false
	}
	var (
		lx   lex.Lexer
		args operands
	)
	used := func(category, name string) bool {
		return st.resourceFound(res, category, name, depth, done)
	}
	// one looks up the only operand, which must be a name.
	one := func(category string) bool {
		return args.oneName() && used(category, args.lastName)
	}
	lx.Reset(data)
	for {
		tok := lx.Next()
		if !st.spend(1) {
			return false
		}
		switch tok.Kind {
		case lex.EOF:
			return args.depth == 0
		case lex.Error:
			return false
		case lex.Keyword:
			if !isConstant(tok.Bytes) {
				break
			}
			fallthrough
		default:
			if !args.add(tok, data[tok.Start:tok.End]) {
				return false
			}
			continue
		}
		if args.depth != 0 {
			return false
		}
		ok := true
		switch string(tok.Bytes) {
		case "BI":
			return false // the data of an inline image does not lex
		case "Tf":
			ok = args.count == 2 && args.numbers == 1 && args.first == lex.Name && used("Font", args.firstName)
		case "Do":
			ok = one("XObject")
		case "gs":
			ok = one("ExtGState")
		case "sh":
			ok = one("Shading")
		case "cs", "CS":
			switch args.lastName {
			case "DeviceGray", "DeviceRGB", "DeviceCMYK", "Pattern":
				ok = args.oneName()
			default:
				ok = one("ColorSpace")
			}
		case "scn", "SCN":
			// Colour components, then the name of a pattern if there is one.
			switch {
			case args.numbers == args.count:
			case args.numbers == args.count-1 && args.last == lex.Name:
				ok = used("Pattern", args.lastName)
			default:
				ok = false
			}
		case "BDC", "DP":
			// A tag, then properties: written out, or named in the resources.
			ok = args.count == 2 && args.first == lex.Name &&
				(args.last == lex.DictOpen || args.last == lex.Name && used("Properties", args.lastName))
		}
		if !ok {
			return false
		}
		args.used()
	}
}

// resourceFound reports that res defines the name, and that what it defines is
// itself self-contained.
func (st *stepper) resourceFound(res *onepdf.Dict, category, name string, depth int, done map[onepdf.Object]bool) bool {
	entries := res.Dict(category)
	if entries.Get(name) == nil {
		return false
	}
	// inside looks into a stream that brings its own names.
	inside := func(o onepdf.Object) bool {
		s, ok := o.(*onepdf.Stream)
		return !ok || st.namesFound(s, s.Dict().Dict("Resources"), depth+1, done)
	}
	switch category {
	case "XObject":
		s, ok := entries.Get(name).(*onepdf.Stream)
		if !ok || otherData(s.Dict()) {
			return false
		}
		t, _ := s.Dict().Name("Subtype")
		return t == "Image" || inside(s)
	case "Pattern":
		return inside(entries.Get(name)) // a shading pattern is no stream
	case "ExtGState":
		return inside(entries.Dict(name).Dict("SMask").Get("G"))
	case "Font":
		font := entries.Dict(name)
		if t, _ := font.Name("Subtype"); t != "Type3" {
			return font != nil
		}
		// A font is walked once, however often it is used.
		if done[font] {
			return true
		}
		done[font] = true
		glyphs := font.Dict("CharProcs")
		keys := glyphs.Keys()
		if !st.spend(1 + len(keys)) {
			return false
		}
		for _, k := range keys {
			s, ok := glyphs.Get(k).(*onepdf.Stream)
			if !ok || !st.namesFound(s, font.Dict("Resources"), depth+1, done) {
				return false
			}
		}
	}
	return true
}

// showsNothing reports that a viewer draws nothing for an added annotation.
func (st *stepper) showsNothing(d *onepdf.Dict) bool {
	if d == nil {
		return false
	}
	switch t, _ := d.Name("Subtype"); t {
	case "Widget":
		return st.widgetShowsNothing(d)
	case "Popup":
		open, _ := d.Get("Open").(onepdf.Bool)
		return !d.Has("AP") && !bool(open)
	case "Link":
		return !d.Has("AP") && noBorder(d)
	}
	return false
}

// quiet reports that an added annotation or field acts only by following one
// link, if at all.
func quiet(d *onepdf.Dict) bool {
	if d.Has("AA") || d.Has("PA") {
		return false
	}
	if !d.Has("A") {
		return true
	}
	a := d.Dict("A")
	s, _ := a.Name("S")
	return (s == "URI" || s == "GoTo") && !a.Has("Next")
}

// fillFits reports whether the appearances a fill brought are of the kind that
// stays in its box.
func (st *stepper) fillFits(signed, now *onepdf.Dict) bool {
	_, area := rectangle(signed.Array("Rect"))
	return streamAppearances(now.Dict("AP")) && st.appearanceStreams(now, func(s *onepdf.Stream) bool { return st.drawsInBox(s, area) })
}

// drawsInBox reports an appearance stream with a bounding box with sides that
// are not tiny and a usable matrix, that draws only what a fill draws. Where
// its widget has no area to paint in, it paints nothing.
func (st *stepper) drawsInBox(s *onepdf.Stream, area bool) bool {
	box, ok := rectangle(s.Dict().Array("BBox"))
	if !ok || box[2]-box[0] < minFillSide || box[3]-box[1] < minFillSide || !invertible(s.Dict()) {
		return false
	}
	for _, v := range box {
		if math.Abs(v) > maxFillNumber {
			return false
		}
	}
	return st.passes(s, fillDraws, 0) && (area || st.passes(s, paintsNothing, 0))
}

// invertible reports a form whose /Matrix is absent or six numbers, none too
// large for a fill, with an inverse.
func invertible(form *onepdf.Dict) bool {
	if !form.Has("Matrix") {
		return true
	}
	a := form.Array("Matrix")
	if a.Len() != 6 {
		return false
	}
	var m [6]float64
	for i := range m {
		m[i] = a.Real(i, math.NaN())
		if math.IsNaN(m[i]) || math.Abs(m[i]) > maxFillNumber {
			return false
		}
	}
	det := float64(m[0]*m[3]) - float64(m[1]*m[2])
	return det != 0 && !math.IsNaN(det) && !math.IsInf(det, 0)
}

// dangles reports whether judging an annotation or field of the newer revision
// meets a reference to an object that revision does not hold: a later update
// could define it, and so change what was judged.
func (st *stepper) dangles(d *onepdf.Dict) bool {
	var stack []onepdf.Object
	for i := 0; d != nil && i < maxFieldParents; i++ {
		if !st.spend(d.Len() >> 2) {
			return true
		}
		for k, v := range d.All() {
			// The page is not judged, a field's kids are judged themselves
			// and the chain of parents is followed here.
			if k != "P" && k != "Kids" && k != "Parent" {
				stack = append(stack, v)
			}
		}
		if r, ok := d.Raw("Parent").(onepdf.Ref); ok && !present(st.b, r.Number) {
			return true
		}
		d = d.Dict("Parent")
	}
	seen := map[int]bool{}
	for len(stack) > 0 {
		o := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !st.spend(1) {
			return true
		}
		r, ok := o.(onepdf.Ref)
		if !ok {
			if _, stream := o.(*onepdf.Stream); !stream {
				st.children(o, func(x onepdf.Object) { stack = append(stack, x) })
			}
			continue
		}
		if !present(st.b, r.Number) {
			return true
		}
		if seen[r.Number] {
			continue
		}
		seen[r.Number] = true
		x, _ := st.b.doc.Object(r.Number)
		switch t, _ := dictOf(x).Name("Type"); t {
		case "Page", "Pages", "Catalog":
		default:
			stack = append(stack, x)
		}
	}
	return false
}
