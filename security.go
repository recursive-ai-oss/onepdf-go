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

// setupSecurity prepares decryption for an encrypted document. Until the
// standard security handler is wired in here, an encrypted document is refused
// with ErrEncryption rather than read as garbage.
func (d *Document) setupSecurity() error {
	if d.trailer.Has("Encrypt") {
		return &encryptionError{"the document is encrypted"}
	}
	return nil
}

type encryptionError struct{ msg string }

func (e *encryptionError) Error() string        { return "onepdf: " + e.msg }
func (e *encryptionError) Is(target error) bool { return target == ErrEncryption }
