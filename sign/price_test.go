package sign

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"math/big"
	"net/url"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
	"recursiveai.org/go/onepdf/internal/hook"
)

func meterOf(steps int) *verifier {
	return &verifier{meter: hook.Meter{Left: steps}, cfg: &config{ctx: context.Background()}}
}

// A check with a public key is paid by what the key costs, before it is made.
func TestKeyChecksArePaidByKey(t *testing.T) {
	modulus := func(bits int) *rsa.PublicKey {
		return &rsa.PublicKey{N: new(big.Int).SetBit(big.NewInt(1), bits-1, 1), E: 1<<31 - 1}
	}
	for _, c := range []struct {
		name  string
		price int
		least int
	}{
		{"P-521", checkPrice(&ecdsa.PublicKey{Curve: elliptic.P521()}), 20_000},
		{"P-384", checkPrice(&ecdsa.PublicKey{Curve: elliptic.P384()}), 6_000},
		{"RSA 8192, long exponent", checkPrice(modulus(8192)), 25_000},
		{"RSA 131072, long exponent", checkPrice(modulus(131072)), 7_000_000},
		{"RSA of 2 million bits", checkPrice(modulus(1 << 21)), 1 << 28},
	} {
		if c.price < c.least {
			t.Errorf("%s: %d steps, want at least %d", c.name, c.price, c.least)
		}
	}
}

// The signer's signature and each certificate of the chain are paid for.
func TestSignerCheckIsPaid(t *testing.T) {
	p := newTestPKI(t, false)
	doc := openPDF(t, p.signedPDF(t, signOpts{}))
	m := VerifyMeasured(doc, 0, p.opts()...)
	if got := m.Signatures[0].SignatureCheck; got != CheckValid {
		t.Fatalf("signature check %v", got)
	}
	// Two checks with P-256 keys.
	if m.Spent < 2<<10 {
		t.Errorf("%d steps spent", m.Spent)
	}

	// No check is made without the budget for it, in either format.
	sd, err := cms.Parse(p.buildCMS(t, []byte("data"), nil))
	if err != nil {
		t.Fatal(err)
	}
	si, certs := sd.Signers[0], []*x509.Certificate{p.leaf}
	digest := func(crypto.Hash) ([]byte, error) { return nil, nil }
	if o := meterOf(100).checkSigner(si, certs, digest); o.sig != CheckNotChecked {
		t.Errorf("signer checked without budget: %v", o.sig)
	}
	sd.HasContent, sd.Content = true, []byte("digest")
	out := &Verification{SignatureCheck: CheckNotChecked}
	meterOf(100).verifyLegacySHA1(&Signature{}, out, sd, si, certs)
	if out.SignatureCheck != CheckNotChecked {
		t.Errorf("legacy signature checked without budget: %v", out.SignatureCheck)
	}

	// What is hashed for a check is paid for with it.
	if meterOf(checkPrice(p.leaf.PublicKey)+100).payCheck(p.leaf.PublicKey, 1<<20) {
		t.Error("a megabyte was hashed for nothing")
	}
}

// A certificate listed many times is tried once for each link of a chain, and
// a chain the budget cut short is incomplete, not wrong.
func TestRepeatedCandidates(t *testing.T) {
	p, other := newTestPKI(t, false), newTestPKI(t, false)
	chain := func(steps int, others ...*x509.Certificate) (ChainStatus, int) {
		v := meterOf(steps)
		leaf := *p.leaf
		leaf.AuthorityKeyId = nil
		r := v.buildChain(&leaf, &certPool{others: others}, p.leaf.NotBefore, nil)
		return r.status, steps - v.meter.Left
	}
	_, once := chain(1<<20, other.root)
	if once < 1<<10 {
		t.Errorf("%d steps to try a candidate", once)
	}
	v := meterOf(1 << 20)
	if v.buildChain(p.root, &certPool{}, p.leaf.NotBefore, nil); 1<<20-v.meter.Left < 1<<10 {
		t.Errorf("%d steps to check a root's own signature", 1<<20-v.meter.Left)
	}
	many := make([]*x509.Certificate, 200)
	for i := range many {
		many[i] = other.root
	}
	if _, spent := chain(1<<20, many...); spent != once {
		t.Errorf("%d steps for 200 copies, %d for one", spent, once)
	}
	third := newTestPKI(t, false)
	if status, _ := chain(once, other.root, third.root); status != ChainIncomplete {
		t.Errorf("cut short: chain %v", status)
	}
}

// Certificates are paid for by their bytes before they are parsed and kept.
func TestParsedCertificatesArePaid(t *testing.T) {
	p := newTestPKI(t, false)
	raw := [][]byte{p.leaf.Raw, p.root.Raw}
	v := meterOf(1 << 20)
	if got := v.parseCerts(raw); len(got) != 2 {
		t.Fatalf("%d certificates", len(got))
	}
	if spent := 1<<20 - v.meter.Left; spent < 4*(len(raw[0])+len(raw[1])) {
		t.Errorf("%d steps for %d bytes", spent, len(raw[0])+len(raw[1]))
	}
	if got := meterOf(4 * len(raw[0])).parseCerts(raw); len(got) != 1 {
		t.Errorf("%d certificates with the budget for one", len(got))
	}
	// A URI takes far more memory than its bytes, and is paid for by itself.
	named := &x509.Certificate{SerialNumber: big.NewInt(1)}
	for range 1000 {
		named.URIs = append(named.URIs, &url.URL{Path: "a"})
	}
	der, err := x509.CreateCertificate(rand.Reader, named, p.root, p.leaf.PublicKey, p.rootKey)
	if err != nil {
		t.Fatal(err)
	}
	v = meterOf(1 << 20)
	v.parseCerts([][]byte{der})
	if spent := 1<<20 - v.meter.Left; spent < 4*len(der)+20_000 {
		t.Errorf("%d steps for %d bytes and 1000 URIs", spent, len(der))
	}
}

// The certification level of a revision is read once for a report.
func TestDocMDPReadOnce(t *testing.T) {
	file := "%PDF-1.7\n1 0 obj\n<</Type/Catalog/Perms 2 0 R>>\nendobj\n" +
		"2 0 obj\n<</X[" + strings.Repeat(" 1", 10000) + "]>>\nendobj\ntrailer\n<</Root 1 0 R>>\n"
	doc, err := onepdf.OpenBytes([]byte(file), onepdf.WithObjectCacheBytes(1))
	if err != nil {
		t.Fatal(err)
	}
	v := meterOf(1 << 20)
	v.doc = doc
	v.docMDPAt(0)
	if n := testing.AllocsPerRun(5, func() { v.docMDPAt(0) }); n != 0 {
		t.Errorf("%v allocations to read it again", n)
	}
}
