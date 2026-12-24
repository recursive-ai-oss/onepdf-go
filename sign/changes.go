package sign

// What changed after a signature. Each later revision is compared with the one
// before it, and each revision is read from its own bytes alone, so nothing
// appended later can change how an earlier one reads.
//
// An object is judged in every role it has: those the signed revision gives it
// and those it has taken on in the revision before the change in question. An
// update that names a signed object as something else does not free it from a
// rule. Document information, metadata, validation data and the file's own
// bookkeeping are let through only while nothing else refers to them. An object
// first added by a later update is judged by what it is in the revision before
// the change; one with no known role may not change.
//
// Steps that would each be allowed can add up to something that is not. So
// where there is more than one later update, the newest revision is also
// compared with the signed one, by the same rules, and both must allow it.
//
// Each update must also be made of nothing but the objects its own table lists,
// that table and the startxref lines, with no dictionary giving a key twice:
// otherwise another reader may see another file. And what an allowed change may
// show is limited (visible.go).
//
// Anything that cannot be accounted for, read, compared or walked to the end
// leaves the comparison unfinished: the signature is then not valid, the report says so in
// words, and unless some change was refused outright the coverage is unknown.

import (
	"bytes"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

// Bounds on the comparison of revisions.
const (
	maxRevisionsCompared = 256
)

// How many objects of one revision are compared. A test lowers it.
var maxObjectsCompared = 1 << 20

// What one change or warning of a report costs, so that all its lists stay
// within some hundred megabytes.
const listedSteps = 64

// Bounds on what one report holds, whatever the number of revisions.
const (
	maxViewObjects = 1 << 22   // objects of all the revisions open at once
	maxViewBytes   = 128 << 20 // cached by all of them
	maxChangedKept = 1 << 21   // object numbers noted as differing between revisions
)

// markupSubtypes are the text markup annotations. An approval signature permits
// adding them, but what they show is never confirmed.
var markupSubtypes = map[onepdf.Name]bool{
	"Highlight": true, "StrikeOut": true, "Underline": true, "Squiggly": true, "Caret": true,
}

// view is one revision opened from its own bytes.
type view struct {
	doc     *onepdf.Document
	end     int64
	damage  func() int64
	damaged bool // opening it needed a repair, so no offset is taken on trust
	roles   *roleMap
	bad     map[int]bool // objects whose reading needed a repair
	// tokens reads how an object is written, once asked for.
	tokens func(num int) (tokens, unseen string, ok bool)

	objects int // about how many it has
	used    int // when it was last asked for

	// Read when first asked for. They stay when the cache is emptied, unless
	// the field values are large.
	fields     map[int]*fieldInfo
	fieldBytes int64
	locks      []*FieldLock
	locksRead  bool
	declared   badEntry // read with the locks (entries.go)
	parents    *parentIndex
	names      map[nameKey]*fieldName
	same       *nameIndex
}

// role is what an object is for in a revision. An object can have several.
type role uint16

const (
	roleContent role = 1 << iota
	roleCatalog
	roleForm
	roleFieldList
	rolePage
	roleAnnotList
	roleField
	roleAnnotation
	roleStore
	roleMetadata
	roleInfo
	roleOther // a use that is none of the above, for notes on references

	// The roles whose rules let any change through.
	roleLenient = roleStore | roleMetadata | roleInfo
)

// fieldInfo is what the form tree says about one field or widget object.
type fieldInfo struct {
	name  *fieldName
	sig   bool
	ft    onepdf.Name   // its own or inherited
	ff    int64         // the field flags, likewise
	value onepdf.Object // /V as stored, its own or inherited

	// Other readings of the same field, where they differ (parents.go).
	also       []*fieldInfo
	unfollowed bool // its parents cannot be followed to an end
	parented   bool // it has a /Parent
}

type roleMap struct {
	roles  map[int]role
	fields map[int]*fieldInfo
	direct map[int]bool // content streams and resource dictionaries a page names
	annots map[int]bool // annotation dictionaries and /Annots arrays of pages
}

// stepper compares one revision with the one before it.
type stepper struct {
	v   *verifier
	s   *Signature
	out *Verification

	level    int  // permission in force, 1 to 3
	markupOK bool // approval signature: text markup may be added
	locks    []*FieldLock

	signed      *view
	signedRoles *roleMap
	inS         map[int]bool // objects the signed revision holds
	referenced  map[int]bool // numbers reachable from its trailer, held or not
	suspect     map[int]bool // objects whose reading needed a repair
	unsure      map[int]bool // objects the update could not be accounted for

	a, b    *view
	newObj  map[int]bool
	claimed map[int]bool
	walked  map[int]bool
	dts     map[int]bool // fields and widgets that this update gives a document time-stamp
	fieldsB map[int]*fieldInfo
	// An update may have changed what a field shows (entries.go).
	touched bool
	// Who has been judged for taking a value in this step (samename.go).
	judged  map[takerKey]bool
	filled  map[groupKey]bool
	brought map[dictKey]bool

	// vetted are the numbers looked at because an update refers to them, and
	// reached those still to be. broken is set once something could not be read
	// cleanly and that was said.
	vetted  map[int]bool
	reached []int
	broken  bool

	// Noted over all the updates, for judging them together.
	usedAs  map[int]role      // what added or changed objects refer to each number as
	awaited map[int]bool      // numbers referred to while no object had them
	loose   map[int]bool      // numbers the signed revision refers to (parents.go)
	shown   map[int]shownTree // fields of the signed revision gone through (blank.go)

	refusals int          // changes not allowed, as they are found
	again    bool         // another reading of a field is judged: only what it refuses is new
	trusted  map[int]bool // signature dictionaries a step found trusted
	final    bool         // the newest revision is being compared with the signed one

	over    bool // the report's budget ran out, or the context ended
	stopped bool // part of the comparison could not be made
	refused bool // some change was found and is not allowed
	rev     int  // index of the newer revision in hand

	// The names the signed revision leaves to the form's default resources,
	// read when first asked for; any stands for every name. Those named only
	// by a default appearance that a field or the form holds are kept apart.
	left    map[onepdf.Name]bool
	leftDA  map[onepdf.Name]bool
	leftAny bool
	sigOnly *bool // whether only signature fields take the form's settings
	drawn   *bool // whether a viewer may draw a signed field itself

	asRead      bool // equal compares a later revision's object with one of the caller's document
	unconfirmed bool // some visible change could not be confirmed harmless
	warned      bool
}

// add records a change. Once the budget has run out comparisons come out
// unequal for lack of work, so what is found then refuses nothing by itself.
func (st *stepper) add(num int, cat ChangeCategory, allowed bool, desc string) {
	// Comparing the two ends only adds what the steps did not find.
	if !allowed {
		st.refusals++
	}
	if st.again && allowed || st.final && (allowed || st.refused) {
		return
	}
	c := Change{Object: num, Category: cat, Allowed: allowed, Description: desc}
	first := !allowed && !st.refused && !st.ranOut()
	st.refused = st.refused || first
	st.list(c, first)
}

// list appends c to the report. When the list is full, a change that must be
// seen takes the last place.
func (st *stepper) list(c Change, must bool) {
	// Names are compared as their bytes, which need not be text.
	c.Description = strings.ToValidUTF8(c.Description, "\uFFFD")
	// What a report lists is held until the caller lets it go.
	if !st.spend(listedSteps) && !must {
		return
	}
	if len(st.out.Changes) < st.v.cfg.maxChanges {
		st.out.Changes = append(st.out.Changes, c)
		return
	}
	if must && len(st.out.Changes) > 0 {
		st.out.Changes[len(st.out.Changes)-1] = c
	}
	// Whoever reads the list would not see everything.
	if !st.stopped {
		st.stopped = true
		st.out.Warnings = append(st.out.Warnings, "the comparison of later revisions was not finished: there are too many changes to list")
	}
}

func (st *stepper) refuse(num int, desc string) { st.add(num, ChangeOther, false, desc) }

// unfinished notes that part of the comparison could not be made.
func (st *stepper) unfinished(num int, why string) {
	if st.v.cfg.ctx.Err() != nil {
		why = "it was cancelled"
	}
	desc := "the comparison of later revisions was not finished: " + why
	if !st.stopped {
		st.stopped = true
		st.out.Warnings = append(st.out.Warnings, desc)
	}
	// Listed so that whoever reads only the changes sees why.
	st.list(Change{Object: num, Category: ChangeOther, Description: desc}, !st.refused)
}

// spend charges work against the report's budget and reports whether there is
// any left. Reading the revisions draws on the same budget.
func (st *stepper) spend(n int) bool {
	if !st.v.meter.Spend(n) {
		st.over = true
	}
	return !st.over
}

// ranOut reports that the budget is used up, whether a charge of the
// comparison or a read for it found that out. Whatever was made since is partial.
func (st *stepper) ranOut() bool {
	st.over = st.over || st.v.meter.Spent()
	return st.over
}

// permits says whether a change of the given shape may pass at the permission in force.
// A signature-shaped change also passes at any level when it belongs to a
// document time-stamp that the update adds (ISO 32000-2 Table 257).
func (st *stepper) permits(stampShaped bool) bool {
	return st.level >= 2 || stampShaped
}

// locked reports whether a lock covers the field of that name.
func (st *stepper) locked(name *fieldName) bool {
	if len(st.locks) == 0 {
		return false
	}
	if name != nil && name.unread {
		return true
	}
	full := st.canon(name)
	if st.ranOut() {
		return true
	}
	for _, l := range st.locks {
		if !st.spend(1 + len(l.Fields)>>4) {
			return true
		}
		switch l.Action {
		case LockAll:
			return true
		case LockInclude:
			if l.unread || st.lockLists(l, full) {
				return true
			}
		case LockExclude:
			if !st.lockLists(l, full) {
				return true
			}
		}
	}
	return false
}

// lockedByParents reports whether a lock covers d under the name its /Parent
// entries give it, which the form's tree may not.
func (st *stepper) lockedByParents(d *onepdf.Dict, tree *fieldName) bool {
	// Without a /Parent its name is its own /T, which the tree's is too
	// where nothing stands above it there.
	if len(st.locks) == 0 || !d.Has("Parent") && (tree == nil || tree.up == nil) {
		return false
	}
	p := st.byParents(st.b, map[dictKey]parentName{}, d, nil)
	return p.endless || st.locked(p.name)
}

// lockLists reports whether the lock lists the name, or one of its ancestors.
// Running out of budget reads as locked, whatever the lock's action.
func (st *stepper) lockLists(l *FieldLock, full *nameNode) bool {
	for _, f := range l.Fields {
		// Each name of the list is held against the field's.
		if !st.spend(1 + len(f)>>6) {
			return l.Action == LockInclude
		}
		if st.within(full, st.lockName(f)) {
			return true
		}
	}
	return false
}

// within reports whether full is the name want or one below it. Running out of
// budget reads as yes.
func (st *stepper) within(full, want *nameNode) bool {
	if want == nil {
		return full == nil
	}
	if full != nil && !st.spend((full.depth-want.depth)>>4) {
		return true
	}
	for full != nil && full.depth > want.depth {
		full = full.up
	}
	return full == want
}

// analyzeChanges compares every later revision with the one before it and
// sets Coverage and Changes. The rules are those of ISO 32000-2 12.8.2.2
// (Table 257) and 12.7.5.5 (field locks), applied advisorily: a viewer may be stricter.
func (v *verifier) analyzeChanges(s *Signature, out *Verification) {
	out.Changes = []Change{}
	if !s.geometry || s.covered < 0 {
		out.Coverage = CoverageUnknown
		if s.geometry && v.cfg.analyze {
			out.Warnings = append(out.Warnings, "later changes were not compared: no revision of the file ends where the signed bytes do")
		}
		return
	}
	// Once anything follows the signed bytes, blanks included, the last
	// startxref must be where a reader looks for it: one that does not find
	// it scans the file, and may show objects no table lists.
	lost := s.br[2]+s.br[3] < s.size && !s.startXRefNearEnd()
	// Once anything follows, a reader that collects the objects itself must
	// come to the same ones, unless it is only padding: then nothing was added
	// and, with startxref still near the end, the tables are still found.
	follows := s.br[2]+s.br[3] < s.size
	if !s.later && !follows {
		if v.meter.Spent() {
			out.Warnings = append(out.Warnings, "the signature was not checked in full: the report's budget of work is used up")
			out.Coverage = CoverageUnknown
			return
		}
		out.Coverage = CoverageWholeDocument
		return
	}
	if !v.cfg.analyze && (s.later || lost) {
		// Nothing was compared, so nothing can be said to be allowed.
		out.Coverage = CoverageUnknown
		out.Warnings = append(out.Warnings, "later changes were not checked because change analysis is switched off")
		return
	}
	st := &stepper{v: v, s: s, out: out, level: 2, over: v.meter.Spent()}
	if s.later {
		st.later()
	}
	if lost {
		st.unaccounted(0, "the last startxref is not within the last 1024 bytes of the file")
	}
	if follows && (lost || !s.onlyPaddingFollows()) {
		if other := v.checkRebuild(st); other.why != "" {
			st.unaccounted(other.num, other.why)
		}
	}
	// Reading may have used the last of the budget with nothing asking since.
	if !s.later && !st.stopped && !st.ranOut() && v.cfg.ctx.Err() == nil {
		out.Coverage = CoverageWholeDocument
		return
	}
	switch {
	case v.cfg.ctx.Err() != nil:
		st.unfinished(0, "it was cancelled")
	case st.ranOut():
		st.unfinished(0, "the later changes are too large to compare")
	}
	if s.trailer {
		// Found in the file itself, whatever else could not be compared.
		first := !st.refused
		st.refused = true
		st.list(Change{Category: ChangeOther, Description: "data follows the last revision and is not covered by any signature"}, first)
	}
	switch {
	case st.refused:
		out.Coverage = CoverageDisallowedChanges
	// Never "unchecked", which a caller may choose to accept: a file must not
	// get there by being expensive.
	case st.ranOut():
		out.Coverage = CoverageUnknown
	case st.unconfirmed:
		out.Coverage = CoverageUncheckedContent
	case st.stopped:
		out.Coverage = CoverageUnknown
	default:
		out.Coverage = CoverageAllowedChanges
	}
}

// outcome is what comparing the revisions after a signed one found.
type outcome struct {
	docMDP                        int
	changes                       []Change
	warnings                      []string
	refused, unconfirmed, stopped bool
}

// later compares the revisions after the signed one. What that finds depends on
// where the signed revision ends and not on the signature, so signatures that
// cover the same bytes share it.
func (st *stepper) later() {
	key := [2]int64{st.s.br[2] + st.s.br[3], int64(st.s.covered)}
	if r, ok := st.v.outcomes[key]; ok {
		st.out.DocMDP = r.docMDP
		// The lists are copied into this signature's report, if the budget has
		// room for another copy.
		if !st.spend(listedSteps * (len(r.changes) + len(r.warnings))) {
			return
		}
		st.out.Changes = append(st.out.Changes, r.changes...)
		st.out.Warnings = append(st.out.Warnings, r.warnings...)
		st.refused, st.unconfirmed, st.stopped = r.refused, r.unconfirmed, r.stopped
		return
	}
	if st.ranOut() {
		return // said by the caller
	}
	warnings := len(st.out.Warnings)
	st.compare()
	if st.signed != nil {
		// No other comparison reads this revision's objects.
		st.signed.release()
	}
	if st.ranOut() || st.v.cfg.ctx.Err() != nil {
		return
	}
	if st.v.outcomes == nil {
		st.v.outcomes = map[[2]int64]outcome{}
	}
	st.v.outcomes[key] = outcome{st.out.DocMDP, slices.Clone(st.out.Changes), slices.Clone(st.out.Warnings[warnings:]),
		st.refused, st.unconfirmed, st.stopped}
}

// startXRefNearEnd reports whether the keyword is within the last 1024 bytes.
func (s *Signature) startXRefNearEnd() bool {
	n := min(s.size, 1024)
	tail, err := s.read(s.size-n, int(n))
	return err == nil && bytes.Contains(tail, []byte("startxref"))
}

// onlyPaddingFollows reports whether nothing but white space and NUL bytes,
// at most 1024 of them, follows the signed bytes. The limit also bounds what
// is read here.
func (s *Signature) onlyPaddingFollows() bool {
	end := s.br[2] + s.br[3]
	if s.size-end > 1024 {
		return false
	}
	tail, err := s.read(end, int(s.size-end))
	return err == nil && !slices.ContainsFunc(tail, func(c byte) bool { return !lex.IsSpace(c) })
}

// permissions reads what was permitted when the signature was made: the
// certification level and the field locks of the signed revision.
func (st *stepper) permissions() {
	st.out.DocMDP = 0
	if sig := st.signed.doc.Catalog().Dict("Perms").Dict("DocMDP"); sig != nil {
		tmp := &Signature{dict: sig}
		if p, ok := tmp.CertificationLevel(); ok {
			st.out.DocMDP, st.level = p, p
		}
	}
	st.markupOK = st.out.DocMDP == 0
	// Field locks come from this signature and every signature made before it.
	if w := st.signed; !w.locksRead {
		var locks []*FieldLock
		listed := walkSignatures(w.doc, st.spend)
		st.noteDeclared(0, permsEntry(w.doc.Catalog()))
		if sig := w.doc.Catalog().Dict("Perms").Dict("DocMDP"); sig != nil {
			st.noteDeclared(sig.Ref().Number, st.referenceEntry(sig))
		}
		for _, o := range listed {
			if !st.spend(o.lockCost()) {
				break
			}
			st.noteDeclared(o.dict.Ref().Number, st.referenceEntry(o.dict))
			st.noteDeclared(o.field.Ref().Number, lockEntry(o.field))
			if l := o.FieldLock(); l != nil {
				locks = append(locks, l)
			}
		}
		locks = append(locks, st.widgetLocks(listed)...)
		// A list cut short is not kept as read.
		w.locks, w.locksRead = locks, !st.ranOut()
	}
	if !st.spend(len(st.signed.locks) >> 2) {
		return
	}
	for _, l := range st.signed.locks {
		st.locks = append(st.locks, l)
		if l.Permission > 0 {
			st.markupOK = false
			if l.Permission < st.level {
				st.level = l.Permission
			}
		}
	}
}

// compare walks from the signed revision to the newest, one update at a time.
func (st *stepper) compare() {
	revs := st.v.doc.Revisions()
	covered := st.s.covered
	// The signed revision is read from the signed bytes and nothing else.
	signed := st.open(st.s.br[2]+st.s.br[3], covered+1)
	if signed == nil {
		st.unfinished(0, "the signed revision cannot be read from the signed bytes")
		return
	}
	st.signed = signed
	defer st.readCleanly(signed)
	st.permissions()
	if b := signed.declared; b.key != "" {
		st.unaccounted(b.num, "the /"+b.key+" entry that says what may change later has no valid value")
	}
	st.inS, st.referenced, st.suspect = map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, n := range st.objectsOf(signed) {
		if present(signed, n) {
			st.inS[n] = true
		}
	}
	st.walkSigned()
	// A revision's roles are shared, and the signed one's are about to be changed.
	own := *st.rolesOf(signed)
	if !st.spend(len(own.roles) >> 4) {
		return
	}
	own.roles = maps.Clone(own.roles)
	st.signedRoles = &own
	st.withdrawExcuses(&own)
	st.usedAs, st.awaited, st.trusted = map[int]role{}, map[int]bool{}, map[int]bool{}
	st.vetted = map[int]bool{}
	encrypt := signed.doc.Trailer().Raw("Encrypt")
	prev := signed
	for k := covered + 1; k < len(revs) && !st.ranOut(); k++ {
		if st.v.cfg.ctx.Err() != nil {
			return
		}
		if k-covered > maxRevisionsCompared {
			st.unfinished(0, "there are too many later revisions")
			return
		}
		// Checked first: a changed handler can keep the revision from opening at all.
		// Every update repeats the entry (ISO 32000-2 7.5.6): one that drops it reads
		// as unencrypted elsewhere, whatever this reader makes of it.
		if t := revs[k].Trailer(); t.Has("Encrypt") != signed.doc.Trailer().Has("Encrypt") || !st.equal(encrypt, t.Raw("Encrypt")) && t.Has("Encrypt") {
			st.refuse(0, "the encryption of the file changed")
			st.unfinished(0, "later revisions are encrypted differently")
			return
		}
		end := revs[k].EndOffset()
		var next *view
		if end >= prev.end {
			next = st.open(end, k+1)
		}
		if next == nil {
			st.unfinished(0, "a later revision cannot be read on its own")
			return
		}
		st.rev = k
		if num, why := st.checkUpdate(prev.end, next); why != "" && !st.ranOut() {
			st.unaccounted(num, why)
		}
		st.step(prev, next)
		st.readCleanly(next)
		st.v.trim(st.signed, next)
		prev = next
	}
	// With one later update the step was this comparison. What is refused
	// already cannot be made worse.
	if len(revs) > covered+2 && !st.refused && !st.ranOut() && st.v.cfg.ctx.Err() == nil {
		st.final = true
		st.step(signed, prev)
		st.final = false
		st.readCleanly(prev)
	}
	if st.touched && !st.ranOut() && st.v.cfg.ctx.Err() == nil {
		st.checkEntries(signed, prev)
		st.readCleanly(prev)
	}
}

// readReached reads what an update refers to and the signed revision does not
// reach, so that it too is known to be readable.
func (st *stepper) readReached() {
	for len(st.reached) > 0 && st.spend(1) {
		n := st.reached[len(st.reached)-1]
		st.reached = st.reached[:len(st.reached)-1]
		if !present(st.b, n) {
			continue
		}
		o, _ := st.load(st.b, n)
		stack := []onepdf.Object{o}
		for len(stack) > 0 && st.spend(1) {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if r, ok := cur.(onepdf.Ref); !ok {
				st.children(cur, func(x onepdf.Object) { stack = append(stack, x) })
			} else if !st.referenced[r.Number] && !st.vetted[r.Number] {
				st.vetted[r.Number] = true
				st.reached = append(st.reached, r.Number)
			}
		}
	}
}

// readCleanly asks the reader whether all it has read of a revision could be
// read cleanly. Where not, another reader may see something else there, and
// the changes cannot be judged.
func (st *stepper) readCleanly(w *view) {
	if st.broken {
		return
	}
	if num, why := hook.Unclean(w.doc); why != "" {
		st.broken = true
		st.unaccounted(num, "the file cannot be read without repair: "+why)
	}
}

// open opens the revision that ends at end, which must have count sections.
// A revision is opened once for all the signatures of a report, unless it had
// to be let go to keep within what a report holds.
func (st *stepper) open(end int64, count int) *view {
	v := st.v
	v.tick++
	if w, ok := v.views[end]; ok {
		if len(w.doc.Revisions()) != count {
			return nil
		}
		w.used = v.tick
		return w
	}
	doc, damage, err := hook.OpenPrefix(v.cfg.ctx, v.doc, end, v.store())
	if err != nil {
		return nil
	}
	d, ok := doc.(*onepdf.Document)
	if !ok || len(d.Revisions()) != count {
		return nil
	}
	w := &view{doc: d, end: end, damage: damage, damaged: damage() > 0, bad: map[int]bool{},
		objects: d.ObjectCount() + 16*count, used: v.tick}
	// Opening reads every cross-reference section.
	st.spend(w.objects >> 2)
	if v.views == nil {
		v.views = map[int64]*view{}
	}
	v.views[end] = w
	v.trim(st.signed, st.a, st.b, w)
	return w
}

// Field values below this many bytes are kept with a revision's other notes.
const maxFieldBytesKept = 1 << 20

// held returns about how many bytes letting go of w's objects would free.
func (w *view) held() int64 {
	n := hook.Held(w.doc)
	if w.fieldBytes > maxFieldBytesKept {
		n += w.fieldBytes
	}
	return n
}

// release lets go of w's objects.
func (w *view) release() {
	hook.Drop(w.doc)
	w.tokens, w.parents, w.same = nil, nil, nil
	if w.fieldBytes > maxFieldBytesKept {
		w.fields, w.fieldBytes, w.roles = nil, 0, nil
	}
}

// trim lets go of what the revisions used longest ago hold, until the report is
// within its bounds. Those named are in use and stay.
func (v *verifier) trim(keep ...*view) {
	// Every revision held is looked at, once or twice.
	v.meter.Spend(len(v.views) >> 4)
	objects, held := 0, int64(0)
	for _, w := range v.views {
		objects += w.objects
		held += w.held()
	}
	if objects <= maxViewObjects && held <= maxViewBytes {
		return
	}
	old := make([]*view, 0, len(v.views))
	for _, w := range v.views {
		if !slices.Contains(keep, w) {
			old = append(old, w)
		}
	}
	sort.Slice(old, func(i, j int) bool { return old[i].used < old[j].used })
	for _, w := range old {
		switch {
		case objects > maxViewObjects:
			objects -= w.objects
			held -= w.held()
			delete(v.views, w.end)
		case held > maxViewBytes:
			held -= w.held()
			w.release()
		default:
			return
		}
	}
}

// checkUpdate accounts for the bytes of the update that ends revision w and
// starts where the one before it ends.
func (st *stepper) checkUpdate(from int64, w *view) (int, string) {
	v := st.v
	key := [2]int64{from, w.end}
	r, ok := v.updates[key]
	if !ok {
		r.num, r.why = hook.CheckUpdate(w.doc, from, func(n int) bool { return st.spend(n) && v.cfg.ctx.Err() == nil })
		// Charge what the check decoded.
		if !st.spend(0) || v.cfg.ctx.Err() != nil {
			return r.num, r.why
		}
		if v.updates == nil {
			v.updates = map[[2]int64]updateResult{}
		}
		v.updates[key] = r
	}
	return r.num, r.why
}

// checkRebuild searches the whole file once for all the signatures of a report.
func (v *verifier) checkRebuild(st *stepper) updateResult {
	if v.rebuild == nil {
		var r updateResult
		r.num, r.why = hook.CheckRebuild(v.cfg.ctx, v.doc, v.store(), func(n int) bool { return st.spend(n) && v.cfg.ctx.Err() == nil })
		v.rebuild = &r
	}
	return *v.rebuild
}

type updateResult struct {
	num int
	why string
}

// unaccounted notes bytes that another reader might make something else of.
func (st *stepper) unaccounted(num int, why string) {
	if st.final && st.unsure[num] {
		return
	}
	if st.unsure == nil {
		st.unsure = map[int]bool{}
	}
	st.unsure[num] = true
	desc := "a later update could not be fully accounted for: " + why
	if !st.stopped {
		st.stopped = true
		st.out.Warnings = append(st.out.Warnings, desc)
	}
	st.list(Change{Object: num, Category: ChangeOther, Description: desc}, !st.refused)
}

func present(v *view, n int) bool {
	e, ok := v.doc.XRef(n)
	return ok && e.Kind != onepdf.EntryFree
}

// load reads object n of a revision and notes whether that needed a repair.
func (st *stepper) load(v *view, n int) (onepdf.Object, bool) {
	before := v.damage()
	o, err := v.doc.Object(n)
	if err != nil || v.damage() != before {
		v.bad[n] = true
	}
	if v.bad[n] {
		st.suspect[n] = true
	}
	if s, ok := o.(onepdf.String); ok && v.damage() == before {
		st.spend(len(s) >> 6)
	}
	return o, err == nil
}

// walkSigned notes every number reachable from the signed revision's trailer
// and which of those objects do not read cleanly.
func (st *stepper) walkSigned() {
	var stack []onepdf.Object
	for _, x := range st.signed.doc.Trailer().All() {
		stack = append(stack, x)
	}
	for len(stack) > 0 && st.spend(1) {
		o := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r, ok := o.(onepdf.Ref)
		if !ok {
			st.children(o, func(x onepdf.Object) { stack = append(stack, x) })
			continue
		}
		if st.referenced[r.Number] {
			continue
		}
		st.referenced[r.Number] = true
		if e, ok := st.signed.doc.XRef(r.Number); ok && e.Kind != onepdf.EntryFree {
			if e.Kind == onepdf.EntryCompressed {
				st.load(st.signed, e.Container)
			}
			x, ok := st.load(st.signed, r.Number)
			if !ok {
				st.unfinished(r.Number, "an object of the signed revision cannot be read")
			}
			stack = append(stack, x)
		}
	}
}

// children calls f for each value directly inside o, once they are paid for:
// a walk may end before it comes to them.
func (st *stepper) children(o onepdf.Object, f func(onepdf.Object)) {
	n := 0
	switch v := o.(type) {
	case *onepdf.Array:
		n = v.Len()
	case *onepdf.Dict:
		n = v.Len()
	case *onepdf.Stream:
		n = v.Dict().Len()
	}
	if n == 0 || !st.spend(n>>2) {
		return
	}
	switch v := o.(type) {
	case *onepdf.Array:
		for _, x := range v.All() {
			f(x)
		}
	case *onepdf.Dict:
		for _, x := range v.All() {
			f(x)
		}
	case *onepdf.Stream:
		for _, x := range v.Dict().All() {
			f(x)
		}
	}
}

func entryEqual(a, b onepdf.XRefEntry) bool {
	return a.Kind == b.Kind && a.Generation == b.Generation && a.Offset == b.Offset && a.Container == b.Container && a.Index == b.Index
}

// objectsOf returns the numbers of a revision's objects in increasing order.
func (st *stepper) objectsOf(v *view) []int {
	var out []int
	revs := v.doc.Revisions()
	for n := range revs[len(revs)-1].Objects() {
		if len(out) == maxObjectsCompared {
			st.unfinished(0, "the file has too many objects")
			break
		}
		out = append(out, n)
	}
	// The table was gone through and sorted to make the list.
	st.spend(1 + len(out)>>2)
	return out
}

// unchanged reports that object n is certainly the same in both revisions
// without reading it: it sits at the same place in the same bytes and nothing
// about reading it needed a repair.
func (st *stepper) unchanged(a, b *view, n int) bool {
	x, ok1 := a.doc.XRef(n)
	y, ok2 := b.doc.XRef(n)
	if !ok1 || !ok2 || a.damaged || b.damaged || st.suspect[n] || !entryEqual(x, y) {
		return false
	}
	if x.Kind == onepdf.EntryCompressed {
		c, ok1 := a.doc.XRef(x.Container)
		d, ok2 := b.doc.XRef(x.Container)
		return ok1 && ok2 && !st.suspect[x.Container] && c.Kind == onepdf.EntryInUse && entryEqual(c, d) && c.Offset < a.end
	}
	return x.Kind == onepdf.EntryInUse && x.Offset < a.end
}

type objDiff struct {
	num      int
	old, new onepdf.Object
	had, has bool
	unseen   bool // the comments or null entries of the object changed
}

func (st *stepper) step(a, b *view) {
	st.a, st.b = a, b
	st.newObj, st.claimed, st.walked, st.dts = map[int]bool{}, map[int]bool{}, map[int]bool{}, map[int]bool{}
	st.judged, st.filled, st.brought = map[takerKey]bool{}, map[groupKey]bool{}, map[dictKey]bool{}
	// Which numbers may differ is noted for the next signature that compares
	// these two revisions. Reading that needed a repair makes the answer depend
	// on what was read before, so then nothing is noted or taken from a note.
	pair := [2]int64{a.end, b.end}
	nums, noted := st.v.changed[pair]
	noted = noted && len(st.suspect) == 0
	if !noted {
		nums = mergeSorted(st.objectsOf(a), st.objectsOf(b))
	}
	var may []int
	var diffs []objDiff
	for i := 0; i < len(nums); i++ {
		n := nums[i]
		if noted && len(st.suspect) > 0 {
			// From here on every number has to be looked at.
			done := -1
			if i > 0 {
				done = nums[i-1]
			}
			nums, noted = mergeSorted(st.objectsOf(a), st.objectsOf(b)), false
			i = sort.SearchInts(nums, done+1) - 1
			continue
		}
		if !st.spend(1) {
			return
		}
		d := objDiff{num: n, had: present(a, n), has: present(b, n)}
		if !d.had && !d.has || d.had && d.has && st.unchanged(a, b, n) {
			continue
		}
		may = append(may, n)
		okOld, okNew := true, true
		if d.had {
			d.old, okOld = st.load(a, n)
		}
		if d.has {
			d.new, okNew = st.load(b, n)
		}
		if d.had && d.has {
			x, _ := a.doc.XRef(n)
			y, _ := b.doc.XRef(n)
			if x.Generation != y.Generation {
				// References to it now mean nothing to some readers.
				st.unaccounted(n, renumbered)
			}
			if okOld && okNew {
				same, unseen := st.written(a, b, n, d.new)
				if same && st.equal(d.old, d.new) {
					continue
				}
				d.unseen = unseen
			}
		}
		if !d.had {
			if st.inS[n] {
				// A signed object that comes back is compared with what was signed.
				d.old, okOld = st.load(st.signed, n)
				x, _ := st.signed.doc.XRef(n)
				y, _ := b.doc.XRef(n)
				if x.Generation != y.Generation {
					st.unaccounted(n, renumbered)
				}
				if okOld && okNew {
					same, unseen := st.written(st.signed, b, n, d.new)
					if same && x.Generation == y.Generation && st.equal(d.old, d.new) {
						continue
					}
					d.unseen = unseen
				}
				d.had = true
			} else {
				st.newObj[n] = true
				switch {
				case st.referenced[n]:
					st.refuse(n, "an object the signed revision refers to was supplied afterwards")
					st.claimed[n] = true
				case st.rolesOf(a).roles[n]&roleContent != 0:
					st.refuse(n, "an object an appearance already refers to was supplied afterwards")
					st.claimed[n] = true
				case st.awaited[n]:
					st.refuse(n, "an object an earlier update refers to was supplied afterwards")
					st.claimed[n] = true
				case st.mentioned(n):
					st.unaccounted(n, "an object number the signed revision refers to was supplied afterwards")
				}
			}
		}
		if _, ok := d.new.(onepdf.Ref); ok {
			// Some readers follow an object that is only a reference, others show nothing.
			st.unaccounted(n, "an added or changed object is only a reference to another")
		}
		if !okOld || !okNew {
			st.unfinished(n, "a changed object cannot be read")
		}
		diffs = append(diffs, d)
	}
	// A list cut short at maxObjectsCompared is not noted: the next signature
	// has to be told of the cut too.
	if !noted && len(st.suspect) == 0 && max(a.doc.ObjectCount(), b.doc.ObjectCount()) <= maxObjectsCompared && st.v.changedLen+len(may) <= maxChangedKept {
		if st.v.changed == nil {
			st.v.changed = map[[2]int64][]int{}
		}
		if _, ok := st.v.changed[pair]; !ok {
			st.v.changed[pair], st.v.changedLen = may, st.v.changedLen+len(may)
		}
	}

	for _, d := range diffs {
		st.vetted[d.num] = true
	}
	dss := st.reach(b.doc.Catalog().Raw("DSS"))
	st.noteReferences(diffs, dss)
	st.readReached()

	st.fieldsB = st.walkFields(b)
	// The map may have been made for an earlier step.
	if !st.spend(len(st.fieldsB) >> 4) {
		return
	}
	for num, fi := range st.fieldsB {
		if r, ok := fi.value.(onepdf.Ref); ok && fi.plainSignature() && st.newObj[r.Number] {
			if t, _ := dictOf(b.doc.Resolve(r)).Name("Type"); t == "DocTimeStamp" {
				st.dts[num] = true
			}
		}
	}

	ta, tb := a.doc.Trailer(), b.doc.Trailer()
	rootA, rootB := ta.Raw("Root"), tb.Raw("Root")
	if !st.equal(rootA, rootB) {
		r, _ := rootB.(onepdf.Ref)
		st.refuse(r.Number, "the document catalog was replaced")
	}
	if !st.equal(ta.Raw("Encrypt"), tb.Raw("Encrypt")) {
		st.refuse(0, "the encryption of the file changed")
	}
	infoA, _ := ta.Raw("Info").(onepdf.Ref)
	infoB, _ := tb.Raw("Info").(onepdf.Ref)
	if infoA.Number != infoB.Number && infoB.Number != 0 {
		st.add(infoB.Number, ChangeOther, true, "the document information dictionary was replaced")
		if st.newObj[infoB.Number] {
			st.claimed[infoB.Number] = true
		}
	}

	for _, d := range diffs {
		if st.ranOut() {
			return
		}
		switch {
		case !d.had:
		case d.has:
			st.existing(d)
		default:
			st.deleted(d)
		}
	}
	// Where a number comes into use that was not in use when signed, what it
	// is for may rest on any signed object: all are read, so that readCleanly
	// hears of any that is broken.
	if len(st.newObj) > 0 {
		st.mentioned(0)
	}
	for _, d := range diffs {
		if d.had || st.claimed[d.num] || isStructural(d.new) {
			continue
		}
		if dss[d.num] {
			st.add(d.num, ChangeValidationData, true, "validation data added")
		} else {
			st.add(d.num, ChangeOther, true, "a new object that no checked object refers to")
		}
	}
}

const renumbered = "an object was given another generation number"

// noteReferences looks through what an update wrote for the references it
// makes, and notes what each is made as.
func (st *stepper) noteReferences(diffs []objDiff, dss map[int]bool) {
	root, _ := st.b.doc.Trailer().Raw("Root").(onepdf.Ref)
	for _, d := range diffs {
		if !d.has {
			continue
		}
		set := st.rolesOf(st.a).roles[d.num]
		if st.inS[d.num] {
			set |= st.signedRoles.roles[d.num]
		}
		unused := set&^roleLenient == 0
		switch dict, _ := d.new.(*onepdf.Dict); {
		case dict != nil && d.num == root.Number:
			if !st.spend(keyCost(dict)) {
				return
			}
			for k, v := range dict.All() {
				as := roleOther
				switch k {
				case "DSS":
					as = roleStore
				case "Metadata":
					as = roleMetadata
				}
				st.checkReferences(d.num, v, as)
			}
		case unused && isStructural(d.new):
			// The trailer entries in such a dictionary are read as the trailer's.
			st.checkReferences(d.num, d.new, 0)
		case unused && dss[d.num]:
			st.checkReferences(d.num, d.new, roleStore)
		default:
			st.checkReferences(d.num, d.new, roleOther)
		}
	}
	for k, v := range st.b.doc.Revisions()[st.rev].Trailer().All() {
		as := roleOther
		if _, ok := v.(onepdf.Ref); ok && k == "Info" {
			as = roleInfo
		}
		st.checkReferences(0, v, as)
	}
}

// checkReferences looks for a reference, written in an added or changed object,
// whose generation is not its target's: some readers follow it by number and
// others take it for null. It notes each as made in the way as says, or not at
// all if as is zero.
func (st *stepper) checkReferences(num int, o onepdf.Object, as role) {
	stack := []onepdf.Object{o}
	mismatched := false
	for len(stack) > 0 && st.spend(1) {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r, ok := cur.(onepdf.Ref)
		if !ok {
			st.children(cur, func(x onepdf.Object) { stack = append(stack, x) })
			continue
		}
		if as != 0 {
			st.usedAs[r.Number] |= as
			if as == roleOther && !present(st.b, r.Number) {
				st.awaited[r.Number] = true
			}
		}
		if !st.referenced[r.Number] && !st.vetted[r.Number] {
			st.vetted[r.Number] = true
			st.reached = append(st.reached, r.Number)
		}
		if e, ok := st.b.doc.XRef(r.Number); ok && e.Kind != onepdf.EntryFree && e.Generation != r.Generation && !mismatched {
			mismatched = true
			st.unaccounted(num, "a reference names another generation than its object has")
		}
	}
}

func mergeSorted(a, b []int) []int {
	out := make([]int, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case j >= len(b) || (i < len(a) && a[i] < b[j]):
			out = append(out, a[i])
			i++
		case i >= len(a) || b[j] < a[i]:
			out = append(out, b[j])
			j++
		default:
			out = append(out, a[i])
			i++
			j++
		}
	}
	return out
}

// isStructural reports a stream that says it is a cross-reference or object stream.
func isStructural(o onepdf.Object) bool {
	s, ok := o.(*onepdf.Stream)
	if !ok {
		return false
	}
	t, _ := s.Dict().Name("Type")
	return t == "XRef" || t == "ObjStm"
}

func dictOf(o onepdf.Object) *onepdf.Dict {
	switch v := o.(type) {
	case *onepdf.Dict:
		return v
	case *onepdf.Stream:
		return v.Dict()
	}
	return nil
}

// rolesFor gives the rules an object of the older revision is under, with the
// notes on the form and the pages that go with them. An object of the signed
// revision keeps what it had there, and gains what it has since taken on. A
// widget is both a field and an annotation, and is judged as the first of the
// two that the signed revision knew it as. An object with no role in the signed
// revision gains none: no change of it is allowed by a later use.
func (st *stepper) rolesFor(n int) (role, *roleMap) {
	prev := st.rolesOf(st.a)
	now := prev.roles[n]
	if !st.inS[n] {
		if now&roleField != 0 {
			now &^= roleAnnotation
		}
		return now, prev
	}
	signed := st.signedRoles
	set := signed.roles[n]
	if set == 0 {
		return now & roleContent, prev
	}
	const widget = roleField | roleAnnotation
	extra := now &^ roleLenient
	if set&widget != 0 {
		extra &^= widget
	}
	roles := signed
	if set&roleContent == 0 && extra&roleContent != 0 || set&widget == 0 && extra&roleField != 0 {
		roles = prev
	}
	set |= extra
	if set&roleField != 0 {
		set &^= roleAnnotation
	}
	return set, roles
}

// overhead reports a cross-reference or object stream that is only part of the
// file's own bookkeeping: its members are compared one by one. Neither the
// signed revision nor the one before the change uses it for anything else, and
// nothing an update wrote refers to it.
func (st *stepper) overhead(d objDiff) bool {
	return st.rolesOf(st.a).roles[d.num] == 0 && (!st.inS[d.num] || st.signedRoles.roles[d.num] == 0) &&
		!st.referenced[d.num] && st.usedAs[d.num] == 0 && isStructural(d.old)
}

// existing judges an object that the older revision held and the newer one changed.
func (st *stepper) existing(d objDiff) {
	n := d.num
	if st.overhead(d) {
		return
	}
	set, roles := st.rolesFor(n)
	// What only lets changes through does so while nothing else refers to it,
	// and no other rule applies.
	excused := set != 0 && set&^roleLenient == 0 && st.usedAs[n]&^set == 0
	// No role allows a comment or a null entry to come or go.
	// A key given twice is said already, and makes the result unknown.
	if d.unseen && !st.unsure[n] && !excused {
		st.refuse(n, "an object of the signed revision was written with other comments or null entries")
		st.claimReach(d.new)
		return
	}
	if excused {
		switch {
		case set&roleStore != 0:
			st.add(n, ChangeValidationData, true, "validation data changed")
			st.claimReach(d.new)
		case set&roleMetadata != 0:
			st.add(n, ChangeOther, true, "the document metadata changed")
		default:
			st.add(n, ChangeOther, true, "the document information dictionary changed")
		}
		return
	}
	if set&roleContent != 0 {
		if roles.direct[n] {
			st.add(n, ChangePageContent, false, "page content or resources changed")
		} else {
			st.refuse(n, "something a page or an appearance draws with changed")
		}
		st.claimReach(d.new)
		return
	}
	if set&^roleLenient == 0 {
		st.refuse(n, "an object of the signed revision changed")
		st.claimReach(d.new)
		return
	}
	oldD, ok1 := d.old.(*onepdf.Dict)
	newD, ok2 := d.new.(*onepdf.Dict)
	oldL, ok3 := d.old.(*onepdf.Array)
	newL, ok4 := d.new.(*onepdf.Array)
	if set&(roleCatalog|roleForm|rolePage|roleField|roleAnnotation) != 0 && (!ok1 || !ok2) {
		st.refuse(n, "a dictionary of the document was replaced by something else")
		st.claimReach(d.new)
		set &^= roleCatalog | roleForm | rolePage | roleField | roleAnnotation
	}
	if set&(roleFieldList|roleAnnotList) != 0 && (!ok3 || !ok4) {
		st.refuse(n, "a list of the document was replaced by something else")
		st.claimReach(d.new)
		set &^= roleFieldList | roleAnnotList
	}
	if set&roleCatalog != 0 {
		st.catalogRule(n, oldD, newD)
	}
	if set&roleForm != 0 {
		st.formRule(n, oldD, newD)
	}
	if set&roleFieldList != 0 {
		st.fieldsRule(n, oldL, newL)
	}
	if set&rolePage != 0 {
		st.pageRule(n, oldD, newD)
	}
	if set&roleAnnotList != 0 {
		st.annotsRule(n, oldL, newL)
	}
	if set&roleField != 0 {
		if fi := roles.fields[n]; fi != nil {
			st.fieldReadings(n, oldD, newD, fi)
		}
	}
	if set&roleAnnotation != 0 {
		if t, _ := newD.Name("Subtype"); t == "Widget" || oldD.Has("FT") || oldD.Has("Parent") {
			st.touched = true
		}
		// A widget that the form does not list takes and gives values all the same.
		if t, _ := newD.Name("Subtype"); t == "Widget" && (!st.sameEntry(oldD, newD, "V") || !st.sameEntry(oldD, newD, "I")) {
			up, _, _ := st.upward(st.b, newD, fieldInfo{})
			value := st.b.doc.Resolve(up.value)
			f := filling{num: n, cat: ChangeFormFieldValue, ft: up.ft, value: value, sig: up.sig && st.isSignature(value)}
			st.takers(f, newD, up.name, up.ft, up.ff)
		}
		st.judge(n, ChangeAnnotation, st.level == 3, st.onlyDates(oldD, newD) && !st.dangles(newD), "an existing annotation changed")
		st.claimReach(d.new)
	}
}

func (st *stepper) deleted(d objDiff) {
	if st.overhead(d) {
		return
	}
	set, roles := st.rolesFor(d.num)
	switch {
	case set&(roleContent|roleCatalog|roleForm|roleFieldList|rolePage) == 0 && roles.annots[d.num]:
		old, _ := d.old.(*onepdf.Dict)
		st.judge(d.num, ChangeAnnotation, st.level == 3, st.showsNothing(old), "an annotation was deleted")
	default:
		st.refuse(d.num, "an object of the signed revision was deleted")
	}
}

// equal compares two objects structurally: references by number and generation,
// dictionaries without regard to key order, streams by dictionary and stored bytes.
func (st *stepper) equal(x, y onepdf.Object) bool {
	type pair struct{ x, y onepdf.Object }
	stack := []pair{{x, y}}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !st.spend(1) {
			return false
		}
		switch a := p.x.(type) {
		case nil:
			if p.y != nil {
				return false
			}
		case onepdf.Name:
			if !st.spend(len(a) >> 6) {
				return false
			}
			if b, ok := p.y.(onepdf.Name); !ok || b != a && !(st.asRead && b == onepdf.Name(readAs(string(a)))) {
				return false
			}
		case onepdf.String:
			if !st.spend(len(a)>>6) || p.x != p.y {
				return false
			}
		case onepdf.Bool, onepdf.Int, onepdf.Real, onepdf.Ref:
			if p.x != p.y {
				return false
			}
		case *onepdf.Array:
			b, ok := p.y.(*onepdf.Array)
			// Charged before the items are queued: the walk may end before it comes to them.
			if !ok || a.Len() != b.Len() || !st.spend(a.Len()>>2) {
				return false
			}
			for i := 0; i < a.Len(); i++ {
				if x, y := hook.Written(a, "", i), hook.Written(b, "", i); !st.sameSpelling(x, y) && x != "" && y != "" {
					return false
				}
				stack = append(stack, pair{a.Raw(i), b.Raw(i)})
			}
		case *onepdf.Dict:
			b, ok := p.y.(*onepdf.Dict)
			if !ok || !st.spend(keyCost(a)) || !sameEntries(a, b) || !dictEqual(a, b, st.asRead, func(x, y onepdf.Object) { stack = append(stack, pair{x, y}) }) {
				return false
			}
		case *onepdf.Stream:
			b, ok := p.y.(*onepdf.Stream)
			if !ok || a.StoredLength() != b.StoredLength() || !st.spend(int(a.StoredLength()>>10)) {
				return false
			}
			if !st.spend(keyCost(a.Dict())) || !sameEntries(a.Dict(), b.Dict()) || !dictEqual(a.Dict(), b.Dict(), st.asRead, func(x, y onepdf.Object) { stack = append(stack, pair{x, y}) }) {
				return false
			}
			ra, e1 := a.Raw()
			rb, e2 := b.Raw()
			if e1 != nil || e2 != nil || !bytes.Equal(ra, rb) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// keyCost is what going through a dictionary's keys costs.
func keyCost(d *onepdf.Dict) int {
	bytes := 0
	for k := range d.All() {
		bytes += len(k)
	}
	return d.Len()>>2 + bytes>>6
}

// dictEqual checks that two dictionaries have the same keys and queues each pair of values for comparison.
func dictEqual(a, b *onepdf.Dict, asRead bool, push func(x, y onepdf.Object)) bool {
	if a.Len() != b.Len() {
		return false
	}
	for k, av := range a.All() {
		if asRead {
			k = readAs(k)
		}
		if !b.Has(k) {
			return false
		}
		push(av, b.Raw(k))
	}
	return true
}

// readAs is a name as the caller's document reads it: bytes that are not valid
// UTF-8 are taken for Latin-1. The documents compared here keep the bytes.
func readAs(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	r := make([]rune, len(s))
	for i := range len(s) {
		r[i] = rune(s[i])
	}
	return string(r)
}

// listItems returns the elements of an array object as stored: all of them, or
// none once the budget has run out, which refuses the whole comparison.
func (st *stepper) listItems(o onepdf.Object) []onepdf.Object {
	a, ok := o.(*onepdf.Array)
	if !ok || !st.spend(a.Len()) {
		return nil
	}
	out := make([]onepdf.Object, a.Len())
	for i := range out {
		out[i] = a.Raw(i)
	}
	return out
}

// rawList reads a list-valued entry that may be absent, direct or an indirect array, in revision v.
func (st *stepper) rawList(v *view, d *onepdf.Dict, key string) []onepdf.Object {
	if d == nil {
		return nil
	}
	return st.listItems(v.doc.Resolve(d.Raw(key)))
}

// claimReach marks the new objects reachable from o through new objects as
// accounted for. Each is walked once in a step.
func (st *stepper) claimReach(o onepdf.Object) {
	stack := []onepdf.Object{o}
	for len(stack) > 0 && st.spend(1) {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r, ok := cur.(onepdf.Ref)
		if !ok {
			st.children(cur, func(x onepdf.Object) { stack = append(stack, x) })
			continue
		}
		if !st.newObj[r.Number] || st.walked[r.Number] {
			continue
		}
		st.walked[r.Number], st.claimed[r.Number] = true, true
		x, _ := st.b.doc.Object(r.Number)
		stack = append(stack, x)
	}
}

// reach returns the numbers of every object reachable from o in the newer revision (o itself, if a reference, included).
func (st *stepper) reach(o onepdf.Object) map[int]bool {
	out := map[int]bool{}
	stack := []onepdf.Object{o}
	for len(stack) > 0 && st.spend(1) {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r, ok := cur.(onepdf.Ref)
		if !ok {
			st.children(cur, func(x onepdf.Object) { stack = append(stack, x) })
			continue
		}
		if !out[r.Number] {
			out[r.Number] = true
			x, _ := st.b.doc.Object(r.Number)
			stack = append(stack, x)
		}
	}
	return out
}

// walkFields maps the object number of every field and widget in the revision's form.
func (st *stepper) walkFields(v *view) map[int]*fieldInfo {
	if v.fields != nil {
		return v.fields
	}
	out := map[int]*fieldInfo{}
	size := int64(0)
	form := v.doc.Catalog().Dict("AcroForm")
	items := st.rawList(v, form, "Fields")
	type node struct {
		d     *onepdf.Dict
		name  *fieldName
		ft    onepdf.Name
		ff    int64
		value onepdf.Object
		above []onepdf.Object // other values further up
	}
	var stack []node
	// An entry that names a parent may be listed below it too, where it takes
	// more from above: those are read last.
	// The list was paid for as it was read, so this is at little cost.
	st.spend(len(items) >> 2)
	for _, kid := range []bool{true, false} {
		for i := len(items) - 1; i >= 0; i-- {
			if d, ok := v.doc.Resolve(items[i]).(*onepdf.Dict); ok && d.Has("Parent") == kid {
				stack = append(stack, node{d: d})
			}
		}
	}
	for len(stack) > 0 && st.spend(1) {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		num := n.d.Ref().Number
		name := n.name
		name = v.named(name, n.d)
		ft, value, ff, above := n.ft, n.value, n.ff, n.above
		if x, ok := n.d.Int("Ff"); ok {
			ff = x | ff&fieldStrict
		}
		if x, ok := n.d.Name("FT"); ok {
			ft = x
		}
		// The value above stays a reading of the field: see parents.go.
		tooMany := false
		if n.d.Has("V") {
			if own := n.d.Raw("V"); own != value {
				if value != nil {
					above = addValue(slices.Clip(above), value, &tooMany)
				}
				value = own
			}
		}
		if num != 0 {
			down := fieldInfo{name: name, sig: ft == "Sig", value: value, ft: ft, ff: ff, unfollowed: tooMany}
			if fi := out[num]; fi != nil {
				// Listed again: what is under it has been gone through.
				st.note(fi, down)
				st.noteValues(fi, down, above)
				continue
			}
			fi := &down
			fi.parented = n.d.Has("Parent")
			st.noteParents(v, fi, n.d, n.ft)
			st.noteValues(fi, down, above)
			out[num] = fi
			size += 128
			if s, ok := value.(onepdf.String); ok {
				size += int64(len(s))
			}
			size += 128 * int64(len(fi.also))
		}
		kids := st.rawList(v, n.d, "Kids")
		for i := len(kids) - 1; i >= 0; i-- {
			if k, ok := v.doc.Resolve(kids[i]).(*onepdf.Dict); ok {
				stack = append(stack, node{d: k, name: name, ft: ft, ff: ff, value: value, above: above})
			}
		}
	}
	if !st.ranOut() {
		v.fields, v.fieldBytes = out, size
	}
	return out
}

// pages returns the inner nodes and the leaves of a revision's page tree. A
// node written as a stream is read for its dictionary, as viewers do.
func (st *stepper) pages(v *view) (nodes, leaves []*onepdf.Dict) {
	top := dictOf(v.doc.Resolve(v.doc.Catalog().Raw("Pages")))
	if top == nil {
		return nil, nil
	}
	stack := []*onepdf.Dict{top}
	seen := map[int]bool{}
	for len(stack) > 0 && st.spend(1) {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if num := n.Ref().Number; num != 0 {
			if seen[num] {
				continue
			}
			seen[num] = true
		}
		if n.Get("Kids") == nil {
			leaves = append(leaves, n)
			continue
		}
		nodes = append(nodes, n)
		kids := st.rawList(v, n, "Kids")
		for i := len(kids) - 1; i >= 0; i-- {
			if k := dictOf(v.doc.Resolve(kids[i])); k != nil {
				stack = append(stack, k)
			}
		}
	}
	return nodes, leaves
}

// rolesOf says what each object of a revision is for.
func (st *stepper) rolesOf(v *view) *roleMap {
	if v.roles != nil {
		return v.roles
	}
	m := &roleMap{roles: map[int]role{}, direct: map[int]bool{}, annots: map[int]bool{}}
	assign := func(n int, r role) {
		if n != 0 {
			m.roles[n] |= r
		}
	}
	assignRef := func(o onepdf.Object, r role) {
		if ref, ok := o.(onepdf.Ref); ok {
			assign(ref.Number, r)
		}
	}
	trailer, catalog := v.doc.Trailer(), v.doc.Catalog()
	nodes, leaves := st.pages(v)

	// First everything that is drawn. A page or the catalog reached from here
	// is not thereby drawn, so those are not entered.
	stop := map[int]bool{catalog.Ref().Number: true}
	for _, p := range nodes {
		stop[p.Ref().Number] = true
	}
	for _, p := range leaves {
		stop[p.Ref().Number] = true
	}
	seen := map[int]bool{}
	draw := func(o onepdf.Object, r role) {
		stack := []onepdf.Object{o}
		for len(stack) > 0 && st.spend(1) {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch x := cur.(type) {
			case onepdf.Ref:
				if seen[x.Number] || stop[x.Number] {
					continue
				}
				seen[x.Number] = true
				assign(x.Number, r)
				o, _ := v.doc.Object(x.Number)
				stack = append(stack, o)
			default:
				st.children(x, func(y onepdf.Object) { stack = append(stack, y) })
			}
		}
	}
	direct := func(o onepdf.Object) {
		if r, ok := o.(onepdf.Ref); ok {
			m.direct[r.Number] = true
			o = v.doc.Resolve(r)
		}
		if a, ok := o.(*onepdf.Array); ok {
			for _, it := range st.listItems(a) {
				if r, ok := it.(onepdf.Ref); ok {
					m.direct[r.Number] = true
				}
			}
		}
	}
	var annots []onepdf.Object
	// Pages may share their lists: each list and each annotation is taken once.
	listed, collected := map[onepdf.Ref]bool{}, map[onepdf.Ref]bool{}
	for _, p := range nodes {
		assign(p.Ref().Number, roleContent)
		draw(p.Raw("Resources"), roleContent)
	}
	contents := map[onepdf.Ref]bool{}
	for _, p := range leaves {
		if r, ok := p.Raw("Contents").(onepdf.Ref); !ok || !contents[r] {
			if ok {
				contents[r] = true
			}
			direct(p.Raw("Contents"))
		}
		if r, ok := p.Raw("Resources").(onepdf.Ref); ok {
			m.direct[r.Number] = true
		}
		draw(p.Raw("Contents"), roleContent)
		draw(p.Raw("Resources"), roleContent)
		if r, ok := p.Raw("Annots").(onepdf.Ref); ok {
			m.annots[r.Number] = true
			if listed[r] {
				continue
			}
			listed[r] = true
		}
		for _, it := range st.rawList(v, p, "Annots") {
			if r, ok := it.(onepdf.Ref); ok {
				m.annots[r.Number] = true
				if collected[r] {
					continue
				}
				collected[r] = true
			}
			annots = append(annots, it)
		}
	}
	for _, it := range annots {
		if d := dictOf(v.doc.Resolve(it)); d != nil {
			draw(d.Raw("AP"), roleContent)
		}
	}
	formValue := catalog.Raw("AcroForm")
	form, _ := v.doc.Resolve(formValue).(*onepdf.Dict)
	if form != nil {
		draw(form.Raw("DR"), roleContent)
	}

	assignRef(trailer.Raw("Root"), roleCatalog)
	assignRef(formValue, roleForm)
	if form != nil {
		assignRef(form.Raw("Fields"), roleFieldList)
	}
	for _, p := range leaves {
		assign(p.Ref().Number, rolePage)
		assignRef(p.Raw("Annots"), roleAnnotList)
	}
	m.fields = st.walkFields(v)
	for n := range m.fields {
		assign(n, roleField)
	}
	for _, it := range annots {
		assignRef(it, roleAnnotation)
	}
	clear(seen)
	draw(catalog.Raw("DSS"), roleStore)
	assignRef(catalog.Raw("Metadata"), roleMetadata)
	assignRef(trailer.Raw("Info"), roleInfo)
	if !st.ranOut() {
		v.roles = m // kept for the other signatures only when complete
	}
	return m
}

// withdrawExcuses takes the role of document information, metadata or
// validation data from every object of the signed revision that is also
// referred to from somewhere else: changing it would change that too. For the
// same reason a list of annotations or fields that something else also refers
// to may not change at all.
func (st *stepper) withdrawExcuses(m *roleMap) {
	var lost []int
	// Where a page or the form names its list, the reference is a proper one.
	const lists = roleAnnotList | roleFieldList
	// check looks at the references inside o, which are a proper use of objects
	// with the role proper (zero: of none).
	check := func(o onepdf.Object, proper role) {
		stack := []onepdf.Object{o}
		for len(stack) > 0 && st.spend(1) {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			r, ok := cur.(onepdf.Ref)
			if !ok {
				st.children(cur, func(x onepdf.Object) { stack = append(stack, x) })
				continue
			}
			if got := m.roles[r.Number]; got&lists != 0 && got&lists&proper == 0 {
				m.roles[r.Number] |= roleContent
			}
			if got := m.roles[r.Number]; got&roleLenient&^proper != 0 {
				m.roles[r.Number] &^= roleLenient
				lost = append(lost, r.Number)
			}
		}
	}
	for k, v := range st.signed.doc.Trailer().All() {
		proper := role(0)
		if _, ok := v.(onepdf.Ref); ok && k == "Info" {
			proper = roleInfo
		}
		check(v, proper)
	}
	root, _ := st.signed.doc.Trailer().Raw("Root").(onepdf.Ref)
	for _, n := range sortedNumbers(st.referenced) {
		o, _ := st.signed.doc.Object(n)
		if d, ok := o.(*onepdf.Dict); ok && n == root.Number {
			for k, v := range d.All() {
				if form, ok := v.(*onepdf.Dict); ok && k == "AcroForm" {
					for k, v := range form.All() {
						check(v, listRole(k))
					}
					continue
				}
				proper := role(0)
				switch k {
				case "DSS":
					proper = roleStore
				case "Metadata":
					proper = roleMetadata
				}
				check(v, proper)
			}
			continue
		}
		if d, ok := o.(*onepdf.Dict); ok && m.roles[n]&(rolePage|roleForm) != 0 {
			for k, v := range d.All() {
				if m.roles[n]&roleForm != 0 || k == "Annots" {
					check(v, listRole(k))
				} else {
					check(v, 0)
				}
			}
			continue
		}
		proper := role(0)
		if m.roles[n]&^roleStore == 0 {
			proper = roleStore
		}
		check(o, proper)
	}
	// What referred to validation data as validation data may have lost that role since.
	for len(lost) > 0 && !st.ranOut() {
		n := lost[len(lost)-1]
		lost = lost[:len(lost)-1]
		o, _ := st.signed.doc.Object(n)
		check(o, 0)
	}
}

// listRole is the role of the list that the entry of a page or the form names.
func listRole(key string) role {
	switch key {
	case "Annots":
		return roleAnnotList
	case "Fields":
		return roleFieldList
	}
	return 0
}

func sortedNumbers(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// catalogRule judges a changed catalog key by key.
func (st *stepper) catalogRule(num int, oldD, newD *onepdf.Dict) {
	for _, k := range st.unionKeys(oldD, newD) {
		if st.sameEntry(oldD, newD, k) {
			continue
		}
		switch k {
		case "AcroForm":
			fd, _ := st.b.doc.Resolve(newD.Raw(k)).(*onepdf.Dict)
			var of *onepdf.Dict
			if oldD.Has(k) {
				was := st.a.doc.Resolve(oldD.Raw(k))
				if of, _ = was.(*onepdf.Dict); of == nil && dictOf(was) != nil {
					// Viewers read it, and what replaces it is not compared with it.
					st.unchecked(num, ChangeOther, "a form that was not a dictionary was replaced")
				}
			}
			if fd == nil {
				st.refuse(num, "the catalog's /AcroForm was replaced by something that is not a form")
				continue
			}
			st.claim(newD.Raw(k))
			st.formRule(num, of, fd)
		case "DSS":
			st.add(num, ChangeValidationData, true, "validation data (/DSS) was added or changed")
			st.claimReach(newD.Raw(k))
		case "Metadata":
			st.add(num, ChangeOther, true, "the document metadata changed")
			st.claimReach(newD.Raw(k))
		default:
			st.refuse(num, "the catalog entry /"+k+" changed")
			st.claimReach(newD.Raw(k))
		}
	}
}

// claim marks the object o names, if it names a new one, as accounted for,
// without its contents.
func (st *stepper) claim(o onepdf.Object) {
	if r, ok := o.(onepdf.Ref); ok && st.newObj[r.Number] {
		st.claimed[r.Number] = true
	}
}

// unionKeys returns the keys of both, or none once the budget has run out.
func (st *stepper) unionKeys(a, b *onepdf.Dict) []string {
	if !st.spend(keyCost(a) + keyCost(b)) {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range []*onepdf.Dict{a, b} {
		for _, k := range d.Keys() {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// formRule judges a change to the AcroForm dictionary (oldD may be nil when the update created the form).
func (st *stepper) formRule(num int, oldD, newD *onepdf.Dict) {
	st.touched = true
	for _, k := range st.unionKeys(oldD, newD) {
		if st.sameEntry(oldD, newD, k) {
			continue
		}
		switch k {
		case "Fields":
			st.claim(newD.Raw(k))
			st.listEntry(num, oldD, newD, k, ChangeFormFieldValue, "the form's field list")
			st.fieldsRule(num, st.rawArray(st.a, oldD, k), st.rawArray(st.b, newD, k))
		case "SigFlags":
			o, n := oldD.IntOr(k, 0), newD.IntOr(k, 0)
			_, number := newD.Get(k).(onepdf.Int)
			ok := (number || !newD.Has(k)) && n&o == o && st.permits(len(st.dts) > 0)
			st.add(num, ChangeNewSignature, ok, "the form's signature flags changed")
		case "DR":
			ok := st.keepsResources(oldD.Get(k), newD.Get(k)) && st.permits(len(st.dts) > 0)
			confirmed := !ok || !st.suppliesSigned(oldD.Dict(k), newD.Dict(k)) &&
				!(st.addsResources(oldD.Get(k), newD.Get(k)) && st.viewerDrawsFields())
			st.judge(num, ChangeOther, ok, confirmed, "the form's default resources changed")
			st.claimReach(newD.Raw(k))
		default:
			st.refuse(num, "the form entry /"+k+" changed")
			st.claimReach(newD.Raw(k))
		}
	}
}

// keepsResources reports whether the form's default resources still hold what
// they held, and perhaps more: new categories and new names. A viewer draws
// fields with these, so an entry that is there may not change in any way, not
// even by gaining a key of its own.
func (st *stepper) keepsResources(oldO, newO onepdf.Object) bool {
	if oldO == nil {
		_, ok := newO.(*onepdf.Dict)
		return ok
	}
	od, ok1 := oldO.(*onepdf.Dict)
	nd, ok2 := newO.(*onepdf.Dict)
	if !ok1 || !ok2 || !st.spend(keyCost(od)) {
		return false
	}
	seen := map[int]bool{} // objects already found unchanged
	for category := range od.All() {
		if !st.spend(1) || !nd.Has(category) {
			return false
		}
		oc, isDict := st.a.doc.Resolve(od.Raw(category)).(*onepdf.Dict)
		if !isDict {
			// /ProcSet, say: the category is itself the entry.
			if !st.keepsEntry(od, nd, category, seen) {
				return false
			}
			continue
		}
		nc, ok := st.b.doc.Resolve(nd.Raw(category)).(*onepdf.Dict)
		if !ok || !st.spend(keyCost(oc)) {
			return false
		}
		for name := range oc.All() {
			if !st.spend(1) || !st.keepsEntry(oc, nc, name, seen) {
				return false
			}
		}
	}
	return true
}

// keepsEntry reports that an entry is written as before, a reference where one
// stood and a direct value where that stood, and that every object it reaches
// is unchanged too.
func (st *stepper) keepsEntry(od, nd *onepdf.Dict, key string, seen map[int]bool) bool {
	if !st.sameEntry(od, nd, key) {
		return false
	}
	stack := []onepdf.Object{od.Raw(key)}
	for len(stack) > 0 {
		if !st.spend(1) {
			return false
		}
		o := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if r, ok := o.(onepdf.Ref); ok {
			if seen[r.Number] {
				continue
			}
			seen[r.Number] = true
			if o, ok = st.keptObject(r.Number); !ok {
				return false
			}
			// An object may be nothing but a reference to another.
			if next, ok := o.(onepdf.Ref); ok {
				stack = append(stack, next)
				continue
			}
		}
		st.children(o, func(x onepdf.Object) { stack = append(stack, x) })
	}
	// children queues nothing once the budget has run out.
	return !st.ranOut()
}

// keptObject returns object n of the older revision if the newer one has it
// unchanged, or nil if neither has it.
func (st *stepper) keptObject(n int) (onepdf.Object, bool) {
	had, has := present(st.a, n), present(st.b, n)
	if !had || !has {
		return nil, had == has
	}
	old, ok := st.load(st.a, n)
	if !ok {
		return nil, false
	}
	if st.unchanged(st.a, st.b, n) {
		return old, true
	}
	x, _ := st.a.doc.XRef(n)
	y, _ := st.b.doc.XRef(n)
	cur, ok := st.load(st.b, n)
	if !ok || x.Generation != y.Generation {
		return nil, false
	}
	same, _ := st.written(st.a, st.b, n, cur)
	return old, same && st.equal(old, cur)
}

// fieldsRule judges the /Fields list of the form: appended new fields are form
// fill, anything else is a change to the form's structure.
func (st *stepper) fieldsRule(num int, oldA, newA *onepdf.Array) {
	oldL, newL := st.listItems(oldA), st.listItems(newA)
	if !st.prefix(oldA, newA) {
		st.add(num, ChangeFormFieldValue, false, "a field was removed, replaced or reordered in the form's field list")
		for _, it := range newL {
			st.claimReach(it)
		}
		return
	}
	// Lists read as the budget ran out may be cut short.
	if st.ranOut() {
		return
	}
	for _, it := range newL[len(oldL):] {
		st.addedField(num, it)
	}
}

// addedField judges a field, or a widget of one, that an update put in the
// form. Whether or not a page lists it, it is allowed only if it shows nothing
// or is a signature that leads to a trusted certificate.
func (st *stepper) addedField(num int, it onepdf.Object) {
	st.touched = true
	r, isRef := it.(onepdf.Ref)
	if !isRef || !st.newObj[r.Number] {
		st.add(num, ChangeFormFieldValue, false, "an existing object was added to the form's field list")
		st.claimReach(it)
		return
	}
	d := dictOf(st.b.doc.Resolve(it))
	fi := st.fieldsB[r.Number]
	switch {
	case fi.plainSignature():
		permitted := st.permits(st.dts[r.Number])
		confirmed := permitted && (st.fieldTreeShowsNothing(d) ||
			!st.dts[r.Number] && st.trustedSignature(fi.value) && st.treeSelfContained(d))
		st.judge(r.Number, ChangeNewSignature, permitted, confirmed, "a signature field was added")
	default:
		permitted := st.permits(false)
		st.judge(r.Number, ChangeFormFieldValue, permitted, permitted && st.fieldTreeShowsNothing(d), "a form field was added")
	}
	if fi.lost() {
		st.unchecked(r.Number, ChangeFormFieldValue, unfollowedParents)
	}
	if d != nil && st.dangles(d) {
		st.unchecked(r.Number, ChangeFormFieldValue, "a form field was added that refers to a missing object")
	} else if d != nil && !quiet(d) {
		st.unchecked(r.Number, ChangeFormFieldValue, "a form field was added that acts on its own")
	}
	if d != nil {
		st.bringsValue(r.Number, ChangeFormFieldValue, d)
	}
	st.claimReach(it)
}

func (st *stepper) prefix(oldA, newA *onepdf.Array) bool {
	oldL, newL := st.listItems(oldA), st.listItems(newA)
	if len(oldL) > len(newL) {
		return false
	}
	for i := range oldL {
		if !st.equal(oldL[i], newL[i]) || !st.sameItem(oldA, i, newA, i) {
			return false
		}
	}
	return true
}

const unfollowedParents = "the parents of a field cannot be followed to an end"

// fieldReadings judges a changed field or widget under every way of reading
// it, until one of them does not allow it.
func (st *stepper) fieldReadings(num int, oldD, newD *onepdf.Dict, fi *fieldInfo) {
	now := st.fieldsB[num]
	more := len(fi.also)
	if now != nil {
		more = max(more, len(now.also))
	}
	before := st.refusals
	st.fieldRule(num, oldD, newD, fi, now)
	for i := 0; i < more && st.refusals == before && st.spend(1); i++ {
		st.again = true
		st.fieldRule(num, oldD, newD, fi.reading(i), now.reading(i))
		st.again = false
	}
}

// fieldRule judges a changed field or widget dictionary: its value, appearance
// and state may change at level 2 and above unless a lock covers it, and what
// it then shows is judged by fieldContent.
func (st *stepper) fieldRule(num int, oldD, newD *onepdf.Dict, fi, now *fieldInfo) {
	st.touched = true
	var other []string
	for _, k := range st.unionKeys(oldD, newD) {
		if st.sameEntry(oldD, newD, k) {
			continue
		}
		switch k {
		case "V", "AP", "AS", "I":
		case "Lock":
			if !(fi.sig && !oldD.Has("Lock")) {
				other = append(other, k)
			}
		case "Kids":
			oldA, newA := st.rawArray(st.a, oldD, k), st.rawArray(st.b, newD, k)
			if newA == nil || !st.prefix(oldA, newA) {
				other = append(other, k)
			} else if kids := st.listItems(newA); len(kids) >= oldA.Len() && !st.again {
				for _, it := range kids[oldA.Len():] {
					st.addedField(num, it)
				}
			}
		default:
			other = append(other, k)
		}
	}
	cat := ChangeFormFieldValue
	if fi.sig {
		cat = ChangeNewSignature
	}
	// The field's value, its own or inherited, is what is signed or filled in.
	var value onepdf.Object
	if now != nil {
		value = now.value
	}
	gainedV := fi.sig && fi.value == nil && value != nil
	unfollowed := fi.unfollowed || now != nil && now.unfollowed
	if unfollowed {
		st.unchecked(num, cat, unfollowedParents)
	}
	switch {
	case len(other) > 0:
		st.add(num, cat, false, "the field's /"+other[0]+" entry changed")
	case st.locked(fi.name) || st.lockedByParents(newD, fi.name) || unfollowed && len(st.locks) > 0:
		st.add(num, cat, false, "the field "+st.title(fi.name)+" is locked by a signature")
	// A signature field whose /V named nothing keeps what it had too.
	case fi.sig && fi.value != nil && (oldD.Has("V") || newD.Has("V")):
		st.add(num, cat, false, "a signed signature field changed")
	case !st.permits(gainedV && st.dts[num]):
		st.add(num, cat, false, "the value or appearance of field "+st.title(fi.name)+" changed")
	default:
		// /RV and /I change only with /V or not at all, but count with it.
		if !st.sameEntry(oldD, newD, "V") || !st.sameEntry(oldD, newD, "I") {
			f := filling{num: num, cat: cat, ft: fi.ft, value: st.b.doc.Resolve(value), sig: fi.sig && st.isSignature(value)}
			st.takers(f, newD, fi.name, fi.ft, fi.ff)
		}
		st.fieldContent(num, cat, oldD, newD, fi, value, gainedV)
	}
	st.claimReach(newD)
}

// isSignature reports a signature dictionary.
func (st *stepper) isSignature(value onepdf.Object) bool {
	t, _ := dictOf(st.b.doc.Resolve(value)).Name("Type")
	return t == "Sig" || t == "DocTimeStamp"
}

// filledWhenSigned reports that d, as it was signed, held a value of its own or
// from above that is not empty, or had entries selected.
func (st *stepper) filledWhenSigned(d *onepdf.Dict) bool {
	n := d.Ref().Number
	// A widget written inline has its own entries only: what is above it is
	// judged with the field itself.
	if n == 0 {
		ft, _ := d.Name("FT")
		return d.Has("V") && !emptyValue(ft, st.b.doc.Resolve(d.Raw("V")))
	}
	if !st.inS[n] {
		return false
	}
	o, _ := st.signed.doc.Object(n)
	signed := dictOf(o)
	if signed == nil {
		return false
	}
	if l, ok := st.signed.doc.Resolve(signed.Raw("I")).(*onepdf.Array); ok && l.Len() > 0 {
		return true
	}
	up, _, values := st.upward(st.signed, signed, fieldInfo{})
	return slices.ContainsFunc(append(values, up.value), func(x onepdf.Object) bool {
		return !emptyValue(up.ft, st.signed.doc.Resolve(x))
	})
}

// fieldContent judges what a permitted change to a field may show. Filling what
// was empty when signed stays allowed; a value or look that was signed does not
// change unnoticed.
func (st *stepper) fieldContent(num int, cat ChangeCategory, oldD, newD *onepdf.Dict, fi *fieldInfo, value onepdf.Object, gainedV bool) {
	name := st.title(fi.name)
	desc := "the value or appearance of field " + name + " changed"
	redrawn := func(a, b *onepdf.Dict) bool {
		return !st.sameEntry(a, b, "AP") || !st.sameEntry(a, b, "AS")
	}
	if st.dangles(newD) {
		st.unchecked(num, cat, "field "+name+" refers to a missing object")
	}
	if fi.sig {
		// A viewer may draw a field that has no area, so what an existing
		// one has to draw with counts whatever its rectangle.
		drawn := func(d *onepdf.Dict) bool { return d.Has("AP") || d.Has("MK") }
		nothing := st.signatureShowsNothing(newD)
		if _, ok := st.b.doc.Resolve(value).(*onepdf.Dict); gainedV && !ok {
			st.unchecked(num, cat, "field "+name+" was given a value of another type")
		}
		switch {
		case gainedV && nothing && !(redrawn(oldD, newD) && drawn(oldD)):
			st.add(num, cat, true, desc)
		case gainedV && st.dts[num] && !nothing:
			st.unchecked(num, cat, "a visible document time-stamp")
		case gainedV && st.trustedSignature(value) && st.selfContained(newD):
			st.add(num, cat, true, desc)
		case !st.inS[num]:
			st.judge(num, cat, true, st.fieldShowsNothing(newD), desc)
		case redrawn(oldD, newD) && (drawn(oldD) || drawn(newD)):
			st.add(num, cat, false, "the appearance of the signature field "+name+" changed without a trusted signature")
		case gainedV:
			st.judge(num, cat, true, nothing, desc)
		default:
			st.add(num, cat, true, desc)
		}
		return
	}
	if !st.inS[num] {
		// A field added since signing has no signed state to fill.
		st.judge(num, cat, true, st.fieldShowsNothing(newD), desc)
		return
	}
	signed, _ := st.signed.doc.Object(num)
	signedD := dictOf(signed)
	if signedD == nil {
		st.unfinished(num, "a signed field cannot be read")
		return
	}
	was, now := st.signed.doc.Resolve(fi.value), st.b.doc.Resolve(value)
	valueChanged := !st.sameEntry(oldD, newD, "V") || !st.sameValue(st.a.doc.Resolve(oldD.Raw("V")), st.b.doc.Resolve(newD.Raw("V")))
	looksNew := redrawn(signedD, newD)
	newAP := !st.sameEntry(signedD, newD, "AP")
	filled := !emptyValue(fi.ft, was)
	// The selected entries of a list are part of its value (ISO 32000-2 12.7.5.4):
	// viewers draw the selection from them.
	reindexed := !st.sameEntry(signedD, newD, "I") || !st.sameEntry(oldD, newD, "I")
	// A value that was filled in when signed stays written as it was.
	respelled := signedD.Has("V") && !st.sameEntry(signedD, newD, "V")
	shown := !fi.box() && !filled && (valueChanged || looksNew || reindexed) && st.showed(num)
	// A check box or radio button is never filled: viewers differ over what a
	// ticked one shows, so neither its value nor its state may change.
	toggled := fi.box() && (valueChanged || !st.sameEntry(signedD, newD, "V") || !st.sameValue(was, now) ||
		!st.sameEntry(oldD, newD, "AS") || !st.sameEntry(signedD, newD, "AS"))
	switch {
	case fi.ff&fieldReadOnly != 0 && (valueChanged || reindexed || redrawn(oldD, newD)):
		st.add(num, cat, false, "the read-only field "+name+" changed")
	case fi.ft == "Btn" && fi.ff&fieldPushButton != 0 && redrawn(oldD, newD):
		st.add(num, cat, false, "the appearance of the push button "+name+" changed")
	// Only text and list fields are filled in.
	case fi.ft == "Btn" && fi.ff&fieldPushButton != 0 && (valueChanged || !st.sameValue(was, now)):
		st.add(num, cat, false, "the value of the push button "+name+" changed")
	case toggled:
		st.unchecked(num, cat, "the value or state of the button "+name+" changed")
	case valueChanged && !st.valueOfType(fi.ft, now):
		st.unchecked(num, cat, "field "+name+" was given a value of another type")
	case filled && (respelled || !st.sameValue(was, now) || looksNew || reindexed):
		st.unchecked(num, cat, "field "+name+", filled in when signed, was changed")
	case shown && (respelled || !st.sameValue(was, now) || looksNew || reindexed):
		st.unchecked(num, cat, "field "+name+", which showed something when signed, was changed")
	case !filled && noValue(now) && looksNew:
		st.unchecked(num, cat, "field "+name+" looks different and is still empty")
	case reindexed && !valueChanged:
		st.unchecked(num, cat, "the selection of field "+name+" changed without its value")
	case newAP && fi.box():
		st.unchecked(num, cat, "the drawing of the button "+name+" was replaced")
	case newAP && !st.fillFits(signedD, newD):
		st.unchecked(num, cat, "field "+name+" was given a drawing that may not stay in its box")
	default:
		st.add(num, cat, true, desc)
	}
}

// pageRule judges a changed page dictionary: only /Annots may differ.
func (st *stepper) pageRule(num int, oldD, newD *onepdf.Dict) {
	for _, k := range st.unionKeys(oldD, newD) {
		if st.sameEntry(oldD, newD, k) {
			continue
		}
		if k == "Annots" {
			st.claim(newD.Raw(k))
			st.listEntry(num, oldD, newD, k, ChangeAnnotation, "the annotation list of a page")
			st.annotsRule(num, st.rawArray(st.a, oldD, k), st.rawArray(st.b, newD, k))
			continue
		}
		cat := ChangeOther
		if k == "Contents" || k == "Resources" {
			cat = ChangePageContent
		}
		st.add(num, cat, false, "the page entry /"+k+" changed")
		st.claimReach(newD.Raw(k))
	}
}

// listEntry judges an entry that should name a list and was changed: what is
// no list is not compared item by item, and a later update could make it one.
func (st *stepper) listEntry(num int, oldD, d *onepdf.Dict, key string, cat ChangeCategory, what string) {
	if oldD != nil && oldD.Has(key) && st.rawArray(st.a, oldD, key) == nil && st.a.doc.Resolve(oldD.Raw(key)) != nil {
		st.add(num, cat, false, what+" was not a list and changed")
	}
	if !d.Has(key) || st.rawArray(st.b, d, key) != nil {
		return
	}
	switch r, ok := d.Raw(key).(onepdf.Ref); {
	case ok && !present(st.b, r.Number):
		st.unchecked(num, cat, what+" is a missing object")
	case st.b.doc.Resolve(d.Raw(key)) != nil:
		st.add(num, cat, false, what+" is not a list")
	}
}

// annotsRule judges an /Annots list: new entries may be appended; anything else is an annotation change.
func (st *stepper) annotsRule(num int, oldA, newA *onepdf.Array) {
	oldL, newL := st.listItems(oldA), st.listItems(newA)
	if !st.prefix(oldA, newA) {
		st.add(num, ChangeAnnotation, st.level == 3, "an annotation was removed, replaced or reordered")
		if st.level == 3 {
			st.rearranged(num, oldA, newA)
		}
		for _, it := range newL {
			st.claimReach(it)
		}
		return
	}
	// Lists read as the budget ran out may be cut short.
	if st.ranOut() {
		return
	}
	st.addedAnnots(num, newL[len(oldL):])
}

// rearranged judges a list that was rewritten: what left it, what came and
// whether things that show were put in another order.
func (st *stepper) rearranged(num int, oldA, newA *onepdf.Array) {
	oldL, newL := st.listItems(oldA), st.listItems(newA)
	at := map[onepdf.Ref]int{}
	for i, it := range newL {
		if r, ok := it.(onepdf.Ref); ok {
			at[r] = i
		}
	}
	kept := map[int]bool{} // positions in newL
	last, moved := -1, false
	for i, it := range oldL {
		if !st.spend(1) {
			return
		}
		r, ok := it.(onepdf.Ref)
		j, found := at[r]
		if !ok {
			// An annotation written in place stays only where it was.
			j, found = i, i < len(newL) && st.equal(it, newL[i])
		}
		d, _ := st.a.doc.Resolve(it).(*onepdf.Dict)
		if !found {
			if !st.showsNothing(d) {
				st.unchecked(num, ChangeAnnotation, "an annotation was taken off the page")
			}
			continue
		}
		if !st.sameItem(oldA, i, newA, j) {
			st.unchecked(num, ChangeAnnotation, "an entry of the annotation list was written differently")
		}
		kept[j] = true
		moved = moved || j < last
		last = j
	}
	if moved {
		st.unchecked(num, ChangeAnnotation, "annotations were put in another order")
	}
	var added []onepdf.Object
	for i, it := range newL {
		if !kept[i] {
			added = append(added, it)
		}
	}
	st.addedAnnots(num, added)
}

// addedAnnots judges the annotations an update put on a page.
func (st *stepper) addedAnnots(num int, added []onepdf.Object) {
	// Popups are judged with their parents, so find the markup annotations first.
	markupNew := map[int]bool{}
	for _, it := range added {
		if r, ok := it.(onepdf.Ref); ok {
			if d, _ := st.b.doc.Resolve(it).(*onepdf.Dict); d != nil {
				if t, _ := d.Name("Subtype"); markupSubtypes[t] {
					markupNew[r.Number] = st.newObj[r.Number]
				}
			}
		}
	}
	for _, it := range added {
		if !st.spend(1) {
			return
		}
		r, isRef := it.(onepdf.Ref)
		d, _ := st.b.doc.Resolve(it).(*onepdf.Dict)
		obj := num
		if isRef {
			obj = r.Number
		}
		if d == nil {
			st.add(obj, ChangeAnnotation, false, "an annotation entry is not a dictionary")
			st.claimReach(it)
			continue
		}
		existing := isRef && !st.newObj[r.Number]
		cat, permitted, desc := ChangeAnnotation, st.level == 3, "an annotation was added"
		t, _ := d.Name("Subtype")
		var confirmed func() bool
		switch {
		case t == "Widget":
			st.touched = true
			fi := st.fieldsB[obj]
			sig := fi.plainSignature()
			if fi.lost() {
				st.unchecked(obj, ChangeFormFieldValue, unfollowedParents)
			}
			value := d.Raw("V")
			if fi == nil {
				ft, _ := d.Name("FT")
				sig = ft == "Sig"
			} else {
				value = fi.value
			}
			cat, permitted, desc = ChangeFormFieldValue, st.permits(sig && st.dts[obj]), "a form widget was added"
			st.bringsValue(obj, cat, d)
			if sig {
				cat = ChangeNewSignature
			}
			confirmed = func() bool {
				if sig && value != nil && !st.dts[obj] {
					return st.signatureShowsNothing(d) || st.trustedSignature(value) && st.selfContained(d)
				}
				if sig && st.dts[obj] {
					return st.signatureShowsNothing(d)
				}
				return st.widgetShowsNothing(d)
			}
		case markupSubtypes[t]:
			permitted, desc = st.level == 3 || st.markupOK, "a text markup annotation was added"
			confirmed = func() bool { return false }
		case t == "Popup":
			parent, _ := d.Raw("Parent").(onepdf.Ref)
			permitted, desc = st.level == 3 || (st.markupOK && markupNew[parent.Number]), "a pop-up was added"
			confirmed = func() bool { return st.showsNothing(d) }
		default:
			confirmed = func() bool { return st.showsNothing(d) }
		}
		if existing {
			// Painted once more, what shows looks different, whoever signed
			// it: a translucent box repeated on itself turns opaque.
			permitted, desc = st.level == 3, "an existing object was appended to the annotations"
			confirmed = func() bool { return st.showsNothing(d) }
		}
		st.judge(obj, cat, permitted, permitted && confirmed() && !st.dangles(d) && st.quietAdded(d), desc)
		st.claimReach(it)
	}
}

// onlyDates reports that an annotation changed at level 3 differs in nothing
// but its dates and its name. Anything else could change what it shows.
func (st *stepper) onlyDates(oldD, newD *onepdf.Dict) bool {
	if oldD == nil || newD == nil {
		return false
	}
	for _, k := range st.unionKeys(oldD, newD) {
		switch k {
		case "M", "NM", "CreationDate":
			continue
		}
		if !st.sameEntry(oldD, newD, k) {
			return false
		}
	}
	return true
}

// quietAdded reports that an added annotation replies to no other and neither
// it nor a field above it that came with it acts on its own.
func (st *stepper) quietAdded(d *onepdf.Dict) bool {
	if d.Has("IRT") || !quiet(d) {
		return false
	}
	for i := 0; i < maxFieldParents; i++ {
		r, ok := d.Raw("Parent").(onepdf.Ref)
		if d = d.Dict("Parent"); !ok || !st.newObj[r.Number] || d == nil {
			break
		}
		if !quiet(d) {
			return false
		}
	}
	return true
}
