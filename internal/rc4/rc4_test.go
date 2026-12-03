package rc4

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// Vectors from RFC 6229 (key 0102030405, offset 0) and the classic "Key"/"Plaintext" example.
func TestVectors(t *testing.T) {
	tests := []struct{ key, plain, want string }{
		{"4b6579", "506c61696e74657874", "bbf316e8d940af0ad3"},
		{"0102030405", "0000000000000000", "b2396305f03dc027"},
		{"0102030405060708090a0b0c0d0e0f10", "00000000", "9ac7cc9a"},
	}
	for _, tc := range tests {
		key, _ := hex.DecodeString(tc.key)
		plain, _ := hex.DecodeString(tc.plain)
		out := make([]byte, len(plain))
		New(key).XORKeyStream(out, plain)
		if got := hex.EncodeToString(out); got != tc.want {
			t.Errorf("key %s: got %s, want %s", tc.key, got, tc.want)
		}
	}
}

func TestChunksAndInPlace(t *testing.T) {
	key := []byte("chunked")
	msg := bytes.Repeat([]byte("abcdefghij"), 50)
	whole := make([]byte, len(msg))
	New(key).XORKeyStream(whole, msg)
	c := New(key)
	parts := append([]byte(nil), msg...)
	c.XORKeyStream(parts[:7], parts[:7])
	c.XORKeyStream(parts[7:], parts[7:])
	if !bytes.Equal(parts, whole) {
		t.Fatal("split or in-place use changed the keystream")
	}
}

func TestOddKeys(t *testing.T) {
	New(nil).XORKeyStream(make([]byte, 4), make([]byte, 4))
	New(make([]byte, 1000)).XORKeyStream(make([]byte, 4), make([]byte, 8))
}

func FuzzCipher(f *testing.F) {
	f.Add([]byte("Key"), []byte("Plaintext"))
	f.Fuzz(func(t *testing.T, key, data []byte) {
		enc := make([]byte, len(data))
		New(key).XORKeyStream(enc, data)
		dec := make([]byte, len(data))
		New(key).XORKeyStream(dec, enc)
		if !bytes.Equal(dec, data) {
			t.Fatal("RC4 is not its own inverse")
		}
	})
}
