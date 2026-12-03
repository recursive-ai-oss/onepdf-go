// Package rc4 is the RC4 stream cipher as the PDF standard security handler
// uses it (ISO 32000-2 7.6.3.2, Algorithm 1). It is here, rather than taken
// from the standard library, so that the document library keeps one small
// implementation under its own limits. RC4 is not a safe cipher; PDF requires
// it for files written by old software.
package rc4

// KeyMax is the longest key New accepts.
const KeyMax = 256

// Cipher is an RC4 keystream. The zero value is not usable; call New.
type Cipher struct {
	s    [256]byte
	i, j uint8
}

// New returns a cipher keyed with key. A key shorter than one byte or longer
// than KeyMax bytes is cut or, when empty, treated as one zero byte, so New
// never fails.
func New(key []byte) *Cipher {
	if len(key) == 0 {
		key = []byte{0}
	}
	if len(key) > KeyMax {
		key = key[:KeyMax]
	}
	c := new(Cipher)
	for i := range c.s {
		c.s[i] = byte(i)
	}
	var j uint8
	for i := 0; i < 256; i++ {
		j += c.s[i] + key[i%len(key)]
		c.s[i], c.s[j] = c.s[j], c.s[i]
	}
	return c
}

// XORKeyStream sets dst to src XOR the keystream. dst and src must overlap
// entirely or not at all, and dst must be at least as long as src; extra
// bytes of dst are left alone.
func (c *Cipher) XORKeyStream(dst, src []byte) {
	if len(dst) < len(src) {
		src = src[:len(dst)]
	}
	i, j := c.i, c.j
	s := &c.s
	for k, b := range src {
		i++
		j += s[i]
		s[i], s[j] = s[j], s[i]
		dst[k] = b ^ s[s[i]+s[j]]
	}
	c.i, c.j = i, j
}
