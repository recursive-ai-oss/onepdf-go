package sign

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"fmt"
	"io"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
)

// Sign adds a signature to doc and writes the whole file, the original bytes followed by an incremental
// update (ISO 32000-2 7.5.6), to w. The document must be opened with onepdf.WithEditing; edits made through
// it before the call, a filled field say, are part of the signed update.
//
// The profile is PAdES baseline (sub-filter ETSI.CAdES.detached) unless WithFormat says otherwise; with
// WithTimestamp the signature carries a time-stamp token (B-T). The field is the unsigned signature field
// named by WithFieldName, or a new one, invisible unless WithRect gives a rectangle.
//
// The signing time (/M) is the current time unless WithSigningTime or WithClock is given; pass one of them for
// output that is the same on every run.
//
// Nothing is written to w unless the whole signature succeeded: the update is built in memory, about the
// size of the file. After a call, whether it succeeded or not, doc holds the pending signature objects:
// open the output again to sign a second time. A second call on the same document is refused with
// ReasonDocumentUsed.
//
// Failures are *SigningError (errors.Is(err, ErrSigning)) for refusals the signer can act on, and
// onepdf.ErrArgument, onepdf.ErrNotEditable or the document's own errors otherwise.
func Sign(doc *onepdf.Document, w io.Writer, cred *Credential, opts ...SignOption) (*Result, error) {
	return SignContext(context.Background(), doc, w, cred, opts...)
}

// SignContext is Sign with cancellation, checked while the update is built.
func SignContext(ctx context.Context, doc *onepdf.Document, w io.Writer, cred *Credential, opts ...SignOption) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cred == nil {
		return nil, argument("nil credential")
	}
	if w == nil {
		return nil, argument("nil writer")
	}
	cfg := newSignConfig(opts)
	u, err := buildUpdate(ctx, doc, kindApproval, cfg, cred)
	if err != nil {
		return nil, err
	}
	cmsDER, hasTS, err := signCMS(u, cred, cfg)
	if err != nil {
		return nil, err
	}
	if err := u.fill(cmsDER); err != nil {
		return nil, err
	}
	if _, err := w.Write(u.buf); err != nil {
		return nil, err
	}
	return &Result{FieldName: u.field, ContentsCapacity: u.reserve, ContentsUsed: len(cmsDER), SignedLength: int64(len(u.buf)), HasTimestamp: hasTS}, nil
}

// signCMS builds the detached CMS over the update's digest.
func signCMS(u *update, cred *Credential, cfg *signConfig) (cmsDER []byte, stamped bool, err error) {
	attrs := cms.SignedAttributes{Digest: u.digest}
	if cfg.format == FormatPKCS7 {
		t := cfg.signingTime
		if !cfg.hasTime {
			t = cfg.clock()
		}
		attrs.SigningTime = t.UTC().Truncate(time.Second)
	} else {
		attrs.SigningCert = cred.cert
	}
	set := attrs.Build()
	hh := cms.NewHash(u.hash)
	hh.Write(set.DER)
	sig, err := cred.sign(hh.Sum(nil), u.hash, cfg.padding)
	if err != nil {
		return nil, false, err
	}
	a := cms.Assembly{
		Signer: cred.cert, Chain: cred.chain, Hash: u.hash,
		SigAlg: cms.SignatureAlgorithm(sigKindOf(cred, cfg), u.hash),
		Attrs:  set, Signature: sig,
	}
	if cfg.timestamp != nil {
		// The imprint is the digest of the signature value (RFC 3161 and ETSI EN 319 122-1 5.3).
		value := sig
		th := cms.NewHash(u.hash)
		th.Write(value)
		token, err := requestToken(cfg.timestamp, u.hash, th.Sum(nil))
		if err != nil {
			return nil, false, err
		}
		a.Unsigned = [][]byte{cms.TimestampAttribute(token)}
		stamped = true
	}
	return a.Assemble(), stamped, nil
}

func sigKindOf(cred *Credential, cfg *signConfig) cms.SignatureKind {
	switch {
	case cred.kind == KeyECDSA:
		return cms.KindECDSA
	case cfg.padding == PaddingPSS:
		return cms.KindPSS
	}
	return cms.KindRSA
}

// requestToken asks f for a token over imprint and checks the answer.
func requestToken(f TimestampFunc, h crypto.Hash, imprint []byte) ([]byte, error) {
	nonce := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	nonce[0] &= 0x7f
	if nonce[0] == 0 {
		nonce[0] = 1
	}
	req := TimestampRequest{Hash: h, Imprint: imprint, Nonce: nonce, DER: cms.NewTimestampRequest(h, imprint, nonce)}
	ans, err := f(req)
	if err != nil {
		return nil, &SigningError{Reason: ReasonTimestampRejected, Message: "the time-stamp callback failed", Err: err}
	}
	token, err := cms.ParseTimestampAnswer(ans)
	if err != nil {
		return nil, &SigningError{Reason: ReasonTimestampRejected, Message: "the time-stamp answer is not a granted token", Err: err}
	}
	if err := checkToken(token, h, imprint, nonce); err != nil {
		return nil, &SigningError{Reason: ReasonTimestampRejected, Message: "the time-stamp token does not answer the request", Err: err}
	}
	return token, nil
}

func checkToken(token []byte, h crypto.Hash, imprint, nonce []byte) error {
	sd, err := cms.Parse(token)
	if err != nil {
		return err
	}
	if sd.ContentType != cms.OIDTSTInfo || !sd.HasContent {
		return fmt.Errorf("the token does not hold a TSTInfo")
	}
	t, err := cms.ParseTSTInfo(sd.Content)
	if err != nil {
		return err
	}
	oid, _ := cms.HashOID(h)
	if t.ImprintAlg != oid || !bytes.Equal(t.Imprint, imprint) {
		return fmt.Errorf("the token's imprint is not the one sent")
	}
	if !t.HasNonce || !bytes.Equal(t.Nonce.Bytes(), trimLeadingZeros(nonce)) {
		return fmt.Errorf("the token does not echo the nonce")
	}
	return nil
}

func trimLeadingZeros(b []byte) []byte {
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	return b
}

// AddDocumentTimestamp adds a document time-stamp (ISO 32000-2 12.8.5, sub-filter ETSI.RFC3161) to doc and
// writes the file to w. tsa is asked for a token over the digest of the whole file before the stamp. Field
// names default to "Timestamp1", "Timestamp2" and so on; the widget is invisible. A document time-stamp is
// allowed at every certification level. The notes on Sign about the document and w apply. The hash is
// chosen with WithHash, the page with WithPage and the space with WithContentsReserve (default 12 KiB).
func AddDocumentTimestamp(doc *onepdf.Document, w io.Writer, tsa TimestampFunc, opts ...SignOption) (*Result, error) {
	return AddDocumentTimestampContext(context.Background(), doc, w, tsa, opts...)
}

// AddDocumentTimestampContext is AddDocumentTimestamp with cancellation.
func AddDocumentTimestampContext(ctx context.Context, doc *onepdf.Document, w io.Writer, tsa TimestampFunc, opts ...SignOption) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if tsa == nil {
		return nil, argument("nil time-stamp function")
	}
	if w == nil {
		return nil, argument("nil writer")
	}
	cfg := newSignConfig(opts)
	u, err := buildUpdate(ctx, doc, kindStamp, cfg, nil)
	if err != nil {
		return nil, err
	}
	token, err := requestToken(tsa, u.hash, u.digest)
	if err != nil {
		return nil, err
	}
	if err := u.fill(token); err != nil {
		return nil, err
	}
	if _, err := w.Write(u.buf); err != nil {
		return nil, err
	}
	return &Result{FieldName: u.field, ContentsCapacity: u.reserve, ContentsUsed: len(token), SignedLength: int64(len(u.buf)), HasTimestamp: true}, nil
}
