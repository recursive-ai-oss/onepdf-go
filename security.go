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
	d.cache, d.cacheLen = nil, 0
	d.objstms, d.stmLen = nil, 0
	d.mu.Unlock()
	return nil
}

type encryptionError struct{ msg string }

func (e *encryptionError) Error() string        { return "onepdf: " + e.msg }
func (e *encryptionError) Is(target error) bool { return target == ErrEncryption }

// passwordError is returned when no password opens the document.
type passwordError struct{ msg string }

func (e *passwordError) Error() string        { return "onepdf: " + e.msg }
func (e *passwordError) Is(target error) bool { return target == ErrPassword }
