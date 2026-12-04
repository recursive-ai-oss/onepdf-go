package onepdf

// securityHandler is the seam for decryption. A document whose trailer has an
// /Encrypt entry gets one from setupSecurity; every loaded object and every
// stream's stored bytes pass through it.
type securityHandler interface {
	// decryptObject returns o with every string inside decrypted for object number num, generation gen.
	decryptObject(num, gen int, o Object) Object
	// decryptStream returns the stored bytes of a stream, decrypted.
	decryptStream(num, gen int, dict *Dict, raw []byte) []byte
}

// setupSecurity prepares decryption for an encrypted document: it reads the
// /Encrypt dictionary, checks the password and installs the handler. Objects
// read before this point were read as stored, so the caches are dropped.
func (d *Document) setupSecurity() error {
	if !d.trailer.Has("Encrypt") {
		return nil
	}
	h, err := newStandardHandler(d)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.sec = h
	d.mu.Unlock()
	d.cache.reset()
	return nil
}

type encryptionError struct{ msg string }

func (e *encryptionError) Error() string        { return "onepdf: " + e.msg }
func (e *encryptionError) Is(target error) bool { return target == ErrEncryption }

// PasswordError is returned by Open when no password opens the document. It matches ErrPassword.
// A program that prompts for a password tells the two cases apart with errors.As: ask when
// Required is true, and say the password was wrong when it is false.
type PasswordError struct {
	// Required is true when the document was opened without a password and needs one; false when a
	// password was given and does not open it.
	Required bool
}

// Error says whether a password was needed or the one given was wrong.
func (e *PasswordError) Error() string {
	if e.Required {
		return "onepdf: the document needs a password"
	}
	return "onepdf: the password does not open the document"
}

// Is reports a match with ErrPassword.
func (e *PasswordError) Is(target error) bool { return target == ErrPassword }
