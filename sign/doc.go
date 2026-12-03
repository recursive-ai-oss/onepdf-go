// Package sign lists and verifies the digital signatures in a PDF document.
//
// Signatures (ISO 32000-2 12.8) are found through the document's AcroForm
// signature fields. Signatures lists them without checking anything; Verify
// checks each one:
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
//   - later revisions changed nothing the signature's permission level forbids.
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
// Every check has its own result, and Verification.IsValid is the
// conjunction that matters. A check that cannot run (an unsupported
// algorithm, no signer certificate) is CheckNotChecked with a warning, never
// a panic. Weak algorithms and unchecked revocation are warnings.
//
// # Hostile files
//
// The CMS reader is bounded and never recurses on input depth. Offsets and
// lengths are checked before anything is read, an indirect /ByteRange or
// /Contents is refused, and data after the last revision is reported as a
// change the signature does not cover.
package sign
