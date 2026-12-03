package onepdf

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"

	"recursiveai.org/go/onepdf/internal/rc4"
)

// PermissionsAll is every usage flag set.
const PermissionsAll = permAll

type encAction uint8

const (
	encKeep encAction = iota
	encRemove
	encSet
)

// EncryptOption adjusts WithEncryption.
type EncryptOption interface {
	applyEncrypt(*encryptSettings)
}

type encryptOptionFunc func(*encryptSettings)

func (f encryptOptionFunc) applyEncrypt(s *encryptSettings) { f(s) }

type encryptSettings struct {
	cipher     Cipher
	user       string
	owner      string
	perms      Permissions
	clearMeta  bool
	hasSetting bool
}

// EncryptPermissions sets the usage flags written to /P. The default is PermissionsAll. The flags
// are data for the readers that honour them; this library never enforces them. The bits the
// standard reserves are set as ISO 32000-2 Table 22 requires.
func EncryptPermissions(p Permissions) EncryptOption {
	return encryptOptionFunc(func(s *encryptSettings) { s.perms = p })
}

// EncryptClearMetadata leaves the XMP metadata stream unencrypted so that tools can read it
// without the password (/EncryptMetadata false). The default encrypts it.
func EncryptClearMetadata() EncryptOption {
	return encryptOptionFunc(func(s *encryptSettings) { s.clearMeta = true })
}

// WithEncryption makes a full save encrypt the file with the standard security handler under
// new passwords, whatever the document had. cipher is CipherAES128 (revision 4, PDF 1.6) or
// CipherAES256 (revision 6, PDF 2.0); any other cipher is refused with ErrArgument at save, because
// RC4 is only ever written by keeping an RC4 file's own encryption. An empty owner password means the user
// password; an empty user password lets anyone open the file. The file key, salts and initialisation
// vectors are random, so encrypted output differs from run to run.
//
// The default of a save is to keep the document's encryption (a plain document stays plain). An
// incremental save refuses WithEncryption and WithoutEncryption with ErrArgument.
func WithEncryption(c Cipher, userPassword, ownerPassword string, opts ...EncryptOption) SaveOption {
	s := encryptSettings{cipher: c, user: userPassword, owner: ownerPassword, perms: PermissionsAll, hasSetting: true}
	for _, o := range opts {
		if o != nil {
			o.applyEncrypt(&s)
		}
	}
	return saveOptionFunc(func(c *saveConfig) { c.encAction, c.encSettings = encSet, s })
}

// WithoutEncryption makes a full save write an unencrypted file. The document is already open,
// so access has been granted; the passwords are not needed.
func WithoutEncryption() SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.encAction = encRemove })
}

// writeCrypto encrypts what a save writes. h holds the file key and the methods.
type writeCrypto struct {
	h    *standardHandler
	dict *Dict // the /Encrypt dictionary to write, or nil when an incremental update leaves it where it is
	r    int
}

// encryptBytes is the inverse of standardHandler.decrypt.
func (h *standardHandler) encryptBytes(m cryptMethod, num, gen int, data []byte) []byte {
	switch m {
	case cmRC4:
		out := make([]byte, len(data))
		rc4.New(h.objectKey(num, gen, m)).XORKeyStream(out, data)
		return out
	case cmAES128, cmAES256:
		return aesCBCEncrypt(h.objectKey(num, gen, m), data)
	}
	return data
}

// aesCBCEncrypt writes a random 16-byte IV, then the data padded as PKCS#5 and encrypted in CBC mode (ISO 32000-2 7.6.3).
func aesCBCEncrypt(key, data []byte) []byte {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return data
	}
	pad := 16 - len(data)%16
	out := make([]byte, 16+len(data)+pad)
	rand.Read(out[:16])
	copy(out[16:], data)
	for i := 0; i < pad; i++ {
		out[16+len(data)+i] = byte(pad)
	}
	cipher.NewCBCEncrypter(blk, out[:16]).CryptBlocks(out[16:], out[16:])
	return out
}

func (wc *writeCrypto) encString(num, gen int) func(String) String {
	h := wc.h
	if h.str == cmNone {
		return nil
	}
	return func(s String) String { return String(h.encryptBytes(h.str, num, gen, []byte(s))) }
}

// streamData encrypts the stored bytes of a stream whose dictionary is dict.
func (wc *writeCrypto) streamData(num, gen int, dict *Dict, data []byte) []byte {
	m := wc.h.streamMethod(dict)
	if m == cmNone {
		return data
	}
	return wc.h.encryptBytes(m, num, gen, data)
}

// storedPermissions applies the reserved bits of Table 22: bits 7 and 8 and 13 to 32 are 1, bits 1 and 2 are 0.
func storedPermissions(p Permissions) int32 {
	return int32(uint32(p)|0xFFFFF0C0) &^ 3
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// newWriteCrypto builds the encryption of a full save. id0 is the first string of the file's /ID.
func (d *Document) newWriteCrypto(cfg saveConfig, id0 []byte) (*writeCrypto, error) {
	switch cfg.encAction {
	case encRemove:
		return nil, nil
	case encKeep:
		h, ok := d.sec.(*standardHandler)
		if !ok {
			return nil, nil
		}
		enc := d.trailer.Dict("Encrypt")
		if enc == nil {
			return nil, nil
		}
		c, err := editClone(enc)
		if err != nil {
			return nil, err
		}
		return &writeCrypto{h: h, dict: c.(*Dict), r: h.info.Revision}, nil
	}
	s := cfg.encSettings
	owner := s.owner
	if owner == "" {
		owner = s.user
	}
	switch s.cipher {
	case CipherAES128:
		return newCryptoR4(s, owner, id0), nil
	case CipherAES256:
		return newCryptoR6(s, owner), nil
	}
	return nil, argErr("encryption with %s cannot be written; use AES-128 or AES-256", s.cipher)
}

// newCryptoR4 is AES-128 under revision 4: Algorithms 2, 3 and 5 of ISO 32000-2 7.6.4.
func newCryptoR4(s encryptSettings, owner string, id0 []byte) *writeCrypto {
	const keyLen = 16
	p := &encParams{v: 4, r: 4, keyLen: keyLen, p: storedPermissions(s.perms), encMeta: !s.clearMeta, id: id0}
	// Algorithm 3: /O.
	sum := md5.Sum(padPassword(latin1(owner)))
	k := sum[:]
	for i := 0; i < 50; i++ {
		t := md5.Sum(k)
		k = t[:]
	}
	o := rc4Rounds(k[:keyLen], padPassword(latin1(s.user)), 0, 19, +1)
	p.o = o
	// Algorithm 2: the file key.
	// Algorithm 2, through the reading side's derivation; /U is only needed to check a password, so a blank one stands in.
	p.u = make([]byte, 32)
	key, _ := userKeyR4(p, latin1(s.user))
	// Algorithm 5: /U, padded with zeros to 32 bytes.
	hh := md5.New()
	hh.Write(padding[:])
	hh.Write(id0)
	u := rc4Rounds(key, hh.Sum(nil), 0, 19, +1)
	u = append(u, make([]byte, 16)...)
	h := &standardHandler{key: key, stm: cmAES128, str: cmAES128, eff: cmAES128, cfs: map[string]cryptMethod{"StdCF": cmAES128},
		info: EncryptionInfo{Version: 4, Revision: 4, KeyBits: 128, Cipher: CipherAES128, EncryptMetadata: !s.clearMeta, RawPermissions: p.p}}
	d := NewDict()
	d.Set("Filter", Name("Standard"))
	d.Set("V", Int(4))
	d.Set("R", Int(4))
	d.Set("Length", Int(128))
	cf := NewDict()
	std := NewDict()
	std.Set("CFM", Name("AESV2"))
	std.Set("AuthEvent", Name("DocOpen"))
	std.Set("Length", Int(16))
	cf.Set("StdCF", std)
	d.Set("CF", cf)
	d.Set("StmF", Name("StdCF"))
	d.Set("StrF", Name("StdCF"))
	d.Set("O", String(o))
	d.Set("U", String(u))
	d.Set("P", Int(p.p))
	if s.clearMeta {
		d.Set("EncryptMetadata", Bool(false))
	}
	return &writeCrypto{h: h, dict: d, r: 4}
}

// newCryptoR6 is AES-256 under revision 6 (ISO 32000-2 7.6.4.4, Algorithms 8 to 10).
func newCryptoR6(s encryptSettings, owner string) *writeCrypto {
	upw, opw := utf8Password(s.user), utf8Password(owner)
	key := randomBytes(32)
	pv := storedPermissions(s.perms)

	uvs, uks := randomBytes(8), randomBytes(8)
	u := append(append(hashR6(upw, uvs, nil), uvs...), uks...)
	ue := wrapKeyV5(hashR6(upw, uks, nil), key)

	ovs, oks := randomBytes(8), randomBytes(8)
	o := append(append(hashR6(opw, ovs, u), ovs...), oks...)
	oe := wrapKeyV5(hashR6(opw, oks, u), key)

	// Algorithm 10: /Perms, one AES-256 block in ECB mode.
	var perms [16]byte
	binary.LittleEndian.PutUint32(perms[:4], uint32(pv))
	perms[4], perms[5], perms[6], perms[7] = 0xFF, 0xFF, 0xFF, 0xFF
	perms[8] = 'T'
	if s.clearMeta {
		perms[8] = 'F'
	}
	perms[9], perms[10], perms[11] = 'a', 'd', 'b'
	copy(perms[12:], randomBytes(4))
	blk, _ := aes.NewCipher(key)
	blk.Encrypt(perms[:], perms[:])

	h := &standardHandler{key: key, stm: cmAES256, str: cmAES256, eff: cmAES256, cfs: map[string]cryptMethod{"StdCF": cmAES256},
		info: EncryptionInfo{Version: 5, Revision: 6, KeyBits: 256, Cipher: CipherAES256, EncryptMetadata: !s.clearMeta, RawPermissions: pv, HasPerms: true, PermsValid: true}}
	d := NewDict()
	d.Set("Filter", Name("Standard"))
	d.Set("V", Int(5))
	d.Set("R", Int(6))
	d.Set("Length", Int(256))
	cf := NewDict()
	std := NewDict()
	std.Set("CFM", Name("AESV3"))
	std.Set("AuthEvent", Name("DocOpen"))
	std.Set("Length", Int(32))
	cf.Set("StdCF", std)
	d.Set("CF", cf)
	d.Set("StmF", Name("StdCF"))
	d.Set("StrF", Name("StdCF"))
	d.Set("O", String(o))
	d.Set("U", String(u))
	d.Set("OE", String(oe))
	d.Set("UE", String(ue))
	d.Set("Perms", String(perms[:]))
	d.Set("P", Int(pv))
	if s.clearMeta {
		d.Set("EncryptMetadata", Bool(false))
	}
	return &writeCrypto{h: h, dict: d, r: 6}
}

// utf8Password is the password as Algorithm 2.A reads it: UTF-8, at most 127 bytes.
func utf8Password(pw string) []byte {
	b := []byte(pw)
	if len(b) > 127 {
		b = b[:127]
	}
	return b
}

// wrapKeyV5 encrypts the 32-byte file key with AES-256 in CBC mode, no padding, zero IV (the inverse of fileKeyV5).
func wrapKeyV5(ik, key []byte) []byte {
	blk, err := aes.NewCipher(ik)
	if err != nil {
		return nil
	}
	out := make([]byte, 32)
	cipher.NewCBCEncrypter(blk, make([]byte, 16)).CryptBlocks(out, key)
	return out
}
