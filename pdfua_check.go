package onepdf

import (
	"context"
	"strconv"
	"strings"
)

// Limits on what one check lists (docs: at most 2000 findings, at most twenty of one kind).
const (
	uaMaxFindings = 2000
	uaMaxPerKind  = 20
)

// uaChecker holds one run of the PDF/UA check.
type uaChecker struct {
	d    *Document
	part uaPart
	ctx  context.Context
	out  []uaViolation
	err  error

	kinds map[string]int
	tree  *structTree
	// nodes are the structure elements in document order.
	nodes []*structElem
	// objOwner maps an annotation dictionary to the element whose OBJR lists it.
	objOwner map[any]*structElem
	// refs is the set of (page, MCID) pairs the tree references.
	refs map[[2]int]bool
	// destNames is the named destinations, read on first use.
	destNames map[string]Object

	// willWrite2 is set when the check runs for a save or a preparation that writes PDF 2.0.
	willWrite2  bool
	newPerms    Permissions
	hasNewPerms bool
}

func newUAChecker(d *Document, part uaPart, ctx context.Context) *uaChecker {
	return &uaChecker{d: d, part: part, ctx: ctx, kinds: map[string]int{}}
}

// cl picks the clause of the part being checked.
func (c *uaChecker) cl(p1, p2 string) string {
	if c.part == uaPart2 {
		return p2
	}
	return p1
}

// add records a finding unless twenty of its kind (its clause) are listed already or the list is full.
func (c *uaChecker) add(checkpoint, clause, msg string, obj, page int) {
	if len(c.out) >= uaMaxFindings {
		return
	}
	if c.kinds[clause]++; c.kinds[clause] > uaMaxPerKind {
		return
	}
	if obj <= 0 {
		obj = -1
	}
	c.out = append(c.out, uaViolation{Part: int(c.part), Checkpoint: checkpoint, Clause: clause, Message: msg, Object: obj, Page: page})
}

// addAt records a finding about an element.
func (c *uaChecker) addAt(e *structElem, checkpoint, clause, msg string) {
	c.add(checkpoint, clause, msg, e.Dict.Ref().Number, e.Page)
}

func (c *uaChecker) cancelled() bool {
	if c.err == nil {
		c.err = c.ctx.Err()
	}
	return c.err != nil
}

func (c *uaChecker) run() {
	d := c.d
	cat := d.Catalog()
	if cat == nil {
		c.add("01", c.cl("7.1", "8.2.2"), "the document has no catalog", -1, -1)
		return
	}
	c.tree = d.structure()
	c.readTree()
	c.checkDocument(cat)
	c.checkSecurity()
	c.checkStructure()
	c.checkPages()
	if c.part == uaPart2 {
		c.checkPart2(cat)
	}
}

// readTree flattens the structure tree into document order with an explicit stack, and records which
// annotations and marked-content sequences the tree reaches.
func (c *uaChecker) readTree() {
	c.objOwner = map[any]*structElem{}
	c.refs = map[[2]int]bool{}
	if c.tree == nil {
		return
	}
	note := func(parent *structElem, ch structChild) {
		switch ch.Kind {
		case structKindContent:
			if ch.Stream == nil {
				c.refs[[2]int{ch.Page, ch.MCID}] = true
			}
		case structKindObject:
			if parent != nil && ch.Object != nil {
				id := nodeID(ch.Object)
				if _, ok := c.objOwner[id]; !ok {
					c.objOwner[id] = parent
				}
			}
		}
	}
	type frame struct {
		kids []structChild
		i    int
	}
	stack := []frame{{kids: c.tree.Children}}
	for _, ch := range c.tree.Children {
		note(nil, ch)
	}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		ch := f.kids[f.i]
		f.i++
		if ch.Kind != structKindElement || ch.Elem == nil {
			continue
		}
		e := ch.Elem
		c.nodes = append(c.nodes, e)
		for _, k := range e.Children {
			note(e, k)
		}
		stack = append(stack, frame{kids: e.Children})
	}
}

// checkDocument covers the catalog, the metadata and the viewer preferences.
func (c *uaChecker) checkDocument(cat *Dict) {
	d := c.d
	p2 := c.part == uaPart2
	// ISO 14289-1 7.1 and ISO 14289-2 6.2: /MarkInfo << /Marked true >>, /Suspects not true.
	mi := cat.Dict("MarkInfo")
	if !mi.BoolOr("Marked", false) {
		c.add("06", c.cl("7.1", "6.2"), "the catalog's /MarkInfo does not say /Marked true", -1, -1)
	}
	if mi.BoolOr("Suspects", false) {
		c.add("06", c.cl("7.1", "6.2"), "the catalog's /MarkInfo says /Suspects true", -1, -1)
	}
	if c.tree == nil {
		c.add("01", c.cl("7.1", "8.2.2"), "the document has no structure tree (/StructTreeRoot)", -1, -1)
	}
	// XMP identification and title (ISO 14289-1 7.1, ISO 14289-2 5 and 8.11.1).
	x := d.XMP()
	switch {
	case x == nil || !x.WellFormed:
		c.add("06", c.cl("7.1", "5"), "the document has no readable XMP metadata packet", -1, -1)
	default:
		if x.PDFUAPart != int(c.part) {
			c.add("06", c.cl("7.1", "5"), "the XMP packet does not carry pdfuaid:part "+strconv.Itoa(int(c.part)), -1, -1)
		}
		if p2 && x.PDFUARevision != 2024 {
			c.add("06", "5", "the XMP packet does not carry pdfuaid:rev 2024", -1, -1)
		}
		if strings.TrimSpace(x.Title) == "" {
			c.add("06", c.cl("7.1", "8.11.1"), "the XMP packet has no dc:title", -1, -1)
		}
	}
	if !cat.Dict("ViewerPreferences").BoolOr("DisplayDocTitle", false) {
		c.add("07", c.cl("7.1", "8.11.2"), "/ViewerPreferences /DisplayDocTitle is not true", -1, -1)
	}
	// ISO 14289-1 7.2 and ISO 14289-2 8.4.4: a natural language that is a language tag.
	lang := d.Language()
	if lang == "" {
		c.add("11", c.cl("7.2", "8.4.4"), "the catalog has no /Lang entry (the document language)", -1, -1)
	} else if !uaLangTag(lang) {
		c.add("11", c.cl("7.2", "8.4.4"), "the catalog's /Lang "+strconv.Quote(lang)+" is not a language tag", -1, -1)
	}
	c.checkOptionalContent(cat)
	if p2 {
		// ISO 14289-2 requires a PDF 2.0 file; "-" names the file as a whole.
		if !c.willWrite2 && versionLess(c.d.currentVersion(), "2.0") {
			c.add("", "-", "the file is PDF "+c.d.currentVersion()+", not PDF 2.0", -1, -1)
		}
	}
}

// uaLangTag is a plausibility test for BCP 47 (RFC 5646): subtags of letters and digits, the first of two or
// three letters, or the grandfathered "i" and private "x" introducers.
func uaLangTag(s string) bool {
	parts := strings.Split(s, "-")
	for i, p := range parts {
		if len(p) < 1 || len(p) > 8 {
			return false
		}
		for j := 0; j < len(p); j++ {
			ch := p[j]
			isAlpha := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z'
			isDigit := ch >= '0' && ch <= '9'
			if !isAlpha && !(isDigit && i > 0) {
				return false
			}
		}
		if i == 0 && len(p) == 1 && p != "i" && p != "I" && p != "x" && p != "X" {
			return false
		}
		if i == 0 && len(p) > 3 && len(p) < 5 {
			return false
		}
	}
	return true
}

// checkOptionalContent: every configuration dictionary has a non-empty /Name and, in part 1, no /AS
// (ISO 14289-1 7.10).
func (c *uaChecker) checkOptionalContent(cat *Dict) {
	oc := cat.Dict("OCProperties")
	if oc == nil {
		return
	}
	clause := c.cl("7.10", "8.10")
	check := func(cfg *Dict, label string) {
		if cfg == nil {
			return
		}
		if s, _ := textOf(cfg.Get("Name")); strings.TrimSpace(s) == "" {
			c.add("20", clause, "the optional content configuration "+label+" has no /Name", cfg.Ref().Number, -1)
		}
		if c.part == uaPart1 && cfg.Has("AS") {
			c.add("20", clause, "the optional content configuration "+label+" has an /AS entry", cfg.Ref().Number, -1)
		}
	}
	check(oc.Dict("D"), "/D")
	if arr := oc.Array("Configs"); arr != nil {
		for i := 0; i < arr.Len() && i < 1<<12; i++ {
			cfg, _ := arr.Get(i).(*Dict)
			check(cfg, "/Configs "+strconv.Itoa(i))
		}
	}
}

// checkSecurity: an encrypted document, or new encryption in the save options, keeps the
// accessibility-extraction permission (ISO 14289-1 7.16). PDF 2.0 deprecates the permission, so part 2
// does not ask for it.
func (c *uaChecker) checkSecurity() {
	if c.part == uaPart2 {
		return
	}
	if c.hasNewPerms {
		if !c.newPerms.Has(PermAccessibility) {
			c.add("26", "7.16", "the encryption set for the save does not allow extraction for accessibility", -1, -1)
		}
		return
	}
	if _, ok := c.d.Encryption(); ok && !c.d.Permissions().Has(PermAccessibility) {
		c.add("26", "7.16", "the document is encrypted and its permissions do not allow extraction for accessibility", -1, -1)
	}
}
