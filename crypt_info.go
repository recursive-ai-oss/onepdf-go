package onepdf

// Access says which password opened an encrypted document.
type Access int

const (
	// AccessNone is reported for a document that is not open, which a Document
	// never is: Open refuses a document whose password does not work.
	AccessNone Access = iota
	// AccessUser means the user password (possibly the empty one) opened the document.
	AccessUser
	// AccessOwner means the owner password opened the document, or the
	// document is not encrypted and nothing limits its use.
	AccessOwner
)

// String returns "none", "user" or "owner".
func (a Access) String() string {
	switch a {
	case AccessUser:
		return "user"
	case AccessOwner:
		return "owner"
	}
	return "none"
}

// Permissions are the usage flags of the standard security handler
// (ISO 32000-2 Table 22). They are data: this library never enforces them,
// and an application that wants to honour them decides for itself. The owner
// password lifts every restriction, so check Document.Access as well.
type Permissions uint32

// Permission flags, with the bit values the file stores in /P.
const (
	PermPrint            Permissions = 1 << 2  // print (bit 3)
	PermModify           Permissions = 1 << 3  // modify the contents (bit 4)
	PermCopy             Permissions = 1 << 4  // copy or extract text and graphics (bit 5)
	PermAnnotate         Permissions = 1 << 5  // add or change annotations (bit 6)
	PermFillForms        Permissions = 1 << 8  // fill in form fields (bit 9)
	PermAccessibility    Permissions = 1 << 9  // extract for accessibility (bit 10)
	PermAssemble         Permissions = 1 << 10 // insert, rotate or delete pages (bit 11)
	PermPrintHighQuality Permissions = 1 << 11 // print at full quality (bit 12)
	permAll              Permissions = 0xFFFFFFFF
)

// Has reports whether every flag in f is set.
func (p Permissions) Has(f Permissions) bool { return p&f == f }

// Cipher names the algorithm that protects a document's streams.
type Cipher int

const (
	// CipherNone means the streams are stored in the clear (an /Identity filter).
	CipherNone Cipher = iota
	// CipherRC4 is RC4 with a 40 to 128 bit key.
	CipherRC4
	// CipherAES128 is AES-128 in CBC mode (crypt filter AESV2).
	CipherAES128
	// CipherAES256 is AES-256 in CBC mode (crypt filter AESV3).
	CipherAES256
)

// String returns "none", "rc4", "aes128" or "aes256".
func (c Cipher) String() string {
	switch c {
	case CipherRC4:
		return "rc4"
	case CipherAES128:
		return "aes128"
	case CipherAES256:
		return "aes256"
	}
	return "none"
}

// EncryptionInfo describes the standard security handler of a document.
type EncryptionInfo struct {
	// Version is the algorithm version /V: 1, 2, 4 or 5.
	Version int
	// Revision is the handler revision /R: 2 to 6.
	Revision int
	// KeyBits is the length of the file encryption key in bits.
	KeyBits int
	// Cipher protects streams; when streams are in the clear it is the strings' cipher.
	Cipher Cipher
	// EncryptMetadata is false when the XMP metadata stream is stored in the clear.
	EncryptMetadata bool
	// RawPermissions is /P as a signed 32-bit value.
	RawPermissions int32
	// HasPerms is true when the file has a /Perms entry to check (revision 5 and 6).
	HasPerms bool
	// PermsValid is true when /Perms decrypts and agrees with /P and /EncryptMetadata.
	// A file whose /Perms is wrong still opens; this only reports it.
	PermsValid bool
}

// Access reports which password opened the document. A document that is not
// encrypted reports AccessOwner.
func (d *Document) Access() Access {
	if h, ok := d.sec.(*standardHandler); ok {
		return h.access
	}
	return AccessOwner
}

// Permissions returns the usage flags the file states. A document that is not
// encrypted has every flag set. They are never enforced.
func (d *Document) Permissions() Permissions {
	if h, ok := d.sec.(*standardHandler); ok {
		return Permissions(uint32(h.info.RawPermissions))
	}
	return permAll
}

// Encryption returns the standard security handler's parameters, and false
// when the document is not encrypted.
func (d *Document) Encryption() (EncryptionInfo, bool) {
	if h, ok := d.sec.(*standardHandler); ok {
		return h.info, true
	}
	return EncryptionInfo{}, false
}
