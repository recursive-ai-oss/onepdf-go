// Command gen writes the benchmark inputs into a directory.
//
//	go run ./cmd/gen -out inputs
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/bench/internal/gen"
	"recursiveai.org/go/onepdf/sign"
)

func main() {
	out := flag.String("out", "inputs", "output directory")
	flag.Parse()
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	write := func(name string, data []byte) {
		if name != "broken.pdf" && !strings.HasPrefix(name, "aes256") && !strings.HasPrefix(name, "signed") && !strings.HasSuffix(name, ".der") {
			data = compress(data)
		}
		if err := os.WriteFile(filepath.Join(*out, name), data, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	small := gen.TextDoc(1, 40, 1)
	write("small.pdf", small.PDF)
	write("broken.pdf", gen.Broken(compress(gen.TextDoc(3, 40, 2).PDF)))
	write("pages1000.pdf", gen.TextDoc(1000, 3, 3).PDF)
	text300 := compress(gen.TextDoc(300, 40, 4).PDF)
	write("text300.pdf", text300)
	write("aes256.pdf", encrypt(text300))
	write("metadata.pdf", gen.TextDocMeta(300, 40, 4).PDF)
	signed, cert := signed(text300)
	write("signed.pdf", signed)
	write("signer.der", cert)
	cjk, _ := gen.CJK(100, 40, 5)
	write("cjk.pdf", cjk)
	write("vector.pdf", gen.VectorPage(5000))
	write("textpage.pdf", gen.TextPage())
	write("form.pdf", gen.Form(100))
	for i := 0; i < 100; i++ {
		write(fmt.Sprintf("part%03d.pdf", i), gen.TextDoc(3, 10, uint32(100+i)).PDF)
	}
}

// encrypt writes doc with AES-256 and an empty user password, so every reader
// under test can open it without a prompt.
func encrypt(doc []byte) []byte {
	d, err := onepdf.OpenBytes(doc)
	if err != nil {
		panic(err)
	}
	var out bytes.Buffer
	if err := d.Save(&out, onepdf.WithDocumentID([]byte("onepdf-bench-id-01")), onepdf.WithEncryption(onepdf.CipherAES256, "", "owner")); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// signed signs doc with a leaf certificate issued by a throwaway root and
// returns the signed file and the root (DER), which the C# reference trusts.
func signed(doc []byte) ([]byte, []byte) {
	rootKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	now := time.Now()
	rootTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Bench Root"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(30 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTpl, rootTpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		panic(err)
	}
	root, _ := x509.ParseCertificate(rootDER)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	leafTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "Bench Signer"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, root, &key.PublicKey, rootKey)
	if err != nil {
		panic(err)
	}
	leaf, _ := x509.ParseCertificate(leafDER)
	d, err := onepdf.OpenBytes(doc, onepdf.WithEditing())
	if err != nil {
		panic(err)
	}
	cred, err := sign.NewCredential(leaf, key, root)
	if err != nil {
		panic(err)
	}
	var out bytes.Buffer
	if _, err := sign.Sign(d, &out, cred); err != nil {
		panic(err)
	}
	d2, err := onepdf.OpenBytes(out.Bytes())
	if err != nil {
		panic(err)
	}
	if rep, err := sign.Verify(d2, sign.WithTrustAnchors(root)); err != nil || !rep.AllValid() {
		panic(fmt.Sprint("generated signature does not verify: ", err))
	}
	return out.Bytes(), rootDER
}

// compress rewrites doc with every stream Flate-compressed, as real files are.
func compress(doc []byte) []byte {
	d, err := onepdf.OpenBytes(doc, onepdf.WithEditing())
	if err != nil {
		panic(err)
	}
	var out bytes.Buffer
	if err := d.Save(&out, onepdf.WithCompressedStreams(true), onepdf.WithDocumentID([]byte("onepdf-bench-id-01"))); err != nil {
		panic(err)
	}
	return out.Bytes()
}
