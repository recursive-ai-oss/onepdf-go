package sign_test

import (
	"bytes"
	"crypto/x509"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

// blankField adds a signature field without area whose appearance is object 101.
func blankField(t *testing.T, p *laterPKI, signed []byte, name, ap string, more map[int]string, want string) {
	t.Helper()
	objs := map[int]string{added: "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Sig/T(X)/AP<</N 101 0 R>>>>", 101: ap}
	maps.Copy(objs, more)
	p.want(t, name, 0, update(t, signed, appended(t, signed, false, objs)), want)
}

// TestAppearanceIsForm: some viewers draw an image that stands where an
// appearance should, so every judged appearance is a form.
func TestAppearanceIsForm(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(formBase(), nil), 0)
	for _, c := range []struct{ name, subtype, want string }{
		{"form", "/Subtype/Form", vAllowed},
		{"absent", "", vAllowed},
		{"image", "/Subtype/Image", vUnchecked},
		{"postscript", "/Subtype/PS", vUnchecked},
		{"not-a-name", "/Subtype(Form)", vUnchecked},
	} {
		ap := stream("/Type/XObject/BBox[0 0 100 14]"+c.subtype, "% nothing")
		t.Run("added-"+c.name, func(t *testing.T) { blankField(t, p, signed, "form-added-"+c.name, ap, nil, c.want) })
		t.Run("fill-"+c.name, func(t *testing.T) {
			final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(x)/AP<</N 101 0 R>>"), 101: ap}})
			p.want(t, "form-fill-"+c.name, 0, final, c.want)
		})
	}
}

// TestFillStreams: a fill's appearance is streams, or a viewer builds its own
// drawing from the value.
func TestFillStreams(t *testing.T) {
	p := newLaterPKI(t)
	objs := formBase()
	objs[fEmpty] = widget(10, "/FT/Tx/T(Name)/AP<</N 40 0 R>>")
	objs[40] = sizedForm("", "")
	signed := p.sign(t, buildBase(objs, nil), 0)
	for _, c := range []struct{ name, ap, want string }{
		{"normal", "/AP<</N 105 0 R>>", vAllowed},
		{"normal-and-down", "/AP<</N 105 0 R/D 105 0 R>>", vAllowed},
		{"empty", "/AP<<>>", vUnchecked},
		{"down-only", "/AP<</D 105 0 R>>", vUnchecked},
		{"states", "/AP<</N<</Yes 105 0 R>>>>", vUnchecked},
		{"other-entry", "/AP<</N 105 0 R/R 42>>", vUnchecked},
		{"down-states", "/AP<</N 105 0 R/D<</On 105 0 R>>>>", vUnchecked},
		{"removed", "", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(x)"+c.ap), 105: textAP("x")}})
			p.want(t, "streams-"+c.name, 0, final, c.want)
		})
	}
}

// TestDrawnFormStorage: a form that an appearance draws is stored as plainly as
// the appearance itself.
func TestDrawnFormStorage(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	outer := sizedForm("/Resources<</XObject<</Fm 103 0 R>>>>", "/Fm Do")
	for _, c := range []struct{ name, form, want string }{
		{"plain", sizedForm("", ""), vAllowed},
		{"external", sizedForm("/F (x)", ""), vUnchecked},
		{"short-parameter-key", sizedForm("/DP<<>>", ""), vUnchecked},
		{"other-filter", sizedForm("/Filter/ASCIIHexDecode", "6E>"), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			blankField(t, p, signed, "drawn-"+c.name, outer, map[int]string{103: c.form}, c.want)
		})
	}
}

// TestAppearanceSize: an appearance that decodes to more than 1 MiB is not read.
func TestAppearanceSize(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	spaces := func(n int) string { return strings.Repeat(" ", n) }
	outer := sizedForm("/Resources<</XObject<</Fm 103 0 R>>>>", "/Fm Do")
	for _, c := range []struct {
		name, ap, form, want string
	}{
		{"at-the-limit", sizedForm("", spaces(1<<20)), "", vAllowed},
		{"over", sizedForm("", spaces(1<<20+1)), "", vUnchecked},
		{"compressed-at-the-limit", sizedForm("/Filter/FlateDecode", deflate(t, spaces(1<<20))), "", vAllowed},
		{"compressed-over", sizedForm("/Filter/FlateDecode", deflate(t, spaces(1<<20+1))), "", vUnchecked},
		{"drawn-form-over", outer, sizedForm("/Filter/FlateDecode", deflate(t, spaces(1<<20+1))), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			var more map[int]string
			if c.form != "" {
				more = map[int]string{103: c.form}
			}
			blankField(t, p, signed, "size-"+c.name, c.ap, more, c.want)
		})
	}
}

// TestUpdateNumbers: a number in an update is written so that readers agree on
// what it says.
func TestUpdateNumbers(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	for _, c := range []struct{ name, value, want string }{
		{"plain", "[+1.5 -.5 4. 007 1 0 R]", vAllowed},
		{"minus-inside", "100-1000000", vUnknown},
		{"two-points", "1.2.3", vUnknown},
		{"other-bytes", "100#FF", vUnknown},
		{"two-signs", "[--1]", vUnknown},
		{"exponent", "[1e20]", vUnknown},
		{"reference-generation", "[1 0-1 R]", vUnknown},
		{"longest", longNumber("0.", 32), vAllowed},
		{"too-long", longNumber("0.", 33), vUnknown},
		{"long-integer", longNumber("", 33), vUnknown},
		{"long-reference", "[" + longNumber("", 33) + " 0 R]", vUnknown},
		{"long-reference-generation", "[1 " + strings.Repeat("0", 33) + " R]", vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			final := update(t, signed, revision{objs: map[int]string{7: "<</Title(Paid)/N " + c.value + ">>"}})
			p.want(t, "number-"+c.name, 0, final, c.want)
		})
	}
}

// longNumber is prefix padded with zeros to n bytes, ending in 1.
func longNumber(prefix string, n int) string {
	return prefix + strings.Repeat("0", n-len(prefix)-1) + "1"
}

// TestUpdateNumbersElsewhere: the bound holds wherever an update has a number.
func TestUpdateNumbersElsewhere(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	for _, c := range []struct {
		name, number, want string
	}{{"short", "1", vAllowed}, {"long", longNumber("", 33), vUnknown}} {
		t.Run(c.name, func(t *testing.T) {
			info := "<</Title(Paid)>>"
			trailer := update(t, signed, revision{objs: map[int]string{7: info}, trailer: map[string]string{"Extra": c.number}})
			p.want(t, "trailer-number-"+c.name, 0, trailer, c.want)
			u := newAppendix(signed)
			u.put(7, 0, "", "<</Title(Paid)/More 32 0 R>>", 0)
			u.objectStream(30, 0, map[int]string{32: "<</N " + c.number + ">>"})
			p.want(t, "member-number-"+c.name, 0, u.stream(t, signed, 31, 0), c.want)

			// The generation in an object header, the offset after startxref and
			// a number of a subsection line, each padded to the same length.
			final := update(t, signed, revision{objs: map[int]string{7: info}})
			tail := string(final[len(signed):])
			pad := func(s string) string { return strings.Repeat("0", max(len(c.number), len(s))-len(s)) + s }
			at := strings.LastIndex(tail, "startxref\n") + len("startxref\n")
			end := at + strings.IndexByte(tail[at:], '\n')
			for where, changed := range map[string]string{
				"header":     strings.Replace(tail, "7 0 obj", "7 "+pad("0")+" obj", 1),
				"startxref":  tail[:at] + pad(tail[at:end]) + tail[end:],
				"subsection": strings.Replace(tail, "xref\n", "xref\n"+pad("0")+" 0\n", 1),
			} {
				p.want(t, where+"-number-"+c.name, 0, append(slices.Clone(signed), changed...), c.want)
			}
		})
	}
}

// TestMarkupBeforeLaterSignature: with unchecked content allowed, markup after
// an approval signature gets the same answer whether or not a signature follows.
func TestMarkupBeforeLaterSignature(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	marked := update(t, signed, appended(t, signed, false, map[int]string{added: markup("Highlight", "/C[1 1 0]"+line(96, 16))}))
	doc, err := onepdf.OpenBytes(marked, onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var again bytes.Buffer
	if _, err := sign.Sign(doc, &again, p.cred, sign.WithSigningTime(laterEpoch), sign.WithFieldName("Second")); err != nil {
		t.Fatal(err)
	}
	if doc, err = onepdf.OpenBytes(marked, onepdf.WithEditing()); err != nil {
		t.Fatal(err)
	}
	var stamped bytes.Buffer
	authority := issue(t, "Authority", x509.KeyUsageDigitalSignature, x509.ExtKeyUsageTimeStamping)
	if _, err := sign.AddDocumentTimestamp(doc, &stamped, stamper(t, authority, laterEpoch, false)); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string][]byte{"alone": marked, "followed": again.Bytes(), "stamped": stamped.Bytes()} {
		rep, err := sign.Verify(mustOpen(t, file), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)), sign.WithUncheckedContentAllowed())
		if err != nil {
			t.Fatal(err)
		}
		v := rep.Signatures[0]
		listed := false
		for _, c := range v.Changes {
			listed = listed || c.Unchecked && c.Allowed
		}
		if v.Coverage != sign.CoverageAllowedChanges || !v.IsValid || !listed {
			t.Errorf("%s: coverage %v, valid %v, changes %+v, warnings %q", name, v.Coverage, v.IsValid, v.Changes, v.Warnings)
		}
	}
}

// TestButtonsNeverFilled: any change to the value or state of a check box or
// radio button is not confirmed, and the option accepts it. A push button and a
// read-only box keep their answers.
func TestButtonsNeverFilled(t *testing.T) {
	p := newLaterPKI(t)
	look := stream("/Type/XObject/Subtype/Form/BBox[0 0 14 14]", "0 0 9 9 re f")
	const aps = "/AP<</N<</Off 101 0 R/Yes 101 0 R>>>>"
	changes := []struct{ name, fromV, fromAS, toV, toAS string }{
		{"value-only", "/V/Off", "/AS/Off", "/V/Yes", "/AS/Off"},
		{"state-only", "/V/Off", "/AS/Off", "/V/Off", "/AS/Yes"},
		{"both", "/V/Off", "/AS/Off", "/V/Yes", "/AS/Yes"},
		{"state-dropped", "/V/Off", "/AS/Off", "/V/Off", ""},
		{"value-removed", "/V/Off", "/AS/Off", "", "/AS/Off"},
		{"missing-state", "/V/Off", "/AS/Off", "/V/Off", "/AS/No"},
		{"back-to-off", "/V/Yes", "/AS/Yes", "/V/Off", "/AS/Off"},
	}
	for _, kind := range []struct{ name, flags, want string }{
		{"check-box", "", vUnchecked},
		{"radio", "/Ff 32768", vUnchecked},
		{"read-only", "/Ff 1", vDisallowed},
		{"push-button", "/Ff 65536", ""},
	} {
		for _, split := range []bool{false, true} {
			for _, c := range changes {
				want := kind.want
				if want == "" {
					// A push button may not look different, and has no state to fill.
					if c.fromAS == c.toAS {
						continue
					}
					want = vDisallowed
				}
				if kind.name == "read-only" && c.name == "missing-state" {
					continue
				}
				button := "/FT/Btn/T(Agree)" + kind.flags
				objects := func(v, as string) map[int]string {
					if !split {
						return map[int]string{fCheck: widget(50, button+v+as+aps)}
					}
					return map[int]string{
						fCheck: "<<" + button + v + "/Kids[29 0 R]>>",
						29:     widget(50, "/Parent "+fmt.Sprint(fCheck)+" 0 R"+as+aps),
					}
				}
				name := kind.name + "-" + c.name
				if split {
					name += "-split"
				}
				t.Run(name, func(t *testing.T) {
					objs := formBase()
					if split {
						objs[3] = strings.Replace(objs[3], fmt.Sprint(fCheck)+" 0 R", "29 0 R", 1)
					}
					maps.Copy(objs, objects(c.fromV, c.fromAS))
					objs[101] = look
					final := update(t, p.sign(t, buildBase(objs, nil), 0), revision{objs: objects(c.toV, c.toAS)})
					p.want(t, name, 0, final, want)
					if want != vUnchecked {
						return
					}
					rep, err := sign.Verify(mustOpen(t, final), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)), sign.WithUncheckedContentAllowed())
					if err != nil {
						t.Fatal(err)
					}
					if v := rep.Signatures[0]; v.Coverage != sign.CoverageAllowedChanges || !v.IsValid {
						t.Errorf("with the option: %v, valid %v: %+v", v.Coverage, v.IsValid, v.Changes)
					}
				})
			}
		}
	}
}
