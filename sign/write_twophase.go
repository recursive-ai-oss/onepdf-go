package sign

import (
	"bytes"
	"context"
	"crypto"
	"fmt"
	"io"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
)

// Placeholder describes the signature hole AddPlaceholder wrote: where the /Contents string is, how many
// bytes of CMS it takes, and the digest of the rest of the file, ready to be signed anywhere. Its methods
// finish the job: Digest hashes a copy of the file the way a remote signer would, and Fill writes the
// finished CMS into the hole.
type Placeholder struct {
	// FieldName is the signature field.
	FieldName string
	// HoleStart is the offset of the "<" that opens the /Contents hex string and HoleEnd the offset after
	// its ">". Between them are 2*ContentsReserve zero digits.
	HoleStart, HoleEnd int64
	// ContentsReserve is the number of bytes of CMS that fit.
	ContentsReserve int
	// SignedLength is the length of the file, which is also the end of the signed range.
	SignedLength int64
	// Hash is the digest algorithm the byte range is meant to be hashed with.
	Hash crypto.Hash
	// ByteRangeDigest is the Hash digest of the file without the hole: the bytes before HoleStart and from
	// HoleEnd on, as AddPlaceholder wrote them. Digest computes the same value from a copy of the file.
	ByteRangeDigest []byte
}

// AddPlaceholder writes doc with a signature field whose /Contents is a hole of reserve bytes of CMS
// (64 B to 4 MiB), for two-phase signing: build the CMS elsewhere over Placeholder.ByteRangeDigest, then
// Placeholder.Fill the hole. The /ByteRange is already correct, so the fill moves no offset. WithSubFilter chooses the
// sub-filter (the default follows WithFormat; WithClock sets the time as for Sign); the certification, lock, name, reason, location,
// contact, rectangle and appearance options apply as in Sign, with WithSignerName as the only name since
// there is no certificate. WithRSAPSS, WithTimestamp and WithContentsReserve are not used: the CMS you
// build decides them. The output is not a valid signature until the hole is filled.
//
// The same refusals as Sign apply, including ReasonCertificationForbidsChanges. The notes on Sign about
// the document and w apply too.
func AddPlaceholder(doc *onepdf.Document, w io.Writer, reserve int, opts ...PlaceholderOption) (*Placeholder, error) {
	return AddPlaceholderContext(context.Background(), doc, w, reserve, opts...)
}

// AddPlaceholderContext is AddPlaceholder with cancellation.
func AddPlaceholderContext(ctx context.Context, doc *onepdf.Document, w io.Writer, reserve int, opts ...PlaceholderOption) (*Placeholder, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if w == nil {
		return nil, argument("nil writer")
	}
	if reserve < minReserve || reserve > maxReserve {
		return nil, argument("the contents reserve must be %d to %d bytes", minReserve, maxReserve)
	}
	cfg := newPlaceholderConfig(opts)
	cfg.reserve = reserve
	u, err := buildUpdate(ctx, doc, kindApproval, cfg, nil)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(u.buf); err != nil {
		return nil, err
	}
	return &Placeholder{
		FieldName: u.field, HoleStart: u.holeStart, HoleEnd: u.holeEnd, ContentsReserve: u.reserve,
		SignedLength: int64(len(u.buf)), Hash: u.hash, ByteRangeDigest: u.digest,
	}, nil
}

// HoleFile is what Placeholder.Fill and FillHole need of the file holding a placeholder: reading, and
// writing in place.
// *os.File satisfies it.
type HoleFile interface {
	io.ReaderAt
	io.WriterAt
}

// Fill writes cmsDER, the DER of the CMS signature (or time-stamp token), into the hole of f and nothing else.
// The file's size is given by size. It is FillHole(f, size, p.HoleStart, p.HoleEnd, cmsDER).
func (p *Placeholder) Fill(f HoleFile, size int64, cmsDER []byte) error {
	return FillHole(f, size, p.HoleStart, p.HoleEnd, cmsDER)
}

// Digest returns the p.Hash digest of the file r (of the given size) without the hole, in the way a
// signer that holds only the file computes it. For the file AddPlaceholder wrote it equals
// p.ByteRangeDigest. It is HoleDigest(r, size, p.HoleStart, p.HoleEnd, p.Hash).
func (p *Placeholder) Digest(r io.ReaderAt, size int64) ([]byte, error) {
	return HoleDigest(r, size, p.HoleStart, p.HoleEnd, p.Hash)
}

// FillHole is Placeholder.Fill for a hole whose offsets you know but whose Placeholder you do not hold,
// as when another process wrote the file. It writes cmsDER as upper-case hex into the hole from holeStart (the "<") to holeEnd (after the ">")
// of the file f, which has the given size, and nothing else; the rest of the hole stays zero digits,
// which readers take as padding after the DER.
//
// It checks before it writes: the offsets must lie in the file and enclose a hex string of zero digits
// (ReasonBadHole: wrong offsets, a file that is not the placeholder's output, or a hole already filled),
// and the CMS must fit (ReasonContentsTooSmall, RequiredBytes the length that did not). A refused Fill
// has written nothing.
func FillHole(f HoleFile, size, holeStart, holeEnd int64, cmsDER []byte) error {
	n := holeEnd - holeStart
	if holeStart < 0 || n < 4 || n%2 != 0 || holeEnd > size || n > 2*maxReserve+2 {
		return refuse(ReasonBadHole, "offsets %d to %d are not a signature hole in a file of %d bytes", holeStart, holeEnd, size)
	}
	hole := make([]byte, n)
	if _, err := f.ReadAt(hole, holeStart); err != nil && !(err == io.EOF && len(hole) > 0) {
		return err
	}
	if hole[0] != '<' || hole[n-1] != '>' || len(bytes.Trim(hole[1:n-1], "0")) != 0 {
		return refuse(ReasonBadHole, "offsets %d to %d do not enclose an empty signature hole", holeStart, holeEnd)
	}
	if 2*len(cmsDER) > int(n-2) {
		return &SigningError{Reason: ReasonContentsTooSmall, RequiredBytes: len(cmsDER), Message: fmt.Sprintf("the signature needs %d bytes and the hole takes %d", len(cmsDER), (n-2)/2)}
	}
	const hexDigits = "0123456789ABCDEF"
	out := make([]byte, 2*len(cmsDER))
	for i, b := range cmsDER {
		out[2*i], out[2*i+1] = hexDigits[b>>4], hexDigits[b&15]
	}
	if len(out) == 0 {
		return nil
	}
	_, err := f.WriteAt(out, holeStart+1)
	return err
}

// HoleDigest is Placeholder.Digest for a hole known only by its offsets: it returns the h digest of the
// file r (of the given size) without the hole from holeStart to holeEnd, the bytes the signature covers. It reads the file once, in pieces, so a large file is never held
// in memory. The offsets are checked against size (ReasonBadHole).
func HoleDigest(r io.ReaderAt, size, holeStart, holeEnd int64, h crypto.Hash) ([]byte, error) {
	if !supportedHash(h) {
		return nil, refuse(ReasonUnsupportedAlgorithm, "digest %v cannot be used", h)
	}
	if holeStart < 0 || holeEnd < holeStart || holeEnd > size {
		return nil, refuse(ReasonBadHole, "offsets %d to %d are outside a file of %d bytes", holeStart, holeEnd, size)
	}
	hh := cms.NewHash(h)
	for _, seg := range [][2]int64{{0, holeStart}, {holeEnd, size}} {
		if _, err := io.Copy(hh, io.NewSectionReader(r, seg[0], seg[1]-seg[0])); err != nil {
			return nil, err
		}
	}
	return hh.Sum(nil), nil
}
