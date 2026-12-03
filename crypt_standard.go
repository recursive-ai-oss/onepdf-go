package onepdf

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onepdf/internal/rc4"
)

// cryptMethod is what a crypt filter does to data (ISO 32000-2 7.6.6, Table 25).
type cryptMethod uint8

const (
	cmNone cryptMethod = iota
	cmRC4
	cmAES128
	cmAES256
)

// padding is the 32-byte string of Algorithm 2 step a (ISO 32000-2 7.6.4.3.2).
var padding = [32]byte{
	0x28, 0xBF, 0x4E, 0x5E, 0x4E, 0x75, 0x8A, 0x41, 0x64, 0x00, 0x4E, 0x56, 0xFF, 0xFA, 0x01, 0x08,
	0x2E, 0x2E, 0x00, 0xB6, 0xD0, 0x68, 0x3E, 0x80, 0x2F, 0x0C, 0xA9, 0xFE, 0x64, 0x53, 0x69, 0x7A,
}

// encParams is the content of an /Encrypt dictionary and the trailer /ID that
// key derivation reads.
type encParams struct {
	v, r     int
	keyLen   int // file key length in bytes for revisions 2 to 4
	o, u     []byte
	oe, ue   []byte
	perms    []byte
	p        int32
	encMeta  bool
	id       []byte
	hasAESV2 bool
}

// standardHandler decrypts with the file key found from a password.
type standardHandler struct {
	key       []byte
	info      EncryptionInfo
	access    Access
	stm, str  cryptMethod
	eff       cryptMethod
	cfs       map[string]cryptMethod
	encObjNum int

	dmu     sync.Mutex
	damaged map[int]bool // objects with a string or stream whose AES data was damaged (a conformance save refuses them)
}

func newStandardHandler(d *Document) (*standardHandler, error) {
	var encNum int
	if r, ok := d.trailer.Raw("Encrypt").(Ref); ok {
		encNum = r.Number
	}
	enc := d.trailer.Dict("Encrypt")
	if enc == nil {
		return nil, &encryptionError{"the /Encrypt entry is not a dictionary"}
	}
	if f, _ := enc.Name("Filter"); f != "Standard" {
		return nil, &encryptionError{fmt.Sprintf("unsupported security handler %q", string(f))}
	}
	h := &standardHandler{encObjNum: encNum, cfs: map[string]cryptMethod{}}
	p, err := h.readParams(d, enc)
	if err != nil {
		return nil, err
	}
	key, access, perr := authenticate(p, d.cfg.password)
	if perr != nil {
		return nil, perr
	}
	h.key, h.access = key, access
	h.info.Version, h.info.Revision = p.v, p.r
	h.info.EncryptMetadata = p.encMeta
	h.info.RawPermissions = p.p
	h.info.KeyBits = len(key) * 8
	if p.r >= 5 {
		h.info.HasPerms = len(p.perms) >= 16
		h.info.PermsValid = h.info.HasPerms && permsValid(p, key)
	}
	m := h.stm
	if m == cmNone {
		m = h.str
	}
	switch m {
	case cmRC4:
		h.info.Cipher = CipherRC4
	case cmAES128:
		h.info.Cipher = CipherAES128
	case cmAES256:
		h.info.Cipher = CipherAES256
	}
	return h, nil
}

func (h *standardHandler) readParams(d *Document, enc *Dict) (*encParams, error) {
	p := &encParams{encMeta: true}
	if !enc.Has("V") || !enc.Has("R") || !enc.Has("P") {
		return nil, &encryptionError{"the /Encrypt dictionary lacks /V, /R or /P"}
	}
	p.v, p.r = int(clampInt32(enc.Int("V", 0))), int(clampInt32(enc.Int("R", 0)))
	p.p = int32(uint32(enc.Int("P", 0)))
	str := func(k string) []byte {
		s, _ := enc.String(k)
		return []byte(s)
	}
	p.o, p.u, p.oe, p.ue, p.perms = str("O"), str("U"), str("OE"), str("UE"), str("Perms")
	if ids := d.trailer.Array("ID"); ids != nil {
		if s, ok := ids.Get(0).(String); ok {
			p.id = []byte(s)
		}
	}
	switch p.v {
	case 1, 2, 4, 5:
	default:
		return nil, &encryptionError{fmt.Sprintf("unsupported encryption version %d", p.v)}
	}
	switch {
	case p.v == 5 && (p.r == 5 || p.r == 6):
	case p.v != 5 && p.r >= 2 && p.r <= 4:
	default:
		return nil, &encryptionError{fmt.Sprintf("encryption revision %d does not go with version %d", p.r, p.v)}
	}
	if p.v >= 4 {
		p.encMeta = enc.Bool("EncryptMetadata", true)
		if err := h.readCryptFilters(enc, p); err != nil {
			return nil, err
		}
	} else {
		h.stm, h.str, h.eff = cmRC4, cmRC4, cmRC4
	}
	if p.r >= 5 {
		if len(p.o) < 48 || len(p.u) < 48 {
			return nil, &encryptionError{"the /O or /U entry is too short"}
		}
		return p, nil
	}
	if len(p.o) < 32 || len(p.u) < 32 {
		return nil, &encryptionError{"the /O or /U entry is too short"}
	}
	// Key length in bytes (ISO 32000-2 7.6.2, Table 21).
	switch p.v {
	case 1:
		p.keyLen = 5
	case 2:
		bits := enc.Int("Length", 40)
		if bits < 40 || bits > 128 || bits%8 != 0 {
			return nil, &encryptionError{fmt.Sprintf("unusable key length %d", bits)}
		}
		p.keyLen = int(bits / 8)
	default: // 4
		p.keyLen = 16
		if enc.Has("Length") {
			if bits := enc.Int("Length", 128); bits >= 40 && bits <= 128 && bits%8 == 0 {
				p.keyLen = int(bits / 8)
			}
		} else if l := h.cfLength(enc); l >= 5 {
			p.keyLen = l
		}
		if p.hasAESV2 {
			p.keyLen = 16
		}
	}
	return p, nil
}

// cfLength is the key length in bytes the standard crypt filter states, or 0.
// Some writers give it in bits, which is accepted.
func (h *standardHandler) cfLength(enc *Dict) int {
	cf := enc.Dict("CF")
	name, _ := enc.Name("StmF")
	if cf == nil {
		return 0
	}
	e := cf.Dict(string(name))
	if e == nil {
		return 0
	}
	l := int(clampInt32(e.Int("Length", 0)))
	if l >= 40 {
		l /= 8
	}
	if l > 16 {
		l = 16
	}
	return l
}

// readCryptFilters reads /CF, /StmF, /StrF and /EFF (ISO 32000-2 7.6.6).
func (h *standardHandler) readCryptFilters(enc *Dict, p *encParams) error {
	cf := enc.Dict("CF")
	if cf != nil {
		for _, name := range cf.Keys() {
			e := cf.Dict(name)
			if e == nil {
				continue
			}
			cfm, _ := e.Name("CFM")
			switch cfm {
			case "None":
				h.cfs[name] = cmNone
			case "V2":
				h.cfs[name] = cmRC4
			case "AESV2":
				h.cfs[name] = cmAES128
			case "AESV3":
				h.cfs[name] = cmAES256
			}
		}
	}
	pick := func(key string, def string) (cryptMethod, error) {
		n, ok := enc.Name(key)
		if !ok {
			n = Name(def)
		}
		if n == "Identity" {
			return cmNone, nil
		}
		m, ok := h.cfs[string(n)]
		if !ok {
			return 0, &encryptionError{fmt.Sprintf("crypt filter %q named by /%s is missing or unknown", string(n), key)}
		}
		return m, nil
	}
	var err error
	if h.stm, err = pick("StmF", "Identity"); err != nil {
		return err
	}
	if h.str, err = pick("StrF", "Identity"); err != nil {
		return err
	}
	if enc.Has("EFF") {
		if h.eff, err = pick("EFF", "Identity"); err != nil {
			return err
		}
	} else {
		h.eff = h.stm
	}
	p.hasAESV2 = h.stm == cmAES128 || h.str == cmAES128 || h.eff == cmAES128
	return nil
}

// authenticate checks pw as the user and then as the owner password and
// returns the file key. A document needing no password opens with "".
func authenticate(p *encParams, pw string) ([]byte, Access, error) {
	key, access, err := authenticateWith(p, pw)
	if err != nil && pw != "" {
		// The empty password is always tried too: a file whose user password
		// is empty opens for a reader that was given some other password
		// (ISO 32000-2 7.6.4.4, Algorithm 6).
		if k, a, e := authenticateWith(p, ""); e == nil {
			return k, a, nil
		}
	}
	return key, access, err
}

func authenticateWith(p *encParams, pw string) ([]byte, Access, error) {
	if p.r >= 5 {
		b := []byte(pw)
		if len(b) > 127 {
			// ISO 32000-2 7.6.4.3.2 (Algorithm 2.A): only the first 127 bytes of the UTF-8 form count.
			b = b[:127]
		}
		return authenticateV5(p, b)
	}
	cands := [][]byte{latin1(pw)}
	if raw := []byte(pw); string(raw) != string(cands[0]) {
		cands = append(cands, raw)
	}
	for _, c := range cands {
		if key, ok := userKeyR4(p, c); ok {
			return key, AccessUser, nil
		}
	}
	for _, c := range cands {
		if up := ownerToUserR4(p, c); up != nil {
			if key, ok := userKeyR4(p, up); ok {
				return key, AccessOwner, nil
			}
		}
	}
	return nil, AccessNone, &passwordError{"the password does not open the document"}
}

// latin1 converts to one byte per character; a character beyond Latin-1
// cannot be PDFDocEncoded, so the UTF-8 bytes stand in for it.
func latin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF || r == utf8.RuneError {
			return []byte(s)
		}
		out = append(out, byte(r))
	}
	return out
}

func padPassword(pw []byte) []byte {
	out := make([]byte, 32)
	n := copy(out, pw)
	copy(out[n:], padding[:])
	return out
}

// userKeyR4 is Algorithm 2 followed by Algorithms 4 and 5: the file key when
// pw is the user password, from revision 2 to 4.
func userKeyR4(p *encParams, pw []byte) ([]byte, bool) {
	h := md5.New()
	h.Write(padPassword(pw))
	h.Write(p.o[:32])
	var pb [4]byte
	binary.LittleEndian.PutUint32(pb[:], uint32(p.p))
	h.Write(pb[:])
	h.Write(p.id)
	if p.r >= 4 && !p.encMeta {
		h.Write([]byte{0xFF, 0xFF, 0xFF, 0xFF})
	}
	sum := h.Sum(nil)
	if p.r >= 3 {
		for i := 0; i < 50; i++ {
			s := md5.Sum(sum[:p.keyLen])
			sum = s[:]
		}
	}
	key := append([]byte(nil), sum[:p.keyLen]...)
	if p.r == 2 {
		// Algorithm 4: U is the padding string encrypted with the key.
		out := make([]byte, 32)
		rc4.New(key).XORKeyStream(out, padding[:])
		return key, string(out) == string(p.u[:32])
	}
	// Algorithm 5: hash of padding and ID, encrypted 20 times; the first 16 bytes are checked.
	hh := md5.New()
	hh.Write(padding[:])
	hh.Write(p.id)
	buf := hh.Sum(nil)
	buf = rc4Rounds(key, buf, 0, 19, +1)
	return key, string(buf[:16]) == string(p.u[:16])
}

// rc4Rounds encrypts or decrypts data once per i from from to to, stepping
// by step, with the key XORed with i (Algorithms 5 and 7).
func rc4Rounds(key, data []byte, from, to, step int) []byte {
	out := append([]byte(nil), data...)
	k := make([]byte, len(key))
	for i := from; ; i += step {
		for j, b := range key {
			k[j] = b ^ byte(i)
		}
		rc4.New(k).XORKeyStream(out, out)
		if i == to {
			break
		}
	}
	return out
}

// ownerToUserR4 is Algorithm 7: the user password, padded, recovered from /O with the owner password.
func ownerToUserR4(p *encParams, pw []byte) []byte {
	sum := md5.Sum(padPassword(pw))
	s := sum[:]
	if p.r >= 3 {
		for i := 0; i < 50; i++ {
			t := md5.Sum(s)
			s = t[:]
		}
	}
	key := s[:p.keyLen]
	if p.r == 2 {
		out := make([]byte, 32)
		rc4.New(key).XORKeyStream(out, p.o[:32])
		return out
	}
	return rc4Rounds(key, p.o[:32], 19, 0, -1)
}

// authenticateV5 is Algorithm 2.A (revisions 5 and 6).
func authenticateV5(p *encParams, pw []byte) ([]byte, Access, error) {
	hash := hashR5
	if p.r == 6 {
		hash = hashR6
	}
	u, o := p.u[:48], p.o[:48]
	if string(hash(pw, u[32:40], nil)) == string(u[:32]) {
		if len(p.ue) < 32 {
			return nil, AccessNone, &encryptionError{"the /UE entry is missing or too short"}
		}
		return fileKeyV5(hash(pw, u[40:48], nil), p.ue), AccessUser, nil
	}
	if string(hash(pw, o[32:40], u)) == string(o[:32]) {
		if len(p.oe) < 32 {
			return nil, AccessNone, &encryptionError{"the /OE entry is missing or too short"}
		}
		return fileKeyV5(hash(pw, o[40:48], u), p.oe), AccessOwner, nil
	}
	return nil, AccessNone, &passwordError{"the password does not open the document"}
}

// fileKeyV5 decrypts the 32-byte wrapped key with AES-256 in CBC mode, no padding, zero IV.
func fileKeyV5(ik, wrapped []byte) []byte {
	blk, err := aes.NewCipher(ik)
	if err != nil {
		return nil
	}
	out := make([]byte, 32)
	cipher.NewCBCDecrypter(blk, make([]byte, 16)).CryptBlocks(out, wrapped[:32])
	return out
}

// hashR5 is the revision 5 hash: SHA-256 of password, salt and user data.
func hashR5(pw, salt, udata []byte) []byte {
	h := sha256.New()
	h.Write(pw)
	h.Write(salt)
	h.Write(udata)
	return h.Sum(nil)
}

// hashR6 is Algorithm 2.B (ISO 32000-2 7.6.4.3.4): the revision 6 hash, which
// repeats AES-128 and a SHA-2 chosen by the ciphertext, at least 64 rounds.
func hashR6(pw, salt, udata []byte) []byte {
	k := hashR5(pw, salt, udata)
	var buf []byte
	for round := 1; ; round++ {
		buf = buf[:0]
		unit := make([]byte, 0, len(pw)+len(k)+len(udata))
		unit = append(unit, pw...)
		unit = append(unit, k...)
		unit = append(unit, udata...)
		for i := 0; i < 64; i++ {
			buf = append(buf, unit...)
		}
		blk, err := aes.NewCipher(k[:16])
		if err != nil {
			return k[:32]
		}
		cipher.NewCBCEncrypter(blk, k[16:32]).CryptBlocks(buf, buf)
		// The first 16 bytes read as a big-endian number modulo 3 equal their byte sum modulo 3, since 256 = 1 (mod 3).
		sum := 0
		for _, b := range buf[:16] {
			sum += int(b)
		}
		switch sum % 3 {
		case 0:
			s := sha256.Sum256(buf)
			k = s[:]
		case 1:
			s := sha512.Sum384(buf)
			k = s[:]
		default:
			s := sha512.Sum512(buf)
			k = s[:]
		}
		if round >= 64 && int(buf[len(buf)-1]) <= round-32 {
			break
		}
	}
	return k[:32]
}

// permsValid decrypts /Perms (ISO 32000-2 7.6.4.4.9, Algorithm 13 check) and compares it with /P and /EncryptMetadata.
func permsValid(p *encParams, key []byte) bool {
	blk, err := aes.NewCipher(key)
	if err != nil || len(p.perms) < 16 {
		return false
	}
	var out [16]byte
	blk.Decrypt(out[:], p.perms[:16])
	want := byte('F')
	if p.encMeta {
		want = 'T'
	}
	return out[9] == 'a' && out[10] == 'd' && out[11] == 'b' &&
		binary.LittleEndian.Uint32(out[:4]) == uint32(p.p) && out[8] == want
}

// objectKey is Algorithm 1: the key for one object from the file key, its
// number and generation (AES-256 uses the file key as it is).
func (h *standardHandler) objectKey(num, gen int, m cryptMethod) []byte {
	if m == cmAES256 {
		return h.key
	}
	var buf [32]byte
	b := append(buf[:0], h.key...)
	b = append(b, byte(num), byte(num>>8), byte(num>>16), byte(gen), byte(gen>>8))
	if m == cmAES128 {
		b = append(b, 's', 'A', 'l', 'T')
	}
	sum := md5.Sum(b)
	n := len(h.key) + 5
	if n > 16 {
		n = 16
	}
	return sum[:n]
}

// decrypt applies method m to data stored for object num, generation gen.
func (h *standardHandler) decrypt(m cryptMethod, num, gen int, data []byte) []byte {
	switch m {
	case cmRC4:
		out := make([]byte, len(data))
		rc4.New(h.objectKey(num, gen, m)).XORKeyStream(out, data)
		return out
	case cmAES128, cmAES256:
		out, ok := aesCBCDecryptOK(h.objectKey(num, gen, m), data)
		if !ok && len(data) > 0 {
			h.dmu.Lock()
			if h.damaged == nil {
				h.damaged = map[int]bool{}
			}
			h.damaged[num] = true
			h.dmu.Unlock()
		}
		return out
	}
	return data
}

// aesCBCDecrypt reads the 16-byte IV, decrypts the blocks after it and removes
// PKCS#5 padding (ISO 32000-2 7.6.3). Damaged data is decrypted as far as it
// goes: a partial last block is dropped, and bad padding is left in place.
func aesCBCDecrypt(key, data []byte) []byte {
	out, _ := aesCBCDecryptOK(key, data)
	return out
}

// aesCBCDecryptOK is aesCBCDecrypt that also says whether the data was whole: an IV, whole blocks and valid padding.
func aesCBCDecryptOK(key, data []byte) ([]byte, bool) {
	if len(data) < 32 {
		return nil, false
	}
	whole := (len(data)-16)%16 == 0
	ct := data[16:]
	ct = ct[:len(ct)/16*16]
	blk, err := aes.NewCipher(key)
	if err != nil {
		return data, false
	}
	out := make([]byte, len(ct))
	cipher.NewCBCDecrypter(blk, data[:16]).CryptBlocks(out, ct)
	padOK := false
	if n := int(out[len(out)-1]); n >= 1 && n <= 16 && n <= len(out) {
		padOK = true
		for _, b := range out[len(out)-n:] {
			if int(b) != n {
				padOK = false
				break
			}
		}
		if padOK {
			out = out[:len(out)-n]
		}
	}
	return out, whole && padOK
}

func (h *standardHandler) decryptString(num, gen int, s String) String {
	if h.str == cmNone || len(s) == 0 {
		return s
	}
	return String(h.decrypt(h.str, num, gen, []byte(s)))
}

// decryptObject decrypts the strings in o. The /Encrypt dictionary itself is
// stored in the clear (ISO 32000-2 7.6.2).
func (h *standardHandler) decryptObject(num, gen int, o Object) Object {
	if num == h.encObjNum || h.str == cmNone {
		return o
	}
	var stack []Object
	switch v := o.(type) {
	case String:
		return h.decryptString(num, gen, v)
	case *Stream:
		stack = append(stack, v.dict)
	case *Dict, *Array:
		stack = append(stack, v)
	default:
		return o
	}
	// An explicit stack: nesting is bounded by the parser, but nothing here relies on it.
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		var vals []Object
		switch c := cur.(type) {
		case *Dict:
			vals = c.vals
		case *Array:
			vals = c.items
		}
		for i, e := range vals {
			switch x := e.(type) {
			case String:
				vals[i] = h.decryptString(num, gen, x)
			case *Dict, *Array:
				stack = append(stack, x)
			}
		}
	}
	return o
}

// streamMethod picks the crypt filter for a stream (ISO 32000-2 7.6.6).
func (h *standardHandler) streamMethod(dict *Dict) cryptMethod {
	if t, _ := dict.Name("Type"); t == "XRef" {
		return cmNone // cross-reference streams are never encrypted (7.5.8.2)
	}
	if name, ok := cryptFilterName(dict); ok {
		if name == "Identity" {
			return cmNone
		}
		return h.cfs[string(name)] // an unknown name: stored as is
	}
	switch t, _ := dict.Name("Type"); t {
	case "Metadata":
		if !h.info.EncryptMetadata {
			return cmNone
		}
	case "EmbeddedFile":
		return h.eff
	}
	return h.stm
}

// cryptFilterName finds an explicit /Crypt filter in the stream's filter list
// and returns the name from its decode parameters (default Identity).
func cryptFilterName(dict *Dict) (Name, bool) {
	switch f := dict.Get("Filter").(type) {
	case Name:
		if f == "Crypt" {
			return cryptParmName(dict.Get("DecodeParms")), true
		}
	case *Array:
		for i := 0; i < f.Len(); i++ {
			if n, _ := f.Get(i).(Name); n == "Crypt" {
				var parms Object
				switch dp := dict.Get("DecodeParms").(type) {
				case *Array:
					parms = dp.Get(i)
				case *Dict:
					if f.Len() == 1 {
						parms = dp
					}
				}
				return cryptParmName(parms), true
			}
		}
	}
	return "", false
}

func cryptParmName(o Object) Name {
	if dp, ok := o.(*Dict); ok {
		if n, ok := dp.Name("Name"); ok {
			return n
		}
	}
	return "Identity"
}

func (h *standardHandler) decryptStream(num, gen int, dict *Dict, raw []byte) []byte {
	m := h.streamMethod(dict)
	if m == cmNone {
		return raw
	}
	return h.decrypt(m, num, gen, raw)
}

// cryptDamaged reports whether a string or stream of object num was damaged by decryption: no IV, a partial
// block or bad padding. It is only known for objects read so far.
func (d *Document) cryptDamaged(num int) bool {
	h, ok := d.sec.(*standardHandler)
	if !ok || h == nil {
		return false
	}
	h.dmu.Lock()
	defer h.dmu.Unlock()
	return h.damaged[num]
}
