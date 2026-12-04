package sign

import (
	"bytes"
	"context"
	"crypto"
	"crypto/x509"
	"fmt"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
)

const (
	minReserve        = 64
	maxReserve        = 4 << 20
	defaultDTSReserve = 12 << 10
	tsReserve         = 8 << 10
	// byteRangeFill are the numbers written into /ByteRange before the offsets are known: ten digits each,
	// so the real values can be patched in without moving a byte.
	byteRangeFill = "[0 1000000001 1000000002 1000000003]"
)

type sigKind int

const (
	kindApproval sigKind = iota
	kindStamp
)

// update is a signing update built and saved into memory, with its signature hole still empty.
type update struct {
	buf       []byte
	holeStart int64 // offset of the '<' of /Contents
	holeEnd   int64 // offset after the '>'
	reserve   int
	field     string
	hash      crypto.Hash
	digest    []byte
	subFilter string
}

func argument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", onepdf.ErrArgument, fmt.Sprintf(format, args...))
}

// pdfDate formats t as a PDF date in UTC (ISO 32000-2 7.9.4).
func pdfDate(t time.Time) string { return "D:" + t.UTC().Format("20060102150405") + "Z" }

func nameOf(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	if cn := cert.Subject.CommonName; cn != "" {
		return cn
	}
	return cert.Subject.String()
}

// buildUpdate edits doc to hold the signature, saves the update into memory and finds the hole.
// cred is nil for a time-stamp or a bare placeholder.
func buildUpdate(ctx context.Context, doc *onepdf.Document, kind sigKind, cfg *signConfig, cred *Credential) (*update, error) {
	var cert *x509.Certificate
	if cred != nil {
		cert = cred.cert
	}
	if doc == nil {
		return nil, argument("nil document")
	}
	if !doc.Editable() {
		return nil, fmt.Errorf("%w: signing needs a document opened with WithEditing", onepdf.ErrNotEditable)
	}
	if !supportedHash(cfg.hash) {
		return nil, refuse(ReasonUnsupportedAlgorithm, "digest %v cannot be written (SHA-256, SHA-384 and SHA-512 can)", cfg.hash)
	}
	if isUsed(doc) {
		return nil, refuse(ReasonDocumentUsed, "the document already took part in a signing call; reopen the output to sign again")
	}
	if cfg.reserve != 0 && (cfg.reserve < minReserve || cfg.reserve > maxReserve) {
		return nil, argument("the contents reserve must be %d to %d bytes", minReserve, maxReserve)
	}
	if cfg.certify < 0 || cfg.certify > 3 || (cfg.certify != 0 && kind == kindStamp) {
		return nil, argument("the certification level must be 1, 2 or 3 and applies to signatures only")
	}
	if l := cfg.lock; l != nil {
		if l.Permission < 0 || l.Permission > 3 {
			return nil, argument("the lock permission must be 1 to 3")
		}
		switch l.Action {
		case LockAll, LockInclude, LockExclude:
		default:
			return nil, argument("unknown lock action %v", l.Action)
		}
	}
	existing := Signatures(doc)
	if kind == kindApproval {
		if cfg.certify != 0 && len(existing) > 0 {
			return nil, refuse(ReasonCertificationNotFirst, "only the first signature of a document may certify it")
		}
		if !cfg.allowBreak {
			for _, s := range existing {
				if lv, ok := s.CertificationLevel(); ok && lv == 1 {
					return nil, refuse(ReasonCertificationForbidsChanges, "the document is certified with permission level 1; no signature may be added")
				}
			}
		}
	}

	// The field: an existing unsigned signature field, or a new one on a page.
	form := doc.Form()
	name := cfg.fieldName
	if name == "" {
		prefix := "Signature"
		if kind == kindStamp {
			prefix = "Timestamp"
		}
		for i := 1; ; i++ {
			name = prefix + strconv.Itoa(i)
			if form == nil || form.Find(name) == nil {
				break
			}
		}
	}
	var old *onepdf.Field
	if form != nil {
		old = form.Find(name)
	}
	var page *onepdf.Page
	if old != nil {
		if old.Kind() != onepdf.FieldSignature {
			return nil, refuse(ReasonBadField, "field %q is not a signature field", name)
		}
		if old.RawValue() != nil {
			return nil, refuse(ReasonBadField, "signature field %q is already signed", name)
		}
	} else {
		if doc.PageCount() == 0 {
			return nil, refuse(ReasonNoPage, "a new signature field needs a page and the document has none")
		}
		if cfg.page < 0 || cfg.page >= doc.PageCount() {
			return nil, argument("page index %d is outside the document's %d pages", cfg.page, doc.PageCount())
		}
		var err error
		if page, err = doc.Page(cfg.page); err != nil {
			return nil, err
		}
	}
	var rect onepdf.Rect
	visible := false
	if cfg.rect != nil {
		rect = onepdf.NewRect(cfg.rect.X0, cfg.rect.Y0, cfg.rect.X1, cfg.rect.Y1)
		if bad(rect.X0) || bad(rect.Y0) || bad(rect.X1) || bad(rect.Y1) {
			return nil, argument("the signature rectangle is not finite")
		}
		visible = rect.X1 > rect.X0 && rect.Y1 > rect.Y0
	}
	var img *imageInfo
	if cfg.appearance != nil && !cfg.appearance.Image.IsZero() {
		var err error
		if img, err = lookupImage(doc, cfg.appearance.Image); err != nil {
			return nil, err
		}
	}
	reserve := cfg.reserve
	if reserve == 0 {
		reserve = defaultReserve(kind, cred, cfg)
	}

	// From here the document is edited: it is spent whatever happens next.
	markUsed(doc)

	subFilter := signSubFilter(kind, cfg)
	when := cfg.signingTime
	if !cfg.hasTime {
		when = cfg.clock()
	}
	when = when.UTC().Truncate(time.Second)

	signer := cfg.signerName
	if signer == "" {
		signer = nameOf(cert)
	}
	sig := onepdf.NewDict()
	if kind == kindStamp {
		sig.Set("Type", onepdf.Name("DocTimeStamp"))
	} else {
		sig.Set("Type", onepdf.Name("Sig"))
	}
	sig.Set("Filter", onepdf.Name("Adobe.PPKLite"))
	sig.Set("SubFilter", onepdf.Name(subFilter))
	br := onepdf.NewArray(onepdf.Int(0), onepdf.Int(1000000001), onepdf.Int(1000000002), onepdf.Int(1000000003))
	sig.Set("ByteRange", br)
	sig.Set("Contents", onepdf.String(make([]byte, reserve)))
	if kind == kindApproval {
		sig.Set("M", onepdf.String(pdfDate(when)))
		if signer != "" {
			sig.Set("Name", onepdf.TextString(signer))
		}
		if cfg.reason != "" {
			sig.Set("Reason", onepdf.TextString(cfg.reason))
		}
		if cfg.location != "" {
			sig.Set("Location", onepdf.TextString(cfg.location))
		}
		if cfg.contact != "" {
			sig.Set("ContactInfo", onepdf.TextString(cfg.contact))
		}
		if cfg.certify != 0 {
			tp := onepdf.NewDict()
			tp.Set("Type", onepdf.Name("TransformParams"))
			tp.Set("P", onepdf.Int(cfg.certify))
			tp.Set("V", onepdf.Name("1.2"))
			ref := onepdf.NewDict()
			ref.Set("Type", onepdf.Name("SigRef"))
			ref.Set("TransformMethod", onepdf.Name("DocMDP"))
			ref.Set("TransformParams", tp)
			sig.Set("Reference", onepdf.NewArray(ref))
		}
	}
	sigRef, err := doc.AddObject(sig)
	if err != nil {
		return nil, err
	}

	var lock *onepdf.Dict
	if cfg.lock != nil && kind == kindApproval {
		lock = lockDict(cfg.lock)
	}

	var widget *onepdf.Dict
	if old != nil {
		widget = old.Dict()
		if len(old.Widgets()) > 0 {
			widget = old.Widgets()[0]
		}
		if err := old.Dict().Set("V", sigRef); err != nil {
			return nil, err
		}
		if lock != nil {
			if err := old.Dict().Set("Lock", lock); err != nil {
				return nil, err
			}
		}
		if cfg.rect != nil {
			if err := widget.Set("Rect", rectArray(rect)); err != nil {
				return nil, err
			}
		}
		if page == nil {
			// The widget already sits on a page; a rectangle given for it is the caller's to place.
			visible = visible || widgetVisible(widget)
		}
	} else {
		fd := onepdf.NewDict()
		fd.Set("Type", onepdf.Name("Annot"))
		fd.Set("Subtype", onepdf.Name("Widget"))
		fd.Set("FT", onepdf.Name("Sig"))
		fd.Set("T", onepdf.TextString(name))
		fd.Set("F", onepdf.Int(132))
		if visible {
			fd.Set("Rect", rectArray(rect))
		} else {
			fd.Set("Rect", rectArray(onepdf.Rect{}))
		}
		fd.Set("P", page.Ref())
		fd.Set("V", sigRef)
		if lock != nil {
			fd.Set("Lock", lock)
		}
		fref, err := doc.AddObject(fd)
		if err != nil {
			return nil, err
		}
		widget, err = asDict(doc, fref)
		if err != nil {
			return nil, err
		}
		if err := appendTo(page.Dict(), "Annots", fref); err != nil {
			return nil, err
		}
		if err := addToForm(doc, fref); err != nil {
			return nil, err
		}
	}

	// The appearance of a visible signature (an existing one is kept unless Appearance is given).
	if visible && kind == kindApproval {
		w := rectOf(widget)
		hasAP := widget.Dict("AP") != nil && widget.Dict("AP").Get("N") != nil
		if cfg.appearance != nil || !hasAP {
			ap := cfg.appearance
			if ap == nil {
				ap = &Appearance{}
			}
			if err := writeAppearance(doc, widget, w, ap, img, signer, cfg, when); err != nil {
				return nil, err
			}
		}
	}

	cat := doc.Catalog()
	if cat == nil {
		return nil, fmt.Errorf("%w: the document has no catalog", onepdf.ErrFormat)
	}
	if err := setSigFlags(doc); err != nil {
		return nil, err
	}
	if cfg.certify != 0 {
		perms := cat.Dict("Perms")
		if perms == nil {
			perms = onepdf.NewDict()
			if err := cat.Set("Perms", perms); err != nil {
				return nil, err
			}
			perms = cat.Dict("Perms")
		}
		if err := perms.Set("DocMDP", sigRef); err != nil {
			return nil, err
		}
	}
	if len(existing) == 0 && strings.HasPrefix(subFilter, "ETSI.") && versionBelow2(doc.Version().String()) {
		if err := declareESIC(cat, kind); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	// The update is written after a copy of the whole original file; sizing the buffer once avoids
	// growing it by doubling through every power of two on the way up.
	if sz, ok := doc.Source().(interface{ Size() int64 }); ok {
		if n := sz.Size(); n > 0 && n < 1<<30 {
			buf.Grow(int(n) + reserve*2 + 16<<10)
		}
	}
	if err := doc.SaveIncrementalContext(ctx, &buf); err != nil {
		return nil, err
	}
	return locateHole(doc, buf.Bytes(), reserve, name, cfg.hash, subFilter)
}

func bad(f float64) bool { return f != f || f > 1e12 || f < -1e12 }

func signSubFilter(kind sigKind, cfg *signConfig) string {
	if kind == kindStamp {
		return "ETSI.RFC3161"
	}
	if cfg.subFilter != "" {
		return cfg.subFilter
	}
	if cfg.format == FormatPKCS7 {
		return "adbe.pkcs7.detached"
	}
	return "ETSI.CAdES.detached"
}

// defaultReserve estimates the CMS size: the certificates, the signature value and the fixed attributes,
// plus room for a time-stamp token when one will be embedded.
func defaultReserve(kind sigKind, cred *Credential, cfg *signConfig) int {
	if kind == kindStamp {
		return defaultDTSReserve
	}
	n := 2048
	if cred != nil {
		n += len(cred.cert.Raw) + cred.keySize()
		for _, c := range cred.chain {
			n += len(c.Raw)
		}
	}
	if cfg.timestamp != nil {
		n += tsReserve
	}
	return n
}

func versionBelow2(v string) bool {
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	return err == nil && n < 2
}

func lockDict(l *FieldLock) *onepdf.Dict {
	d := onepdf.NewDict()
	d.Set("Type", onepdf.Name("SigFieldLock"))
	switch l.Action {
	case LockInclude:
		d.Set("Action", onepdf.Name("Include"))
	case LockExclude:
		d.Set("Action", onepdf.Name("Exclude"))
	default:
		d.Set("Action", onepdf.Name("All"))
	}
	if l.Action == LockInclude || l.Action == LockExclude {
		a := onepdf.NewArray()
		for _, f := range l.Fields {
			a.Append(onepdf.TextString(f))
		}
		d.Set("Fields", a)
	}
	if l.Permission > 0 {
		d.Set("P", onepdf.Int(l.Permission))
	}
	return d
}

func rectArray(r onepdf.Rect) *onepdf.Array {
	return onepdf.NewArray(onepdf.Real(r.X0), onepdf.Real(r.Y0), onepdf.Real(r.X1), onepdf.Real(r.Y1))
}

func rectOf(d *onepdf.Dict) onepdf.Rect {
	a := d.Array("Rect")
	if a == nil || a.Len() < 4 {
		return onepdf.Rect{}
	}
	return onepdf.NewRect(a.Real(0, 0), a.Real(1, 0), a.Real(2, 0), a.Real(3, 0))
}

func widgetVisible(d *onepdf.Dict) bool {
	r := rectOf(d)
	return r.X1 > r.X0 && r.Y1 > r.Y0
}

func asDict(doc *onepdf.Document, r onepdf.Ref) (*onepdf.Dict, error) {
	o, err := doc.Object(r.Number)
	if err != nil {
		return nil, err
	}
	switch v := o.(type) {
	case *onepdf.Dict:
		return v, nil
	case *onepdf.Stream:
		return v.Dict(), nil
	}
	return nil, fmt.Errorf("%w: object %d is not a dictionary", onepdf.ErrFormat, r.Number)
}

// appendTo appends v to the array under key of d, creating the array when it is absent.
func appendTo(d *onepdf.Dict, key string, v onepdf.Object) error {
	if a := d.Array(key); a != nil {
		return a.Append(v)
	}
	return d.Set(key, onepdf.NewArray(v))
}

// addToForm puts the field in the AcroForm, creating the form when the catalog has none.
func addToForm(doc *onepdf.Document, field onepdf.Ref) error {
	cat := doc.Catalog()
	af := cat.Dict("AcroForm")
	if af == nil {
		af = onepdf.NewDict()
		af.Set("Fields", onepdf.NewArray(field))
		return cat.Set("AcroForm", af)
	}
	return appendTo(af, "Fields", field)
}

// setSigFlags sets SignaturesExist and AppendOnly in /SigFlags (ISO 32000-2 12.7.3.1, Table 225).
func setSigFlags(doc *onepdf.Document) error {
	af := doc.Catalog().Dict("AcroForm")
	if af == nil {
		return nil
	}
	if f := af.IntOr("SigFlags", 0); f&3 != 3 {
		return af.Set("SigFlags", onepdf.Int(f|3))
	}
	return nil
}

// declareESIC adds the ETSI extension to a file older than PDF 2.0 (ETSI EN 319 142-1 5.6): level 2 for
// signatures, level 1 for a document time-stamp.
func declareESIC(cat *onepdf.Dict, kind sigKind) error {
	ext := cat.Dict("Extensions")
	if ext == nil {
		ext = onepdf.NewDict()
		if err := cat.Set("Extensions", ext); err != nil {
			return err
		}
		ext = cat.Dict("Extensions")
	}
	if ext.Has("ESIC") {
		return nil
	}
	d := onepdf.NewDict()
	d.Set("BaseVersion", onepdf.Name("1.7"))
	level := 2
	if kind == kindStamp {
		level = 1
	}
	d.Set("ExtensionLevel", onepdf.Int(level))
	return ext.Set("ESIC", d)
}

// locateHole finds the /ByteRange and /Contents placeholders in the update, patches the byte range and
// digests everything outside the hole.
func locateHole(doc *onepdf.Document, buf []byte, reserve int, field string, h crypto.Hash, subFilter string) (*update, error) {
	from := int(sourceSize(doc))
	if from > len(buf) {
		return nil, fmt.Errorf("%w: the saved update is shorter than the file", onepdf.ErrFormat)
	}
	tail := buf[from:]
	pattern := make([]byte, 0, 2*reserve+2)
	pattern = append(pattern, '<')
	pattern = append(pattern, bytes.Repeat([]byte{'0'}, 2*reserve)...)
	pattern = append(pattern, '>')
	at := bytes.Index(tail, pattern)
	brAt := bytes.Index(tail, []byte(byteRangeFill))
	if at < 0 || brAt < 0 || bytes.LastIndex(tail, pattern) != at || bytes.LastIndex(tail, []byte(byteRangeFill)) != brAt {
		return nil, fmt.Errorf("%w: the signature placeholders were not found in the saved update", onepdf.ErrFormat)
	}
	hs := int64(from + at)
	he := hs + int64(len(pattern))
	rng := fmt.Sprintf("[0 %-10d %-10d %-10d]", hs, he, int64(len(buf))-he)
	if len(rng) != len(byteRangeFill) {
		return nil, &onepdf.LimitError{Limit: "signed file size", Max: 9999999999}
	}
	copy(buf[from+brAt:], rng)
	hh := cms.NewHash(h)
	hh.Write(buf[:hs])
	hh.Write(buf[he:])
	return &update{buf: buf, holeStart: hs, holeEnd: he, reserve: reserve, field: field, hash: h, digest: hh.Sum(nil), subFilter: subFilter}, nil
}

// fill writes cmsDER as upper-case hex at the start of the hole.
func (u *update) fill(cmsDER []byte) error {
	if len(cmsDER) > u.reserve {
		return &SigningError{Reason: ReasonContentsTooSmall, RequiredBytes: len(cmsDER), Message: fmt.Sprintf("the signature needs %d bytes and %d are reserved", len(cmsDER), u.reserve)}
	}
	const hexDigits = "0123456789ABCDEF"
	at := u.holeStart + 1
	for i, b := range cmsDER {
		u.buf[at+int64(2*i)] = hexDigits[b>>4]
		u.buf[at+int64(2*i)+1] = hexDigits[b&15]
	}
	return nil
}
