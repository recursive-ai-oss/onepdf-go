package onepdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
)

var testID = []byte("0123456789abcdef")

// encSpec says how encFile protects a document.
type encSpec struct {
	rev          int // 3 (RC4-128), 4 (AESV2) or 5 (AES-256)
	user, owner  string
	encMeta      bool
	perms        int32
	damagePerms  bool
	noID         bool
	identityStms bool
}

func xor(b []byte, v byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ v
	}
	return out
}

func padTo32(s string) []byte {
	out := append([]byte(s), padding[:]...)
	return out[:32]
}

func rc4Run(key, data []byte) []byte {
	c, _ := rc4.NewCipher(key)
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

func cbcEncrypt(key, iv, plain []byte, pad bool) []byte {
	if pad {
		n := 16 - len(plain)%16
		plain = append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(n)}, n)...)
	}
	blk, _ := aes.NewCipher(key)
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(out, plain)
	return out
}

// encFile writes a one-page file with an info dictionary string, a content
// stream, an XMP stream and an /Encrypt dictionary, protected as spec says. It
// is written from the algorithms of ISO 32000-2 7.6.4 with the standard
// library's RC4 and AES, independent of the reader.
func encFile(t *testing.T, s encSpec) []byte {
	t.Helper()
	p := uint32(s.perms)
	var pb [4]byte
	binary.LittleEndian.PutUint32(pb[:], p)
	var fileKey, oval, uval, oe, ue, permsB []byte
	var objKey func(num int, aes bool) []byte
	if s.rev <= 4 {
		ok := md5.Sum(padTo32(s.owner))
		ob := ok[:]
		for i := 0; i < 50; i++ {
			x := md5.Sum(ob)
			ob = x[:]
		}
		oval = padTo32(s.user)
		for i := 0; i < 20; i++ {
			oval = rc4Run(xor(ob[:16], byte(i)), oval)
		}
		h := md5.New()
		h.Write(padTo32(s.user))
		h.Write(oval)
		h.Write(pb[:])
		if !s.noID {
			h.Write(testID)
		}
		if s.rev == 4 && !s.encMeta {
			h.Write([]byte{255, 255, 255, 255})
		}
		fk := h.Sum(nil)
		for i := 0; i < 50; i++ {
			x := md5.Sum(fk[:16])
			fk = x[:]
		}
		fileKey = fk[:16]
		hh := md5.New()
		hh.Write(padding[:])
		if !s.noID {
			hh.Write(testID)
		}
		u := hh.Sum(nil)
		for i := 0; i < 20; i++ {
			u = rc4Run(xor(fileKey, byte(i)), u)
		}
		uval = append(u, make([]byte, 16)...)
		objKey = func(num int, isAES bool) []byte {
			b := append(append([]byte(nil), fileKey...), byte(num), byte(num>>8), byte(num>>16), 0, 0)
			if isAES {
				b = append(b, "sAlT"...)
			}
			x := md5.Sum(b)
			return x[:16]
		}
	} else {
		fileKey = bytes.Repeat([]byte{0x42}, 32)
		vs, ks := []byte("vsalt123"), []byte("ksalt456")
		sum := func(parts ...[]byte) []byte {
			h := sha256.New()
			for _, p := range parts {
				h.Write(p)
			}
			return h.Sum(nil)
		}
		uh := sum([]byte(s.user), vs)
		uval = append(append(uh, vs...), ks...)
		ue = cbcEncrypt(sum([]byte(s.user), ks), make([]byte, 16), fileKey, false)
		ovs, oks := []byte("ovsalt12"), []byte("oksalt34")
		oh := sum([]byte(s.owner), ovs, uval)
		oval = append(append(oh, ovs...), oks...)
		oe = cbcEncrypt(sum([]byte(s.owner), oks, uval), make([]byte, 16), fileKey, false)
		pl := make([]byte, 16)
		copy(pl, pb[:])
		pl[4], pl[5], pl[6], pl[7] = 255, 255, 255, 255
		pl[8] = 'F'
		if s.encMeta {
			pl[8] = 'T'
		}
		copy(pl[9:], "adb")
		if s.damagePerms {
			pl[9] = 'x'
		}
		blk, _ := aes.NewCipher(fileKey)
		permsB = make([]byte, 16)
		blk.Encrypt(permsB, pl)
	}
	enc := func(num int, data []byte) []byte {
		switch s.rev {
		case 3:
			return rc4Run(objKey(num, false), data)
		case 4:
			iv := bytes.Repeat([]byte{byte(num)}, 16)
			return append(iv, cbcEncrypt(objKey(num, true), iv, data, true)...)
		}
		iv := bytes.Repeat([]byte{byte(num)}, 16)
		return append(iv, cbcEncrypt(fileKey, iv, data, true)...)
	}
	hex := func(b []byte) string { return fmt.Sprintf("<%x>", b) }

	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R/Metadata 6 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Contents 4 0 R>>")
	content := []byte("BT /F1 12 Tf (secret) Tj ET")
	if s.identityStms {
		offs[4] = b.stream(4, "", content)
	} else {
		offs[4] = b.stream(4, "", enc(4, content))
	}
	offs[5] = b.obj(5, 0, "<</Title "+hex(enc(5, []byte("Hidden title")))+">>")
	xmp := []byte("<x:xmpmeta>metadata</x:xmpmeta>")
	if s.encMeta {
		offs[6] = b.stream(6, "/Type /Metadata/Subtype /XML", enc(6, xmp))
	} else {
		offs[6] = b.stream(6, "/Type /Metadata/Subtype /XML", xmp)
	}
	var d string
	switch s.rev {
	case 3:
		d = "/Filter /Standard/V 2/R 3/Length 128"
	case 4:
		d = "/Filter /Standard/V 4/R 4/Length 128/CF <</StdCF <</CFM /AESV2/AuthEvent /DocOpen/Length 16>>>>/StmF /StdCF/StrF /StdCF"
	default:
		d = "/Filter /Standard/V 5/R 5/CF <</StdCF <</CFM /AESV3/AuthEvent /DocOpen/Length 32>>>>/StmF /StdCF/StrF /StdCF/OE " + hex(oe) + "/UE " + hex(ue) + "/Perms " + hex(permsB)
	}
	if s.identityStms {
		d = "/Filter /Standard/V 4/R 4/Length 128/CF <</StdCF <</CFM /AESV2/Length 16>>>>/StmF /Identity/StrF /StdCF"
	}
	if s.rev >= 4 && !s.encMeta {
		d += "/EncryptMetadata false"
	}
	offs[7] = b.obj(7, 0, fmt.Sprintf("<<%s/O %s/U %s/P %d>>", d, hex(oval), hex(uval), s.perms))
	tr := "/Size 8/Root 1 0 R/Info 5 0 R/Encrypt 7 0 R"
	if !s.noID {
		tr += fmt.Sprintf("/ID [%s %s]", hex(testID), hex(testID))
	}
	b.table(offs, tr)
	return b.bytes()
}

func TestDecryptRoundTrip(t *testing.T) {
	cases := []struct {
		name   string
		spec   encSpec
		cipher Cipher
		bits   int
	}{
		{"rc4-128", encSpec{rev: 3, user: "u", owner: "o", encMeta: true, perms: -3904}, CipherRC4, 128},
		{"rc4-128 empty user", encSpec{rev: 3, user: "", owner: "o", encMeta: true, perms: -4}, CipherRC4, 128},
		{"aes-128", encSpec{rev: 4, user: "u", owner: "o", encMeta: true, perms: -1852}, CipherAES128, 128},
		{"aes-128 clear metadata", encSpec{rev: 4, user: "u", owner: "o", encMeta: false, perms: -4}, CipherAES128, 128},
		{"aes-256 r5", encSpec{rev: 5, user: "u", owner: "o", encMeta: true, perms: -4}, CipherAES256, 256},
		{"aes-256 r5 clear metadata", encSpec{rev: 5, user: "u", owner: "o", encMeta: false, perms: -4}, CipherAES256, 256},
		{"aes-256 r5 empty user", encSpec{rev: 5, user: "", owner: "o", encMeta: true, perms: -4}, CipherAES256, 256},
		{"no /ID", encSpec{rev: 3, user: "u", owner: "o", encMeta: true, perms: -4, noID: true}, CipherRC4, 128},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := encFile(t, tc.spec)
			if _, err := OpenBytes(data); tc.spec.user != "" && !errors.Is(err, ErrPassword) {
				t.Fatalf("no password: got %v, want ErrPassword", err)
			}
			// The empty password is always tried after the given one, so a
			// file with an empty user password opens whatever is given.
			doc, err := OpenBytes(data, WithPassword("wrong"))
			if tc.spec.user == "" {
				if err != nil || doc.Access() != AccessUser {
					t.Fatalf("wrong password, empty user password: %v", err)
				}
			} else if !errors.Is(err, ErrPassword) {
				t.Fatalf("wrong password: got %v, want ErrPassword", err)
			}
			for _, pw := range []struct {
				pw     string
				access Access
			}{{tc.spec.user, AccessUser}, {tc.spec.owner, AccessOwner}} {
				doc, err := OpenBytes(data, WithPassword(pw.pw))
				if err != nil {
					t.Fatalf("password %q: %v", pw.pw, err)
				}
				if doc.Access() != pw.access {
					t.Errorf("password %q: access %v, want %v", pw.pw, doc.Access(), pw.access)
				}
				info, ok := doc.Encryption()
				if !ok || info.Cipher != tc.cipher || info.KeyBits != tc.bits || info.EncryptMetadata != tc.spec.encMeta || info.RawPermissions != tc.spec.perms {
					t.Errorf("encryption info %+v", info)
				}
				if tc.spec.rev == 5 && !(info.HasPerms && info.PermsValid) {
					t.Errorf("/Perms should be valid: %+v", info)
				}
				if !doc.Permissions().Has(PermPrint) != (tc.spec.perms&4 == 0) {
					t.Errorf("print flag disagrees with /P %d", tc.spec.perms)
				}
				obj, _ := doc.Object(4)
				raw, err := obj.(*Stream).Raw()
				if err != nil || string(raw) != "BT /F1 12 Tf (secret) Tj ET" {
					t.Errorf("content stream %q, %v", raw, err)
				}
				info5, _ := doc.Object(5)
				if title, _ := info5.(*Dict).String("Title"); title != "Hidden title" {
					t.Errorf("title %q", title)
				}
				meta, _ := doc.Object(6)
				mraw, _ := meta.(*Stream).Raw()
				if string(mraw) != "<x:xmpmeta>metadata</x:xmpmeta>" {
					t.Errorf("metadata %q", mraw)
				}
			}
		})
	}
}

func TestDecryptPermsDamaged(t *testing.T) {
	data := encFile(t, encSpec{rev: 5, user: "u", owner: "o", encMeta: true, perms: -4, damagePerms: true})
	doc, err := OpenBytes(data, WithPassword("u"))
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := doc.Encryption(); !info.HasPerms || info.PermsValid {
		t.Errorf("damaged /Perms should open and be reported invalid: %+v", info)
	}
}

func TestDecryptIdentityStreams(t *testing.T) {
	data := encFile(t, encSpec{rev: 4, user: "", owner: "o", encMeta: true, perms: -4, identityStms: true, noID: false})
	doc, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	obj, _ := doc.Object(4)
	if raw, _ := obj.(*Stream).Raw(); string(raw) != "BT /F1 12 Tf (secret) Tj ET" {
		t.Errorf("an Identity stream filter must leave the stream alone: %q", raw)
	}
}

func TestUnencryptedAccess(t *testing.T) {
	doc, err := OpenBytes(minimalPDF())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Encryption(); ok || doc.Access() != AccessOwner || !doc.Permissions().Has(PermPrint|PermCopy) {
		t.Error("an unencrypted document has no restrictions")
	}
}

func TestDecryptRefusals(t *testing.T) {
	base := encFile(t, encSpec{rev: 3, user: "", owner: "o", encMeta: true, perms: -4})
	for name, edit := range map[string][2]string{
		"unknown handler": {"/Filter /Standard", "/Filter /Standarx"},
		"unknown version": {"/V 2", "/V 9"},
		"unknown rev":     {"/R 3", "/R 9"},
		"bad key length":  {"/Length 128", "/Length 129"},
		"no /P":           {"/P -4", "/Q -4"},
	} {
		data := bytes.Replace(base, []byte(edit[0]), []byte(edit[1]), 1)
		if bytes.Equal(data, base) {
			t.Fatalf("%s: edit did not apply", name)
		}
		if _, err := OpenBytes(data); !errors.Is(err, ErrEncryption) {
			t.Errorf("%s: got %v, want ErrEncryption", name, err)
		}
	}
}

// A file with a truncated /O or /U must be refused, not read past its end.
func TestDecryptShortEntries(t *testing.T) {
	for rev := 3; rev <= 5; rev++ {
		base := encFile(t, encSpec{rev: rev, user: "", owner: "o", encMeta: true, perms: -4})
		i := bytes.Index(base, []byte("/U <"))
		if i < 0 {
			t.Fatal("no /U")
		}
		// Blank the last 10 bytes of /U: spaces inside a hex string are ignored, and offsets stay put.
		data := append([]byte(nil), base...)
		j := i + 4 + bytes.IndexByte(base[i+4:], '>')
		copy(data[j-20:j], bytes.Repeat([]byte{' '}, 20))
		if _, err := OpenBytes(data); !errors.Is(err, ErrEncryption) {
			t.Errorf("rev %d: got %v, want ErrEncryption", rev, err)
		}
	}
}

func FuzzAuthenticate(f *testing.F) {
	f.Add(3, 16, []byte("o"), []byte("u"), []byte("oe"), []byte("ue"), []byte("id"), "pw")
	f.Add(6, 16, bytes.Repeat([]byte{1}, 48), bytes.Repeat([]byte{2}, 48), bytes.Repeat([]byte{3}, 32), bytes.Repeat([]byte{4}, 32), []byte("id"), "")
	f.Fuzz(func(t *testing.T, r, keyLen int, o, u, oe, ue, id []byte, pw string) {
		if r < 2 || r > 6 {
			return
		}
		p := &encParams{v: 4, r: r, keyLen: 5 + (keyLen&0x7fff)%12, o: o, u: u, oe: oe, ue: ue, id: id, encMeta: true}
		if r >= 5 {
			p.v = 5
			if len(o) < 48 || len(u) < 48 {
				return
			}
		} else if len(o) < 32 || len(u) < 32 {
			return
		}
		k1, a1, e1 := authenticate(p, pw)
		k2, a2, e2 := authenticate(p, pw)
		if !bytes.Equal(k1, k2) || a1 != a2 || (e1 == nil) != (e2 == nil) {
			t.Fatal("authenticate is not deterministic")
		}
		permsValid(p, k1)
	})
}

func FuzzAESCBCDecrypt(f *testing.F) {
	f.Add(bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 48))
	f.Fuzz(func(t *testing.T, key, data []byte) {
		aesCBCDecrypt(key, data)
	})
}

func BenchmarkOpenAES256(b *testing.B) {
	t := &testing.T{}
	data := encFile(t, encSpec{rev: 5, user: "u", owner: "o", encMeta: true, perms: -4})
	b.ReportAllocs()
	for b.Loop() {
		doc, err := OpenBytes(data, WithPassword("u"))
		if err != nil {
			b.Fatal(err)
		}
		obj, _ := doc.Object(4)
		if _, err := obj.(*Stream).Decode(); err != nil {
			b.Fatal(err)
		}
	}
}

func ExampleWithPassword() {
	data := encFile(&testing.T{}, encSpec{rev: 4, user: "reader", owner: "boss", encMeta: true, perms: -3904})

	_, err := OpenBytes(data)
	fmt.Println("no password:", errors.Is(err, ErrPassword))

	doc, err := OpenBytes(data, WithPassword("reader"))
	if err != nil {
		fmt.Println(err)
		return
	}
	info, _ := doc.Encryption()
	fmt.Println("access:", doc.Access(), info.Cipher, info.KeyBits)
	// Permissions are data; nothing here is enforced.
	fmt.Println("may print:", doc.Permissions().Has(PermPrint))

	doc, _ = OpenBytes(data, WithPassword("boss"))
	fmt.Println("access:", doc.Access())
	// Output:
	// no password: true
	// access: user aes128 128
	// may print: false
	// access: owner
}
