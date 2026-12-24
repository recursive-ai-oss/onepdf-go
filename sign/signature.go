package sign

import (
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onepdf"
)

// Kind says what a signature dictionary holds.
type Kind uint8

// Kinds of signature.
const (
	// KindSignature is an ordinary signature (/Type /Sig).
	KindSignature Kind = iota
	// KindDocumentTimestamp is an RFC 3161 document time-stamp (/Type /DocTimeStamp, sub-filter ETSI.RFC3161).
	KindDocumentTimestamp
)

// LockAction is the /Action of a field lock (ISO 32000-2 12.7.5.5, Table 261).
// The zero value is LockAll.
type LockAction uint8

// Lock actions.
const (
	// LockAll locks every field of the form.
	LockAll LockAction = iota
	// LockInclude locks the listed fields.
	LockInclude
	// LockExclude locks every field except the listed ones.
	LockExclude
)

// FieldLock says which form fields a signature locks.
type FieldLock struct {
	// /Fields holds something that is no name that can be compared.
	unread bool
	Action LockAction
	// Fields are the fully qualified field names the action names; empty for LockAll.
	Fields []string
	// Permission is the lock dictionary's /P (1 to 3), or 0 when absent.
	Permission int
}

const maxFieldNodes = 1 << 16 // bound on names read from one lock list

// Signature is one signature (or document time-stamp) found in a document.
// It is read lazily from the dictionary; Verify does the checking.
type Signature struct {
	doc       *onepdf.Document
	field     *onepdf.Dict
	dict      *onepdf.Dict
	fieldName string
	kind      Kind

	// The byte range, as far as it could be read.
	rangeState  ByteRangeStatus // why the range cannot be used, when rangeFailed (missing, malformed)
	rangeFailed bool
	br          []int64 // four numbers when the array was well-formed
	contents    []byte  // the /Contents value as stored
	contentsOK  bool    // contents is a direct string
	geometry    bool    // the ranges lie in the file and do not overlap
	size        int64

	covered int  // index of the revision whose end the range ends at, -1 if none
	later   bool // another revision or non-blank data follows the covered end
	trailer bool // non-blank data follows the last revision
	fileOrd int64

	// What reading it took: bytes, and revisions looked through.
	work int
}

// FieldInfo describes one signature field of the form.
type FieldInfo struct {
	// Name is the fully qualified field name.
	Name string
	// Signed reports whether the field's value is a signature dictionary.
	Signed bool
	// Signature is the signature in the field, or nil.
	Signature *Signature
}

// Signatures returns the signatures in the document in file order: the
// signature fields of the newest catalog's AcroForm whose value is a signature
// dictionary. A document with no form has none. Nothing is verified.
func Signatures(doc *onepdf.Document) []*Signature {
	return walkSignatures(doc, nil)
}

func walkSignatures(doc *onepdf.Document, work func(n int) bool) []*Signature {
	_, sigs := walkFields(doc, work)
	return sigs
}

// Fields returns every signature field (/FT /Sig) of the document's form in
// field-tree order, signed or not.
func Fields(doc *onepdf.Document) []FieldInfo {
	f, _ := walkFields(doc, nil)
	return f
}

// walkFields reads the signature fields from the document's form (the model
// reads the field tree with its own bounds).
// work, if not nil, is asked for each signature read; once it says no, the
// list ends there.
func walkFields(doc *onepdf.Document, work func(n int) bool) ([]FieldInfo, []*Signature) {
	if doc == nil {
		return nil, nil
	}
	form := doc.Form()
	if form == nil {
		return nil, nil
	}
	var outFields []FieldInfo
	var sigs []*Signature
	// Many fields may share one signature dictionary, which is read once.
	read := map[*onepdf.Dict]*Signature{}
	for fl := range form.All() {
		if fl.Kind() != onepdf.FieldSignature {
			continue
		}
		f := FieldInfo{Name: fl.FullName()}
		if v, ok := fl.RawValue().(*onepdf.Dict); ok {
			var s *Signature
			cost := 1
			if first := read[v]; first != nil {
				same := *first
				same.field, same.fieldName = fl.Dict(), fl.FullName()
				s = &same
			} else {
				s = newSignature(doc, fl.Dict(), v, fl.FullName())
				read[v] = s
				cost += s.work >> 6
			}
			f.Signed, f.Signature = true, s
			sigs = append(sigs, s)
			outFields = append(outFields, f)
			if work != nil && !work(cost) {
				break
			}
			continue
		}
		outFields = append(outFields, f)
	}
	sort.SliceStable(sigs, func(i, j int) bool { return sigs[i].fileOrd < sigs[j].fileOrd })
	return outFields, sigs
}

func newSignature(doc *onepdf.Document, field, dict *onepdf.Dict, name string) *Signature {
	s := &Signature{doc: doc, field: field, dict: dict, fieldName: name, covered: -1, fileOrd: 1 << 62}
	if r := dict.Ref(); r.Number != 0 {
		if e, ok := doc.XRef(r.Number); ok && e.Kind == onepdf.EntryInUse {
			s.fileOrd = e.Offset
		}
	}
	s.kind = KindSignature
	if t, _ := dict.Name("Type"); t == "DocTimeStamp" {
		s.kind = KindDocumentTimestamp
	} else if sf, _ := dict.Name("SubFilter"); sf == "ETSI.RFC3161" && t != "Sig" {
		s.kind = KindDocumentTimestamp
	}
	s.size = sourceSize(doc)
	s.readContents()
	s.readRange()
	return s
}

func sourceSize(doc *onepdf.Document) int64 {
	if ss, ok := doc.Source().(interface{ Size() int64 }); ok {
		return ss.Size()
	}
	return 0
}

func (s *Signature) readContents() {
	switch v := s.dict.Raw("Contents").(type) {
	case onepdf.String:
		s.contents = []byte(v)
		s.work += len(v)
		s.contentsOK = true
	}
}

// readRange reads /ByteRange and works out where the range ends in the file's revisions.
func (s *Signature) readRange() {
	s.rangeState, s.rangeFailed = 0, false
	raw := s.dict.Raw("ByteRange")
	switch v := raw.(type) {
	case nil:
		s.rangeState, s.rangeFailed = ByteRangeMissing, true
		return
	case onepdf.Ref:
		// ISO 32000-2 12.8.1 needs the range to be a direct object, as an indirect one can be swapped by an update.
		s.rangeState, s.rangeFailed = ByteRangeMalformed, true
		return
	case *onepdf.Array:
		if v.Len() != 4 {
			s.rangeState, s.rangeFailed = ByteRangeMalformed, true
			return
		}
		br := make([]int64, 4)
		for i := 0; i < 4; i++ {
			n, ok := v.Raw(i).(onepdf.Int)
			if !ok || n < 0 {
				s.rangeState, s.rangeFailed = ByteRangeMalformed, true
				return
			}
			br[i] = int64(n)
		}
		s.br = br
	default:
		s.rangeState, s.rangeFailed = ByteRangeMalformed, true
		return
	}
	br := s.br
	if br[0] != 0 {
		s.rangeState, s.rangeFailed = ByteRangeDoesNotStartAtZero, true
		return
	}
	// Every number is compared with the file size before any sum is formed, so nothing overflows.
	if br[1] > s.size || br[2] > s.size || br[3] > s.size {
		s.rangeState, s.rangeFailed = ByteRangeOutsideFile, true
		return
	}
	if br[2] < br[1]+2 {
		// The gap must hold at least the two brackets of the hex string.
		s.rangeState, s.rangeFailed = ByteRangeOverlapOrGap, true
		return
	}
	if br[2]+br[3] > s.size {
		s.rangeState, s.rangeFailed = ByteRangeOutsideFile, true
		return
	}
	s.geometry = true
	if s.doc.Encrypted() {
		// A signature value is never encrypted (ISO 32000-2 7.6.2), but the reader decrypts every string: take the stored bytes.
		if gap, err := s.read(br[1], int(min(br[2]-br[1], 1<<24))); err == nil {
			if val, ok := parseHexString(gap); ok {
				s.contents, s.contentsOK = val, true
			}
		}
	}
	s.locateRevision()
}

// locateRevision finds the revision the signed bytes end at. The signed range
// must end exactly where a revision ends, possibly followed by white space.
func (s *Signature) locateRevision() {
	end := s.br[2] + s.br[3]
	revs := s.doc.Revisions()
	s.work += 4 * len(revs)
	for i := len(revs) - 1; i >= 0; i-- {
		e := revs[i].EndOffset()
		if e == end || (e < end && s.blank(e, end)) {
			s.covered = i
			break
		}
		if e < end {
			break
		}
	}
	if s.covered < 0 {
		return
	}
	// Data after the covered end that is not white space is later content.
	if s.covered < len(revs)-1 {
		s.later = true
	}
	last := revs[len(revs)-1].EndOffset()
	if end < s.size && !s.blank(maxInt64(end, last), s.size) {
		s.later = true
		s.trailer = true
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// blank reports whether the bytes in [from, to) are all PDF white space.
func (s *Signature) blank(from, to int64) bool {
	if to-from > 1<<16 {
		return false
	}
	b, err := s.read(from, int(to-from))
	if err != nil {
		return false
	}
	for _, c := range b {
		switch c {
		case 0, 9, 10, 12, 13, 32:
		default:
			return false
		}
	}
	return true
}

func (s *Signature) read(off int64, n int) ([]byte, error) {
	r, ok := s.doc.Source().(io.ReaderAt)
	if !ok {
		return nil, errors.New("sign: source cannot be read at an offset")
	}
	s.work += n
	b := make([]byte, n)
	m, err := r.ReadAt(b, off)
	if m == n {
		return b, nil
	}
	if err == nil || err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return nil, err
}

// FieldName returns the fully qualified name of the signature field.
func (s *Signature) FieldName() string { return s.fieldName }

// Kind returns whether this is a signature or a document time-stamp.
func (s *Signature) Kind() Kind { return s.kind }

func (s *Signature) text(key string) (string, bool) {
	v, ok := s.dict.Text(key)
	if !ok {
		return "", false
	}
	return v.Text(), true
}

// Name returns the signer's name as the signature dictionary states it (/Name).
func (s *Signature) Name() (string, bool) { return s.text("Name") }

// Reason returns the stated reason for signing (/Reason).
func (s *Signature) Reason() (string, bool) { return s.text("Reason") }

// Location returns the stated place of signing (/Location).
func (s *Signature) Location() (string, bool) { return s.text("Location") }

// ContactInfo returns the stated contact information (/ContactInfo).
func (s *Signature) ContactInfo() (string, bool) { return s.text("ContactInfo") }

// Filter returns the signature handler's name (/Filter), such as Adobe.PPKLite.
func (s *Signature) Filter() (string, bool) {
	n, ok := s.dict.Name("Filter")
	return string(n), ok
}

// SubFilter returns the encoding of the signature value (/SubFilter), such as ETSI.CAdES.detached.
func (s *Signature) SubFilter() (string, bool) {
	n, ok := s.dict.Name("SubFilter")
	return string(n), ok
}

// SigningTime returns the time the signature dictionary states it was made
// (/M), which is the signer's claim and not verified.
func (s *Signature) SigningTime() (time.Time, bool) {
	v, ok := s.dict.Text("M")
	if !ok {
		return time.Time{}, false
	}
	return parsePDFDate(string(v))
}

// ByteRange returns the four numbers of /ByteRange, or nil when it is absent or malformed.
func (s *Signature) ByteRange() []int64 {
	if s.br == nil {
		return nil
	}
	return append([]int64(nil), s.br...)
}

// Contents returns the raw /Contents value: the CMS in DER followed by the
// zero padding the writer reserved. It is nil when /Contents is not a direct string.
func (s *Signature) Contents() []byte { return append([]byte(nil), s.contents...) }

// CertificationLevel returns the DocMDP permission this signature declares in
// its /Reference array (1 no changes, 2 form fill and signing, 3 also
// annotations), and whether it declares one.
func (s *Signature) CertificationLevel() (int, bool) {
	tps := s.transforms("DocMDP")
	if len(tps) == 0 {
		return 0, false
	}
	p := int(tps[0].IntOr("P", 2))
	if p < 1 || p > 3 {
		p = 2
	}
	return p, true
}

// FieldLock returns the fields this signature locks, from the field's /Lock
// dictionary or a FieldMDP transform in /Reference, or nil.
func (s *Signature) FieldLock() *FieldLock {
	if l := s.field.Dict("Lock"); l != nil {
		return lockFrom(l, true)
	}
	if tps := s.transforms("FieldMDP"); len(tps) > 0 {
		return lockFrom(tps[0], false)
	}
	return nil
}

func lockFrom(d *onepdf.Dict, withP bool) *FieldLock {
	return lockOf(d, withP, func(a *onepdf.Array, i int) (string, bool) {
		v, ok := a.Get(i).(onepdf.String)
		return v.Text(), ok
	})
}

// lockOf is lockFrom with the names read by text.
func lockOf(d *onepdf.Dict, withP bool, text func(*onepdf.Array, int) (string, bool)) *FieldLock {
	l := &FieldLock{Action: LockAll}
	if a, ok := d.Name("Action"); ok {
		switch a {
		case "Include":
			l.Action = LockInclude
		case "Exclude":
			l.Action = LockExclude
		}
	}
	if arr := d.Array("Fields"); arr != nil {
		l.unread = arr.Len() > maxFieldNodes
		for i := 0; i < arr.Len() && i < maxFieldNodes; i++ {
			if t, ok := text(arr, i); ok {
				l.Fields = append(l.Fields, t)
			} else {
				l.unread = true
			}
		}
	} else {
		l.unread = d.Get("Fields") != nil
	}
	if withP {
		if p := int(d.IntOr("P", 0)); p >= 1 && p <= 3 {
			l.Permission = p
		}
	}
	return l
}

// lockCost is what reading the signature's field lock goes through.
func (s *Signature) lockCost() int {
	d := s.field.Dict("Lock")
	if d == nil {
		tps := s.transforms("FieldMDP")
		if len(tps) == 0 {
			return 1
		}
		d = tps[0]
	}
	names := d.Array("Fields")
	cost := 1 + names.Len()>>2
	for i := 0; i < names.Len() && i < maxFieldNodes; i++ {
		if v, ok := names.Get(i).(onepdf.String); ok {
			cost += len(v) >> 6
		}
	}
	return cost
}

// transforms returns the /TransformParams of the signature's reference
// entries with the given /TransformMethod.
func (s *Signature) transforms(method string) []*onepdf.Dict {
	refs := s.dict.Array("Reference")
	if refs == nil {
		return nil
	}
	var out []*onepdf.Dict
	for i := 0; i < refs.Len() && i < 64; i++ {
		r := dictOf(refs.Get(i))
		if r == nil {
			continue
		}
		if m, _ := r.Name("TransformMethod"); string(m) != method {
			continue
		}
		if tp := r.Dict("TransformParams"); tp != nil {
			out = append(out, tp)
		} else {
			out = append(out, onepdf.NewDict())
		}
	}
	return out
}

// CoveredRevision returns the index of the revision (Document.Revision) the
// signed bytes end at, or -1 when the byte range does not end at a revision.
func (s *Signature) CoveredRevision() int { return s.covered }

// HasLaterRevisions reports whether anything follows the signed bytes: a
// later revision, or data after the last one.
func (s *Signature) HasLaterRevisions() bool { return s.later }

// SignedData is a read-only, seekable view of the two byte ranges a signature
// covers, joined. It reads from the document's source on demand and holds no copy.
type SignedData struct {
	src  io.ReaderAt
	off  [2]int64
	len  [2]int64
	size int64
	pos  int64
}

// OpenSignedData returns the bytes the signature's digest covers: the two
// byte ranges joined. It returns false when /ByteRange is missing,
// malformed, does not start at 0, overlaps or reaches past the end of the
// file. It does not say whether the signature verifies.
func (s *Signature) OpenSignedData() (*SignedData, bool) {
	if !s.geometry {
		return nil, false
	}
	src, ok := s.doc.Source().(io.ReaderAt)
	if !ok {
		return nil, false
	}
	return &SignedData{
		src:  src,
		off:  [2]int64{s.br[0], s.br[2]},
		len:  [2]int64{s.br[1], s.br[3]},
		size: s.br[1] + s.br[3],
	}, true
}

// Size returns the number of signed bytes.
func (d *SignedData) Size() int64 { return d.size }

// ReadAt implements io.ReaderAt over the joined ranges.
func (d *SignedData) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("sign: negative offset")
	}
	n := 0
	for n < len(p) && off < d.size {
		i, o := 0, off
		if o >= d.len[0] {
			i, o = 1, o-d.len[0]
		}
		want := int64(len(p) - n)
		if left := d.len[i] - o; want > left {
			want = left
		}
		m, err := d.src.ReadAt(p[n:n+int(want)], d.off[i]+o)
		n += m
		off += int64(m)
		if err != nil && int64(m) < want {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// Read implements io.Reader.
func (d *SignedData) Read(p []byte) (int, error) {
	n, err := d.ReadAt(p, d.pos)
	d.pos += int64(n)
	if n > 0 && err == io.EOF {
		err = nil
	}
	return n, err
}

// Seek implements io.Seeker.
func (d *SignedData) Seek(offset int64, whence int) (int64, error) {
	var base int64
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		base = d.pos
	case io.SeekEnd:
		base = d.size
	default:
		return 0, errors.New("sign: bad whence")
	}
	if base+offset < 0 {
		return 0, errors.New("sign: negative position")
	}
	d.pos = base + offset
	return d.pos, nil
}

// parsePDFDate reads a PDF date string (ISO 32000-2 7.9.4): D:YYYYMMDDHHmmSSOHH'mm'.
func parsePDFDate(s string) (time.Time, bool) {
	s = strings.TrimPrefix(s, "D:")
	num := func(i, n int) (int, bool) {
		if len(s) < i+n {
			return 0, false
		}
		v, err := strconv.Atoi(s[i : i+n])
		return v, err == nil
	}
	y, ok := num(0, 4)
	if !ok {
		return time.Time{}, false
	}
	vals := [5]int{1, 1, 0, 0, 0}
	pos := 4
	for i := range vals {
		v, ok := num(pos, 2)
		if !ok {
			break
		}
		vals[i] = v
		pos += 2
	}
	loc := time.UTC
	if pos < len(s) {
		switch s[pos] {
		case '+', '-':
			sign := 1
			if s[pos] == '-' {
				sign = -1
			}
			hh, _ := num(pos+1, 2)
			mm := 0
			rest := s[pos+3:]
			rest = strings.TrimPrefix(rest, "'")
			if len(rest) >= 2 {
				if v, err := strconv.Atoi(rest[:2]); err == nil {
					mm = v
				}
			}
			loc = time.FixedZone("", sign*(hh*3600+mm*60))
		}
	}
	if vals[0] < 1 || vals[0] > 12 || vals[1] < 1 || vals[1] > 31 || vals[2] > 23 || vals[3] > 59 || vals[4] > 60 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(vals[0]), vals[1], vals[2], vals[3], vals[4], 0, loc).UTC(), true
}

// dictOutsideRange reports whether the signature dictionary (or the field that
// holds it directly) is stored at or after the start of the signature value,
// which a genuine signature never is: the dictionary is part of what is signed.
func (s *Signature) dictOutsideRange() bool {
	num := s.dict.Ref().Number
	if num == 0 {
		num = s.field.Ref().Number
	}
	if num == 0 || len(s.br) != 4 {
		return false
	}
	e, ok := s.doc.XRef(num)
	return ok && e.Kind == onepdf.EntryInUse && e.Offset >= s.br[1]
}
