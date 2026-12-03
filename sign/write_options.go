package sign

import (
	"crypto"
	"time"

	"recursiveai.org/go/onepdf"
)

// Format selects the profile of a signature.
type Format uint8

// Signature profiles.
const (
	// FormatPAdES is the default: sub-filter ETSI.CAdES.detached with the
	// signing-certificate attribute and no signingTime (ETSI EN 319 142-1 6.3;
	// the time is /M). With a timestamp callback it is PAdES baseline B-T.
	FormatPAdES Format = iota
	// FormatPKCS7 is adbe.pkcs7.detached with a signingTime attribute, for older consumers.
	FormatPKCS7
)

// TimestampRequest is what the time-stamp callback gets (RFC 3161 2.4.1).
type TimestampRequest struct {
	// Hash and Imprint are the digest algorithm and the message imprint to stamp.
	Hash    crypto.Hash
	Imprint []byte
	// Nonce is the random number the answer must echo.
	Nonce []byte
	// DER is the encoded TimeStampReq, certReq set, ready to post to an authority.
	DER []byte
}

// TimestampFunc asks a time-stamp authority for a token. The library never
// reaches a network: the function you supply does. It returns a TimeStampResp
// or the bare token (a ContentInfo). The library checks the status, that the
// token holds a TSTInfo with the imprint sent and the nonce echoed, and
// refuses it otherwise with ReasonTimestampRejected; the authority's own
// signature and trust are for Verify to judge.
type TimestampFunc func(TimestampRequest) ([]byte, error)

// Appearance sets how a visible signature is drawn: a Form XObject with an
// optional frame, an optional image on the left (at most 40 percent of the
// width) and lines of text in Helvetica.
type Appearance struct {
	// Lines are the text lines. Nil gives the default: "Digitally signed by"
	// the signer name, the date, the reason and the location, leaving out what is not set.
	Lines []string
	// FontSize is the size in points; 0 fits the text to the box, up to 10 points.
	FontSize float64
	// NoBorder leaves out the frame, which is drawn by default.
	NoBorder bool
	// Image is an image XObject of the same document (a stream already added with AddObject), or the zero Ref for none.
	Image onepdf.Ref
}

// PlaceholderOption configures AddPlaceholder. Every SignOption is one, and
// WithSubFilter is one that Sign and AddDocumentTimestamp do not take. The
// interface is sealed.
type PlaceholderOption interface{ applyPlaceholder(*signConfig) }

// SignOption configures Sign, AddDocumentTimestamp and AddPlaceholder. Values
// come from the With... constructors; the interface is sealed.
type SignOption interface {
	PlaceholderOption
	applySign(*signConfig)
}

type signOptionFunc func(*signConfig)

func (f signOptionFunc) applySign(c *signConfig)        { f(c) }
func (f signOptionFunc) applyPlaceholder(c *signConfig) { f(c) }

type placeholderOptionFunc func(*signConfig)

func (f placeholderOptionFunc) applyPlaceholder(c *signConfig) { f(c) }

type signConfig struct {
	fieldName   string
	reason      string
	location    string
	contact     string
	signerName  string
	hasTime     bool
	signingTime time.Time
	page        int
	rect        *onepdf.Rect
	format      Format
	subFilter   string
	hash        crypto.Hash
	padding     RSAPadding
	certify     int
	allowBreak  bool
	lock        *FieldLock
	reserve     int
	appearance  *Appearance
	timestamp   TimestampFunc
	clock       func() time.Time
}

func newSignConfig(opts []SignOption) *signConfig {
	c := &signConfig{hash: crypto.SHA256, clock: time.Now}
	for _, o := range opts {
		if o != nil {
			o.applySign(c)
		}
	}
	return c
}

func newPlaceholderConfig(opts []PlaceholderOption) *signConfig {
	c := &signConfig{hash: crypto.SHA256, clock: time.Now}
	for _, o := range opts {
		if o != nil {
			o.applyPlaceholder(c)
		}
	}
	return c
}

// WithFieldName names the signature field: an existing unsigned signature
// field, or the name of a new one. The default is the first free
// "Signature1", "Signature2", ... ("Timestamp1", ... for a document time-stamp).
func WithFieldName(name string) SignOption {
	return signOptionFunc(func(c *signConfig) { c.fieldName = name })
}

// WithReason sets /Reason.
func WithReason(s string) SignOption { return signOptionFunc(func(c *signConfig) { c.reason = s }) }

// WithLocation sets /Location.
func WithLocation(s string) SignOption { return signOptionFunc(func(c *signConfig) { c.location = s }) }

// WithContactInfo sets /ContactInfo.
func WithContactInfo(s string) SignOption {
	return signOptionFunc(func(c *signConfig) { c.contact = s })
}

// WithSignerName sets /Name. The default is the signer certificate's common name.
func WithSignerName(s string) SignOption {
	return signOptionFunc(func(c *signConfig) { c.signerName = s })
}

// WithSigningTime sets /M and, for FormatPKCS7, the signingTime attribute.
// The default is time.Now(), or the clock given with WithClock: the only thing
// in a signature that is not a function of the input. Pass a time (or a clock)
// for reproducible output.
func WithSigningTime(t time.Time) SignOption {
	return signOptionFunc(func(c *signConfig) { c.signingTime, c.hasTime = t, true })
}

// WithPage chooses the page (zero-based) that gets the widget of a new field; the default is the first.
// An index outside the document is onepdf.ErrArgument.
func WithPage(index int) SignOption { return signOptionFunc(func(c *signConfig) { c.page = index }) }

// WithRect makes the signature visible in r, in default user space of the page. Without it a new
// field is invisible; an existing field keeps its own rectangle.
func WithRect(r onepdf.Rect) SignOption { return signOptionFunc(func(c *signConfig) { c.rect = &r }) }

// WithFormat selects the profile; the default is FormatPAdES.
func WithFormat(f Format) SignOption { return signOptionFunc(func(c *signConfig) { c.format = f }) }

// WithSubFilter sets /SubFilter for AddPlaceholder, where the CMS is built
// elsewhere and may be any name. A name starting with "ETSI." also declares
// the ESIC extension on a first signature of a file older than PDF 2.0.
// Sign and AddDocumentTimestamp do not take it: for them the format decides
// (see WithFormat), and the compiler refuses the option there.
func WithSubFilter(name string) PlaceholderOption {
	return placeholderOptionFunc(func(c *signConfig) { c.subFilter = name })
}

// WithHash selects the digest: crypto.SHA256 (the default), SHA384 or SHA512.
// Any other hash is refused with ReasonUnsupportedAlgorithm.
func WithHash(h crypto.Hash) SignOption { return signOptionFunc(func(c *signConfig) { c.hash = h }) }

// WithRSAPSS signs RSA keys with RSASSA-PSS instead of PKCS#1 v1.5; ECDSA is unaffected.
func WithRSAPSS() SignOption { return signOptionFunc(func(c *signConfig) { c.padding = PaddingPSS }) }

// WithCertification makes the signature a certification (DocMDP) at level 1 (no changes allowed),
// 2 (form filling and signing) or 3 (also annotations). Only the first signature of a document may
// certify; otherwise Sign returns ReasonCertificationNotFirst.
func WithCertification(level int) SignOption {
	return signOptionFunc(func(c *signConfig) { c.certify = level })
}

// WithAllowBreakingCertification lets a signature be added to a document certified at level 1.
// Viewers will report the certification as broken. Without it Sign and AddPlaceholder refuse with
// ReasonCertificationForbidsChanges. A document time-stamp is allowed at every level.
func WithAllowBreakingCertification() SignOption {
	return signOptionFunc(func(c *signConfig) { c.allowBreak = true })
}

// WithFieldLock writes a /Lock dictionary on the signature field: the fields the signature locks.
func WithFieldLock(l FieldLock) SignOption {
	return signOptionFunc(func(c *signConfig) { c.lock = &l })
}

// WithContentsReserve sets the bytes of CMS reserved for the signature value. The default estimates
// them from the certificates and key size, plus room for a time-stamp token (a document time-stamp
// reserves 12 KiB). A value that is too small is ReasonContentsTooSmall with the size needed.
// The limits are 64 bytes to 4 MiB.
func WithContentsReserve(n int) SignOption {
	return signOptionFunc(func(c *signConfig) { c.reserve = n })
}

// WithAppearance sets how a visible signature is drawn.
func WithAppearance(a Appearance) SignOption {
	return signOptionFunc(func(c *signConfig) { c.appearance = &a })
}

// WithTimestamp asks f for a signature time-stamp token and embeds it as the unsigned
// signatureTimeStampToken attribute (PAdES B-T).
func WithTimestamp(f TimestampFunc) SignOption {
	return signOptionFunc(func(c *signConfig) { c.timestamp = f })
}

// Result describes a signature that was written.
type Result struct {
	// FieldName is the name of the signature field.
	FieldName string
	// ContentsCapacity is the bytes of CMS the signature reserved; ContentsUsed is what the CMS took.
	ContentsCapacity int
	ContentsUsed     int
	// SignedLength is the length of the file the signature covers: the whole output.
	SignedLength int64
	// HasTimestamp reports whether a time-stamp token was embedded.
	HasTimestamp bool
}
