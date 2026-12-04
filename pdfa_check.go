package onepdf

import (
	"context"
	"fmt"
	"math"
)

// The PDF/A check. It reads the whole document once: every object reachable from the catalog and the
// Info dictionary gets the object-level rules of ISO 19005-2 6.1, then the catalog, the page tree and everything
// a page uses is walked by role (fonts, colour spaces, images, graphics states, annotations, actions,
// content streams). Clause numbers are those of ISO 19005-2; part 3 uses the same ones.

const (
	pdfaPerKind = 20
	pdfaMax     = 2000
)

type pdfaUse struct {
	obj, page int
}

type pdfaCheck struct {
	d       *Document
	ctx     context.Context
	o       pdfaConfig
	dropEnc bool
	saving  bool // a save writes the /ID itself
	// collectOnly stops the run once the colour spaces, defaults and intent are known: the font checks that
	// follow only add findings.
	collectOnly bool
	seenAct     map[*Dict]bool
	actions     []Object
	sepSig      map[string]string // Separation colour names with the alternate and tint transform they were first defined with
	refCtx      map[int][2]string // the container key and key an object was first referenced under

	out   []pdfaViolation
	kinds map[string]int
	full  bool

	page int // page being walked, -1 outside pages

	intent    string // colour space of the output intent profile: "RGB", "CMYK", "GRAY", "" when none
	hasIntent bool
	uses      map[string]pdfaUse // device colour spaces used, by name
	defaults  map[string]*pdfaDefaults

	transparency *pdfaUse // first use of transparency
	pageGroupCS  bool     // every transparency page has a group /CS

	seenRes   map[*Dict]bool
	seenObj   map[int]bool
	seenFonts map[*Dict]bool
	seenForm  map[int]bool
	seenCS    map[int]bool
	seenICC   map[int]bool

	fontStrings map[*Dict][][]byte // strings shown with each font, for the .notdef rule
	fontObj     map[*Dict]int
	fonts       []*Dict
}

// pdfaDefaults counts the resource dictionaries that carry DefaultRGB, DefaultGray or DefaultCMYK.
type pdfaDefaults struct{ with, without int }

func (c *pdfaCheck) add(clause, kind string, obj int, format string, args ...any) {
	if c.full {
		return
	}
	k := clause + "|" + kind
	c.kinds[k]++
	if c.kinds[k] > pdfaPerKind {
		return
	}
	if len(c.out) >= pdfaMax {
		c.full = true
		return
	}
	c.out = append(c.out, pdfaViolation{Clause: clause, Message: fmt.Sprintf(format, args...), Object: obj, Page: c.page})
}

func (c *pdfaCheck) addAt(page int, clause, kind string, obj int, format string, args ...any) {
	old := c.page
	c.page = page
	c.add(clause, kind, obj, format, args...)
	c.page = old
}

// checkRun runs the whole check on d as it stands.
func (d *Document) checkRun(ctx context.Context, o pdfaConfig, dropEnc, saving bool) []pdfaViolation {
	c := &pdfaCheck{d: d, ctx: ctx, o: o, dropEnc: dropEnc, saving: saving, seenAct: map[*Dict]bool{}, kinds: map[string]int{}, page: -1,
		uses: map[string]pdfaUse{}, defaults: map[string]*pdfaDefaults{},
		seenRes: map[*Dict]bool{}, seenObj: map[int]bool{}, seenFonts: map[*Dict]bool{}, seenForm: map[int]bool{},
		seenCS: map[int]bool{}, seenICC: map[int]bool{}, fontStrings: map[*Dict][][]byte{}, fontObj: map[*Dict]int{}}
	defer func() {
		if r := recover(); r != nil {
			c.page = -1
			c.add("6.1.7.1", "internal", -1, "the check could not read the file: %v", r)
		}
	}()
	c.run()
	return c.out
}

func (c *pdfaCheck) run() {
	c.fileLevel()
	order := c.reach()
	for _, n := range order {
		if c.ctx.Err() != nil {
			return
		}
		c.object(n)
	}
	for _, a := range c.actions {
		c.action(c.d.Resolve(a), c.refNum(a))
	}
	c.catalog()
	c.pages()
	c.deviceColour()
	if c.collectOnly {
		return // the callers that only want the colour spaces and intent never read the findings
	}
	c.notdef()
	c.widthsShown()
	c.toUnicodeValues()
}

func (c *pdfaCheck) fileLevel() {
	d := c.d
	if v := d.hdrVer; v != "" {
		if _, ok := parseVersion(v); !ok || versionLess("1.7", v) || versionLess(v, "1.0") {
			c.add("6.1.2", "header", -1, "the header names version %s: PDF/A-%d is based on PDF 1.7 and earlier", v, c.o.part())
		}
	}
	if !d.trailer.Has("ID") && !c.saving {
		c.add("6.1.3", "id", -1, "the trailer has no /ID")
	}
	if d.Encrypted() && !c.dropEnc {
		c.add("6.1.3", "encrypt", -1, "the file is encrypted: PDF/A forbids /Encrypt")
	}
}

// reach lists the objects reachable from the trailer's /Root and /Info in breadth-first order, with the
// references that lead nowhere reported where the part is needed.
func (c *pdfaCheck) reach() []int {
	d := c.d
	var order []int
	queue := []int{}
	push := func(n int) {
		if n > 0 && !c.seenObj[n] {
			c.seenObj[n] = true
			queue = append(queue, n)
		}
	}
	for _, k := range []string{"Root", "Info"} {
		if r, ok := d.trailer.Raw(k).(Ref); ok {
			push(r.Number)
		}
	}
	for qi := 0; qi < len(queue); qi++ {
		n := queue[qi]
		order = append(order, n)
		o, err := d.Object(n)
		if err != nil || o == nil {
			continue
		}
		c.refs(n, o, push)
		if len(order) > 1<<22 {
			break
		}
	}
	return order
}

type pdfaFrame struct {
	o      Object
	parent string
}

// refs calls push for every reference in o's direct objects and reports a reference to a missing object
// when the part it names matters.
func (c *pdfaCheck) refs(num int, o Object, push func(int)) {
	stack := []pdfaFrame{{o, ""}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visit := func(key string, v Object) {
			if key == "A" || key == "OpenAction" || f.parent == "AA" {
				c.actions = append(c.actions, v)
			}
			switch x := v.(type) {
			case Ref:
				if !c.d.exists(x.Number) {
					if pdfaNeeded(f.parent, key) {
						c.add(pdfaMissingClause(f.parent, key), "missing", x.Number, "the object %d that /%s refers to does not exist", x.Number, key)
					}
					return
				}
				if c.refCtx != nil {
					if _, seen := c.refCtx[x.Number]; !seen {
						c.refCtx[x.Number] = [2]string{f.parent, key}
					}
				}
				push(x.Number)
			case *Dict, *Array:
				stack = append(stack, pdfaFrame{x, key})
			}
		}
		switch x := f.o.(type) {
		case *Stream:
			stack = append(stack, pdfaFrame{x.dict, f.parent})
		case *Dict:
			for k, v := range x.All() {
				visit(k, v)
			}
		case *Array:
			for i := 0; i < x.Len(); i++ {
				visit(f.parent, x.Raw(i))
			}
		}
	}
}

var pdfaNeededKeys = map[string]bool{
	"FontFile": true, "FontFile2": true, "FontFile3": true, "FontDescriptor": true, "DescendantFonts": true,
	"ToUnicode": true, "CIDToGIDMap": true, "Widths": true, "W": true, "Encoding": true, "DestOutputProfile": true,
	"ICCBased": true, "Contents": true, "SMask": true, "Mask": true, "EF": true, "AF": true, "Annots": true,
	"Kids": true, "Pages": true, "StructTreeRoot": true, "K": true,
	"Font": true, "XObject": true, "ColorSpace": true, "Pattern": true, "Shading": true, "ExtGState": true,
	"Properties": true, "CharProcs": true, "Metadata": true,
}

// pdfaNeeded says whether a missing reference under key (in a container named parent) is a finding.
func pdfaNeeded(parent, key string) bool {
	if pdfaNeededKeys[key] {
		return true
	}
	switch parent {
	case "Font", "XObject", "ColorSpace", "Pattern", "Shading", "ExtGState", "Properties", "CharProcs",
		"Annots", "Kids", "Contents", "DescendantFonts", "AF", "K", "OutputIntents":
		return true
	}
	return false
}

func pdfaMissingClause(parent, key string) string {
	k := key
	if parent != "" && (key == "" || pdfaNeededKeys[parent]) {
		k = parent
	}
	switch k {
	case "FontFile", "FontFile2", "FontFile3", "FontDescriptor", "DescendantFonts", "ToUnicode", "CIDToGIDMap", "Widths", "W",
		"Encoding", "Font", "CharProcs":
		return "6.2.11.4.1"
	case "DestOutputProfile", "ICCBased", "ColorSpace", "OutputIntents":
		return "6.2.4.2"
	case "SMask", "Mask", "XObject":
		return "6.2.8"
	case "Contents":
		return "6.2.2"
	case "Metadata":
		return "6.6.2.1"
	case "EF", "AF":
		return "6.8"
	}
	return "6.1.7.1"
}

// object runs the object-level rules (6.1.7, 6.1.13) on one object.
func (c *pdfaCheck) object(num int) {
	d := c.d
	o, err := d.Object(num)
	if err != nil {
		c.add("6.1.7.1", "unreadable", num, "object %d cannot be read: %v", num, err)
		return
	}
	if o == nil {
		return
	}
	// A name that was not valid UTF-8 was read as Latin-1; it still counts while the object holds a non-ASCII name,
	// and stops counting once a repair has replaced it.
	latin := d.hasLatinName(num)
	stack := []Object{o}
	if s, ok := o.(*Stream); ok {
		stack[0] = s.dict
		c.stream(num, s)
	}
	if d.cryptDamaged(num) {
		c.add("6.1.7.1", "decrypt", num, "object %d: a string or stream is damaged by decryption (bad padding or a partial block); a conformance save would not keep its content", num)
	}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		check := func(key string, v Object) {
			switch x := v.(type) {
			case String:
				if len(x) > 32767 {
					c.add("6.1.13", "string", num, "a string of %d bytes (the limit is 32767)", len(x))
				}
			case Name:
				if latin && !isASCII([]byte(x)) {
					latin = false
					c.add("6.1.8", "nameutf8", num, "a name in object %d is not a valid UTF-8 sequence", num)
				}
				if len(x) > 127 {
					c.add("6.1.13", "name", num, "a name of %d bytes (the limit is 127)", len(x))
				}
			case Int:
				if x > math.MaxInt32 || x < math.MinInt32 {
					c.add("6.1.13", "integer", num, "the integer %d is outside the 32-bit range", int64(x))
				}
			case Real:
				if f := math.Abs(float64(x)); f > 3.403e38 || math.IsInf(f, 0) || math.IsNaN(f) {
					c.add("6.1.13", "real", num, "a real number out of range")
				}
			case *Dict, *Array:
				stack = append(stack, x)
			}
		}
		switch x := cur.(type) {
		case *Dict:
			for k, v := range x.All() {
				if latin && !isASCII([]byte(k)) {
					latin = false
					c.add("6.1.8", "nameutf8", num, "a dictionary key in object %d is not a valid UTF-8 sequence", num)
				}
				if len(k) > 127 {
					c.add("6.1.13", "name", num, "a name of %d bytes (the limit is 127)", len(k))
				}
				check(k, v)
			}
		case *Array:
			for i := 0; i < x.Len(); i++ {
				check("", x.Raw(i))
			}
		}
	}
}

// stream applies the rules for every stream (6.1.7) and reads it as far as the image codecs.
func (c *pdfaCheck) stream(num int, s *Stream) {
	for _, k := range []string{"F", "FFilter", "FDecodeParms"} {
		if s.dict.Has(k) {
			c.add("6.1.7.1", "external", num, "the stream has /%s: it refers to an external file", k)
		}
	}
	for _, f := range s.Filters() {
		switch f.Name {
		case "LZWDecode":
			c.add("6.1.7.2", "lzw", num, "the stream uses LZWDecode")
		case "Crypt":
			if n, _ := f.Params.Name("Name"); f.Params != nil && n != "Identity" && n != "" {
				c.add("6.1.7.2", "crypt", num, "the stream uses a Crypt filter other than Identity")
			} else if f.Params == nil {
				continue
			}
		}
	}
	// A stream that cannot be read would be dropped or damaged by a save: report it.
	if t, _ := s.dict.Name("Type"); t == "Metadata" {
		return
	}
	if _, _, err := s.DecodePartial(); err != nil {
		c.add(pdfaStreamClause(s), "stream", num, "the stream cannot be decoded: %v", err)
	}
}

// pdfaStreamClause names the clause of the thing a stream is, as far as its dictionary says.
func pdfaStreamClause(s *Stream) string {
	d := s.dict
	if t, _ := d.Name("Type"); t == "Metadata" {
		return "6.6.2.1"
	}
	if st, _ := d.Name("Subtype"); st == "Image" {
		return "6.2.8"
	}
	if d.Has("Length1") || d.Has("Length2") || d.Has("Subtype") && d.Has("Length1") {
		return "6.2.11.4.1"
	}
	if d.Has("N") && d.Has("Alternate") || d.Has("N") && !d.Has("Subtype") && !d.Has("Type") {
		return "6.2.4.2"
	}
	if st, _ := d.Name("Subtype"); st == "Type1C" || st == "CIDFontType0C" || st == "OpenType" {
		return "6.2.11.4.1"
	}
	if st, _ := d.Name("Subtype"); st == "Form" {
		return "6.2.2"
	}
	return "6.1.7.1"
}
