// Package sign lists, verifies and writes the digital signatures in a PDF document.
//
// Signatures (ISO 32000-2 12.8) are found through the document's AcroForm
// signature fields. Signatures lists them without checking anything and Fields
// lists every signature field, signed or not; Verify checks each signature:
//
//   - the byte range covers the file the way the standard says, with the
//     signature value as the only gap;
//   - the digest of the signed bytes is the one the signature commits to;
//   - the CMS signature verifies with the signer certificate's key;
//   - the signer certificate may sign documents (key usage);
//   - the certificate chain leads to a trust anchor you supply, at the
//     validation time;
//   - an RFC 3161 time-stamp, if present, is valid;
//   - revocation, when you give a callback;
//   - later revisions changed nothing the signature's permission level forbids,
//     and added nothing visible that the check cannot confirm.
//
// # Changes after signing
//
// These stay allowed after signing:
//
//   - further signatures that show nothing, or whose signer you trust;
//   - time-stamps that show nothing, and validation data;
//   - the document's information, such as its title and dates;
//   - filling in text and list fields that were empty and showed nothing when
//     the document was signed (ticking a check box or choosing a radio button
//     isn't covered);
//   - additions that show nothing, such as an empty form field without a box.
//
// Each later update is judged, and so is what they add up to: the newest state
// of the file is compared with the signed one. An added field is judged by what
// it shows even if no page lists it.
//
// The signer's own permissions can narrow this further. Anything else that
// could change what a page shows makes the result not valid: it is not
// allowed, or it could not be checked. That includes comments, highlights and
// other markup added after signing.
//
// The same holds, after any later change, for the entries by which a
// signature of the signed revision limits it: /Perms, /DocMDP, /Reference and
// what stands in it, such as a /P that is no integer, and the /Lock of its
// field. A /P of a certification or of a /Lock must also be 1, 2 or 3.
//
// Once a field or the form has changed, every field and widget must have
// entries of the right types: a /T that is no string, a /Ff that is no integer
// or a /Kids that is no array of dictionaries may be read one way here and
// another by a viewer, so the result is unknown. A missing entry is ordinary,
// and so is one that refers to nothing. A field whose name cannot be read also
// counts as having every name, and a lock whose /Fields holds something that
// is no string covers every field it would name.
//
// Fields with the same full name are one field (ISO 32000-2 12.7.4.2): a viewer
// shows the value of one in the widgets of all. A value is therefore filled in
// only if every field and widget of the name, and below it, may take it, and a
// lock of a name covers them all. One that is read-only, locked or a push
// button makes the change not allowed; one that held a value or showed
// something when signed makes it unchecked. Names are compared by their
// decoded parts, split at every period, with empty parts left out, so "total."
// is "total".
//
// Anyone can fill in an empty field, without a key, and the fill can put
// anything inside the field's box, however large that box is; where the field
// had no stored appearance, it also replaces the field's own background and
// border. A later signer you trust can cover page content with a visible
// signature, whose appearance must be a form that names what it draws with in
// its own resources. Such a later signature is accepted as a change even if its
// time-stamp is untrusted or broken; the time that time-stamp claims is not
// used, and the later signature's own verdict still requires a valid one. A
// later signature of a signer you do not trust, and a time-stamp, must have no
// area.
//
// An appearance paints nothing, for this check, only if it is a form, stored
// plain or Flate compressed, that decodes to at most 1 MiB and holds nothing
// but numbers, plain names, comments and operators that do not paint. The same
// limit holds for a fill's appearance.
// An added
// field shows nothing only if it has no area; only a signature field may then
// have an appearance, which must paint nothing.
//
// A fill's new appearance is one form for each entry, the normal one included.
// It may hold text and paths written the same plain way, in a bounding box of
// an ordinary size, with fonts named in its own resources or the form's. It may
// not draw a form, image or shading, set a graphics state, colour space or
// pattern by name, use a Type 3 font, use cm more than once, leave q and Q
// unbalanced or use very large numbers.
//
// A field was empty if it had no value (none, an empty string, a lone byte
// order mark or, for a choice field, an empty list) and no selected entry, and
// none of its
// appearances painted anything. A field that draws a background or a border
// when signed therefore cannot be filled in with a valid result. A list's
// selected entries (/I) are part of its value: they may change only with it,
// when an empty field is filled.
//
// An added annotation or field may act only by following one link, to an
// address or to a place in the document. At certification level 3, only the
// dates and the name of an existing annotation may change. Some tools change
// more than the value when they fill in a form, such as the field's border, the
// form's /NeedAppearances flag or a signed drawing; that makes the result not
// valid.
//
// A signed object that an update writes again is unchanged only if it is
// written as before, white space and the order of dictionary keys aside: the
// same value in another spelling is a change, and so is a comment. Elsewhere
// in an update short comments are let through: each at most 128 bytes, 512 in
// all per update, none that reads like the file's own syntax, none in an object
// stream or after startxref.
//
// Bytes in an update that another reader could take differently make the result
// not valid too, a number longer than 32 bytes or not written as digits with at
// most one sign and point included. Every update with a hybrid cross-reference section (a table
// with /XRefStm) gives an unknown result.
//
// A file whose changed parts cannot be read without repair is not valid.
//
// [Verification.Coverage] says which it was: allowed changes; a change that is
// not allowed; visible content that could not be checked, which
// WithUncheckedContentAllowed accepts; or unknown.
//
// One report has one limit on the work that checking its signatures and
// comparing later revisions may take; reading the document itself is not part
// of it. A signature that goes over it is not valid, says why in its warnings
// and has [CoverageUnknown], unless a change that is not allowed had already
// been found.
//
// # No network, no trust by default
//
// Nothing is downloaded: certificates, CRLs and OCSP answers come from the
// caller or the file. A chain is trusted only through the anchors given with
// WithTrustAnchors, or through the operating system's roots when
// WithSystemRoots is passed. Revocation is answered by the callback given to
// WithRevocation; the file's embedded revocation data is not used.
//
// # Reading the verdict
//
// Every check has its own result, and [Verification.IsValid] is the
// conjunction that matters. A check that cannot run (an unsupported
// algorithm, no signer certificate) is CheckNotChecked with a warning, never
// a panic. Weak algorithms and unchecked revocation are warnings.
//
// # Signing
//
// Sign adds a signature as an incremental update (ISO 32000-2 7.5.6), so the
// original bytes stay an exact prefix and earlier signatures stay valid. The
// profile is PAdES baseline (ETSI.CAdES.detached) or adbe.pkcs7.detached;
// WithTimestamp adds a signature time-stamp (B-T). A Credential holds a
// certificate and a crypto.Signer, or an ExternalSigner callback for keys that
// live elsewhere. AddDocumentTimestamp adds an RFC 3161 document time-stamp.
// Time-stamp authorities are reached only through the callback you supply.
//
// AddPlaceholder and the methods of the Placeholder it returns split signing in
// two: the file is written with a hole of zero digits in /Contents and a
// correct /ByteRange, the digest of everything outside the hole goes to
// whatever builds the CMS, and Placeholder.Fill writes the result into the hole
// without moving a byte. FillHole and HoleDigest do the same for a hole in a
// file that another process wrote, known only by its offsets.
//
// # Options
//
// Every option is a value from a With... constructor; the option types
// (VerifyOption, SignOption, PlaceholderOption) are sealed interfaces, so a
// constructor is accepted only by the calls it means something to. A
// constructor without arguments turns on something that is off by default
// (WithSystemRoots, WithRSAPSS); one that takes a bool controls something that
// is on by default (WithKeyUsageRequired, WithChangeAnalysis).
//
// # Signing time
//
// The signing time (/M, and the signingTime attribute of FormatPKCS7) is the
// one thing in a signature that is not a function of its input. It defaults to
// time.Now(); WithClock replaces the clock and WithSigningTime gives the
// time itself. Pass either for reproducible output.
//
// # Keys and PKCS#12
//
// A Credential takes an *x509.Certificate and a crypto.Signer. The standard
// library has no PKCS#12 reader, so a .p12 or .pfx file must be unpacked by
// the caller (with a PKCS#12 package of their choice, or openssl) into a
// certificate, its chain and a private key first.
//
// Signing is refused, never half done: nothing is written to the destination
// unless the whole signature succeeded, and every refusal is a *SigningError
// with a Reason. A document certified at level 1 refuses further signatures
// unless WithAllowBreakingCertification says otherwise; a document time-stamp
// is allowed at every level. The /Contents string of a signature is never
// encrypted, even in an encrypted document.
//
// # Hostile files
//
// The CMS reader is bounded and never recurses on input depth. Offsets and
// lengths are checked before anything is read, an indirect /ByteRange or
// /Contents is refused, and data after the last revision is reported as a
// change the signature does not cover.
package sign
