package sign

// What a later revision may show. The principle: without a signing key nobody
// changes what a page shows and keeps a valid result. So beyond filling a field
// that was empty, an addition is accepted only when it shows nothing or is a
// signature that leads to a trusted certificate. Everything else, text markup
// included, is reported as content the
// check could not confirm, without trying to work out what a viewer would draw.
//
// A viewer draws annotations and fields that have no appearance stream from
// their other entries, so a missing /AP alone never means "shows nothing".

import (
	"math"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/lex"
)

const uncheckedReason = "visible content was added after signing, and the check couldn't confirm that it leaves the page's content readable and unchanged"

const (
	maxFieldParents = 32

	flagNoZoom   = 1 << 3
	flagNoRotate = 1 << 4

	fieldReadOnly   = 1 << 0
	fieldPushButton = 1 << 16
	// Flags that hold for a field if it or anything above it sets them.
	fieldStrict = fieldReadOnly | fieldPushButton
)

// judge records a change that shows something or not, at a permission that lets it through or not.
func (st *stepper) judge(num int, cat ChangeCategory, permitted, confirmed bool, desc string) {
	switch {
	case !permitted:
		st.add(num, cat, false, desc)
	case !confirmed:
		st.unchecked(num, cat, desc)
	default:
		st.add(num, cat, true, desc)
	}
}

// unchecked records a change that may alter what a page shows.
func (st *stepper) unchecked(num int, cat ChangeCategory, what string) {
	if st.final && (st.refused || st.warned) {
		return // said by a step
	}
	if st.ranOut() {
		return // unfinished, which is reported as such
	}
	allowed := st.v.cfg.allowUnchecked
	st.unconfirmed = st.unconfirmed || !allowed
	first := !st.warned
	if first {
		st.warned = true
		st.out.Warnings = append(st.out.Warnings, uncheckedReason)
	}
	st.list(Change{Object: num, Category: cat, Allowed: allowed, Unchecked: true, Description: uncheckedReason + ": " + what},
		first && !st.refused)
}

// hasArea reports whether an annotation may have somewhere to draw. It has
// none only when its rectangle is stated and empty, and it is not one that is
// drawn at a fixed size or upright whatever the rectangle (ISO 32000-2 12.5.3).
func hasArea(d *onepdf.Dict) bool {
	if d.IntOr("F", 0)&(flagNoZoom|flagNoRotate) != 0 {
		return true
	}
	a := d.Array("Rect")
	if a.Len() != 4 {
		return true
	}
	x0, y0, x1, y1 := a.Real(0, math.NaN()), a.Real(1, math.NaN()), a.Real(2, math.NaN()), a.Real(3, math.NaN())
	return !(x0 == x1 || y0 == y1)
}

// has reports whether the field or one of its ancestors gives the entry.
func has(d *onepdf.Dict, key string) bool {
	for i := 0; d != nil && i < maxFieldParents; i++ {
		if d.Has(key) {
			return true
		}
		d = d.Dict("Parent")
	}
	return d != nil // an endless chain is not known to lack it
}

// noBorder reports a link whose border width is stated to be zero: left unstated it is 1.
func noBorder(d *onepdf.Dict) bool {
	stated := false
	if d.Has("BS") {
		bs := d.Dict("BS")
		if bs == nil || bs.RealOr("W", 1) != 0 {
			return false
		}
		stated = true
	}
	if d.Has("Border") {
		b := d.Array("Border")
		if b.Len() < 3 || b.Real(2, 1) != 0 {
			return false
		}
		stated = true
	}
	return stated
}

// emptyValue reports a field value that a person has not filled in: none, a
// string of nothing or of a lone byte order mark or, for a choice field, an
// empty array, as nothing is selected then. It goes by the bytes of a string: a
// string that decodes to no text may still be drawn.
func emptyValue(ft onepdf.Name, v onepdf.Object) bool {
	switch x := v.(type) {
	case nil:
		return true
	case onepdf.String:
		return x == "" || x == "\xfe\xff" || x == "\xef\xbb\xbf"
	case *onepdf.Array:
		return ft == "Ch" && x.Len() == 0
	}
	return false
}

// noValue reports a value that gives a field nothing to show, whatever its
// type: an empty one, an empty name or an empty list.
func noValue(v onepdf.Object) bool {
	switch x := v.(type) {
	case onepdf.Name:
		return x == ""
	case *onepdf.Array:
		return x.Len() == 0
	}
	return emptyValue("", v)
}

// valueOfType reports whether a value is what a field of type ft takes.
func (st *stepper) valueOfType(ft onepdf.Name, v onepdf.Object) bool {
	switch x := v.(type) {
	case nil:
		return true
	case onepdf.String:
		return ft == "Tx" || ft == "Ch"
	case *onepdf.Stream:
		return ft == "Tx"
	case onepdf.Name:
		return ft == "Btn"
	case *onepdf.Array:
		if ft != "Ch" || !st.spend(x.Len()) {
			return false
		}
		for i := range x.Len() {
			if _, ok := x.Get(i).(onepdf.String); !ok {
				return false
			}
		}
		return true
	}
	return false
}

func (st *stepper) sameValue(x, y onepdf.Object) bool {
	if a, ok := x.(onepdf.String); ok {
		// The bytes, not the text: the same text can be spelled so that a
		// viewer draws more than is read here.
		b, ok := y.(onepdf.String)
		return ok && a == b
	}
	return st.equal(x, y)
}

// suppliesSigned reports whether the form's default resources gained a name
// that the signed revision uses without defining it: in a default appearance,
// or in a stored appearance that lacks it in its own resources. A viewer then
// draws with whatever the update supplies under that name.
func (st *stepper) suppliesSigned(oldDR, newDR *onepdf.Dict) bool {
	if !st.spend(newDR.Len() >> 2) {
		return true
	}
	for _, category := range newDR.Keys() {
		for _, name := range newDR.Dict(category).Keys() {
			if !st.spend(1) {
				return true
			}
			if oldDR.Dict(category).Has(name) {
				continue
			}
			if st.left == nil {
				st.readLeftNames()
			}
			if st.leftAny || st.left[onepdf.Name(name)] || st.leftDA[onepdf.Name(name)] && !st.onlySignatureFields() {
				return true
			}
		}
	}
	return false
}

// readLeftNames collects the names that the signed revision leaves to the
// form's default resources.
func (st *stepper) readLeftNames() {
	st.left, st.leftDA = map[onepdf.Name]bool{}, map[onepdf.Name]bool{}
	doc := st.signed.doc
	var stack []onepdf.Object
	for _, n := range st.objectsOf(st.signed) {
		o, _ := st.load(st.signed, n)
		stack = append(stack[:0], o)
		for len(stack) > 0 {
			o = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !st.spend(1) {
				st.leftAny = true
				return
			}
			st.children(o, func(x onepdf.Object) { stack = append(stack, x) })
			d := dictOf(o)
			if d == nil {
				continue
			}
			if da, ok := doc.Resolve(d.Raw("DA")).(onepdf.String); ok {
				// An annotation other than a widget draws with its own.
				names := st.leftDA
				if t, ok := d.Name("Subtype"); ok && t != "Widget" {
					names = st.left
				}
				st.leaves([]byte(da), nil, names)
			}
			aps := d.Dict("AP")
			if !st.spend(aps.Len() >> 2) {
				st.leftAny = true
				return
			}
			for _, ap := range aps.All() {
				ap = doc.Resolve(ap)
				if states, ok := ap.(*onepdf.Dict); ok {
					if !st.spend(states.Len() >> 2) {
						st.leftAny = true
						return
					}
					for _, state := range states.All() {
						st.leftByStream(doc.Resolve(state))
					}
				}
				st.leftByStream(ap)
			}
		}
	}
}

func (st *stepper) leftByStream(o onepdf.Object) {
	if s, ok := o.(*onepdf.Stream); ok {
		st.leftBy(s, 0, map[onepdf.Object]bool{})
	}
}

// leftBy notes the names that s, and whatever it draws with, leaves undefined
// in its own resources.
func (st *stepper) leftBy(s *onepdf.Stream, depth int, done map[onepdf.Object]bool) {
	if done[s] || st.leftAny {
		return
	}
	done[s] = true
	if depth > maxFormDepth || otherData(s.Dict()) {
		st.leftAny = true
		return
	}
	data, err := s.Decode()
	if err != nil {
		st.leftAny = true
		return
	}
	res := s.Dict().Dict("Resources")
	st.leaves(data, res, st.left)
	st.leftByResources(data, res, depth, done)
}

// leaves notes in names those in data that own does not define at all.
func (st *stepper) leaves(data []byte, own *onepdf.Dict, names map[onepdf.Name]bool) {
	// A default appearance is a string that many fields can share.
	if !st.spend(len(data) >> 6) {
		st.leftAny = true
		return
	}
	var lx lex.Lexer
	lx.Reset(data)
	for {
		switch tok := lx.Next(); {
		case tok.Kind == lex.EOF:
			return
		case tok.Kind == lex.Keyword && string(tok.Bytes) == "BI":
			// Inline image data does not lex; what follows it is not known.
			st.leftAny = true
			return
		case tok.Kind == lex.Name:
			defined := false
			for _, category := range own.Keys() {
				if !st.spend(1) {
					st.leftAny = true
					return
				}
				defined = defined || own.Dict(category).Get(string(tok.Bytes)) != nil
			}
			if !defined {
				names[onepdf.Name(tok.Bytes)] = true
			}
		}
	}
}

// leftByResources goes by the operator that uses a name: defined under another
// category, it is not defined for that use. It goes on into the forms,
// patterns, soft masks and Type 3 glyphs so used.
func (st *stepper) leftByResources(data []byte, res *onepdf.Dict, depth int, done map[onepdf.Object]bool) {
	var (
		lx   lex.Lexer
		args operands
	)
	used := func(category, name string) {
		entries := res.Dict(category)
		if entries.Get(name) == nil {
			st.left[onepdf.Name(name)] = true
			return
		}
		into := func(o onepdf.Object) {
			if s, ok := o.(*onepdf.Stream); ok {
				if t, _ := s.Dict().Name("Subtype"); t != "Image" {
					st.leftBy(s, depth+1, done)
				}
			}
		}
		switch category {
		case "XObject", "Pattern":
			into(entries.Get(name))
		case "ExtGState":
			into(entries.Dict(name).Dict("SMask").Get("G"))
		case "Font":
			font := entries.Dict(name)
			if t, _ := font.Name("Subtype"); t != "Type3" || done[font] {
				return
			}
			done[font] = true
			glyphs := font.Dict("CharProcs")
			if !st.spend(glyphs.Len()) {
				st.leftAny = true
				return
			}
			for _, k := range glyphs.Keys() {
				if s, ok := glyphs.Get(k).(*onepdf.Stream); ok {
					if !s.Dict().Has("Resources") {
						st.leftByGlyph(s, font.Dict("Resources"), depth+1, done)
					} else {
						st.leftBy(s, depth+1, done)
					}
				}
			}
		}
	}
	lx.Reset(data)
	for !st.leftAny {
		tok := lx.Next()
		if !st.spend(1) {
			st.leftAny = true
			return
		}
		switch tok.Kind {
		case lex.EOF:
			return
		case lex.Keyword:
			if !isConstant(tok.Bytes) {
				break
			}
			fallthrough
		default:
			if !args.add(tok, data[tok.Start:tok.End]) {
				args.used()
			}
			continue
		}
		switch string(tok.Bytes) {
		case "Tf":
			if args.first == lex.Name {
				used("Font", args.firstName)
			}
		case "Do":
			if args.last == lex.Name {
				used("XObject", args.lastName)
			}
		case "gs":
			if args.last == lex.Name {
				used("ExtGState", args.lastName)
			}
		case "sh":
			if args.last == lex.Name {
				used("Shading", args.lastName)
			}
		case "cs", "CS":
			switch args.lastName {
			case "DeviceGray", "DeviceRGB", "DeviceCMYK", "Pattern":
			default:
				if args.last == lex.Name {
					used("ColorSpace", args.lastName)
				}
			}
		case "scn", "SCN":
			if args.last == lex.Name {
				used("Pattern", args.lastName)
			}
		case "BDC", "DP":
			if args.last == lex.Name {
				used("Properties", args.lastName)
			}
		}
		args.used()
	}
}

// leftByGlyph is leftBy for a Type 3 glyph that takes its names from its font.
func (st *stepper) leftByGlyph(s *onepdf.Stream, res *onepdf.Dict, depth int, done map[onepdf.Object]bool) {
	if done[s] || st.leftAny {
		return
	}
	done[s] = true
	if depth > maxFormDepth || otherData(s.Dict()) {
		st.leftAny = true
		return
	}
	data, err := s.Decode()
	if err != nil {
		st.leftAny = true
		return
	}
	st.leaves(data, res, st.left)
	st.leftByResources(data, res, depth, done)
}

// onlySignatureFields reports that nothing in the signed revision takes text
// settings from the form: every field and widget, those on pages that the form
// does not list included, is a signature field all the way up, and there is no
// free text annotation without a default appearance of its own.
func (st *stepper) onlySignatureFields() bool {
	if st.sigOnly == nil {
		only := st.readSignatureOnly()
		st.sigOnly = &only
	}
	return *st.sigOnly
}

func (st *stepper) readSignatureOnly() bool {
	doc := st.signed.doc
	type node struct {
		d     *onepdf.Dict
		typed bool // a field above it in the tree says it is a signature
	}
	// signature reports whether d, and everything it names as a parent, agrees
	// that it belongs to a signature field.
	signature := func(d *onepdf.Dict, typed bool) bool {
		for i := 0; d != nil; i++ {
			if i == maxFieldParents || !st.spend(1) {
				return false
			}
			if d.Has("FT") {
				if t, _ := d.Name("FT"); t != "Sig" {
					return false
				}
				typed = true
			}
			d = d.Dict("Parent")
		}
		return typed
	}
	var stack []node
	for _, f := range st.rawList(st.signed, doc.Catalog().Dict("AcroForm"), "Fields") {
		if d := dictOf(doc.Resolve(f)); d != nil {
			stack = append(stack, node{d: d})
		}
	}
	seen := map[int]bool{}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if num := n.d.Ref().Number; num != 0 {
			if seen[num] {
				continue
			}
			seen[num] = true
		}
		if !signature(n.d, n.typed) {
			return false
		}
		for _, k := range st.rawList(st.signed, n.d, "Kids") {
			if d := dictOf(doc.Resolve(k)); d != nil {
				stack = append(stack, node{d: d, typed: true})
			}
		}
	}
	_, leaves := st.pages(st.signed)
	for _, p := range leaves {
		for _, a := range st.rawList(st.signed, p, "Annots") {
			d := dictOf(doc.Resolve(a))
			switch t, _ := d.Name("Subtype"); {
			case t == "Widget" && !signature(d, false):
				return false
			case t == "FreeText" && d.Get("DA") == nil:
				return false
			}
		}
	}
	return !st.ranOut()
}

// trustedSignature reports whether value, in the revision being looked at, is a
// signature that verifies, leads to a certificate the caller trusts and covers
// that revision, whose index is rev.
func (st *stepper) trustedSignature(value onepdf.Object) bool {
	if value == nil {
		return false
	}
	num := 0
	if r, ok := value.(onepdf.Ref); ok {
		num = r.Number
		value = st.b.doc.Resolve(r)
	}
	// The comparison of the two ends looks back at a signature a step judged:
	// it need not cover the updates that came after it.
	if st.final && st.trusted[num] {
		return true
	}
	dict, ok := value.(*onepdf.Dict)
	if !ok || !st.spend(len(st.v.sigs)) {
		return false
	}
	for _, o := range st.v.sigs {
		if o.kind != KindSignature || o.covered < st.rev || num != 0 && o.dict.Ref().Number != num {
			continue
		}
		st.asRead = true
		same := st.equal(dict, o.dict)
		st.asRead = false
		if same && st.v.sound(o) {
			if num != 0 {
				st.trusted[num] = true
			}
			return true
		}
	}
	return false
}

// sound reports whether a later signature may be accepted as a change: its
// cryptography, chain, key usage and revocation hold, whatever changed after it.
// An embedded time-stamp that is untrusted or broken is left aside, since it
// gives nobody without a key a way to change the page. Its time is not used for
// the chain: check takes a time only from a time-stamp that is itself valid.
// The signature's own verdict still requires the time-stamp.
func (v *verifier) sound(s *Signature) bool {
	ok, done := v.soundness[s]
	if !done {
		ok = v.signerPasses(v.check(s))
		if v.soundness == nil {
			v.soundness = map[*Signature]bool{}
		}
		v.soundness[s] = ok
	}
	return ok
}
