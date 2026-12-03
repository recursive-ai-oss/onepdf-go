package sign

import (
	"crypto"
	"crypto/rand"
	"io"
	"math/big"
	"runtime"
	"sync"
	"weak"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/der"
)

var randReader io.Reader = rand.Reader

// ecdsaDER encodes an Ecdsa-Sig-Value (RFC 3279 2.2.3).
func ecdsaDER(r, s *big.Int) []byte {
	return der.NewSequence(der.NewBigInt(r), der.NewBigInt(s))
}

// usedDocs remembers the documents a signing call has started on. A signing call
// leaves its objects in the editable document, so a second call on the same
// document would sign a file that no longer matches the bytes on disk.
var usedDocs = struct {
	mu sync.Mutex
	m  map[weak.Pointer[onepdf.Document]]struct{}
}{m: map[weak.Pointer[onepdf.Document]]struct{}{}}

// markUsed records doc and reports whether it was already marked.
func markUsed(doc *onepdf.Document) (already bool) {
	key := weak.Make(doc)
	usedDocs.mu.Lock()
	defer usedDocs.mu.Unlock()
	if _, ok := usedDocs.m[key]; ok {
		return true
	}
	usedDocs.m[key] = struct{}{}
	runtime.AddCleanup(doc, func(k weak.Pointer[onepdf.Document]) {
		usedDocs.mu.Lock()
		delete(usedDocs.m, k)
		usedDocs.mu.Unlock()
	}, key)
	return false
}

func isUsed(doc *onepdf.Document) bool {
	usedDocs.mu.Lock()
	defer usedDocs.mu.Unlock()
	_, ok := usedDocs.m[weak.Make(doc)]
	return ok
}

// supportedHash reports whether signatures can be written with h.
func supportedHash(h crypto.Hash) bool {
	return h == crypto.SHA256 || h == crypto.SHA384 || h == crypto.SHA512
}
