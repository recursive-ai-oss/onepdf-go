package onepdf

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// concurrentFixture is a document with text, vector art, a Flate image and a
// compressed cross-reference with object streams, so that every cache path is
// used: object streams, parsed objects, decoded streams and decoded images.
func concurrentFixture(t testing.TB, pages int) []byte {
	t.Helper()
	doc, err := New()
	if err != nil {
		t.Fatal(err)
	}
	font, err := doc.AddStandardFont(FontHelvetica)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]byte, 16*16*3)
	for i := range samples {
		samples[i] = byte(i * 7)
	}
	img, err := doc.AddRawImage(16, 16, ImageRGB, samples, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < pages; i++ {
		if err := doc.InsertBlankPage(i, 300, 300); err != nil {
			t.Fatal(err)
		}
		pc, err := doc.BeginContent(i, PlaceOver)
		if err != nil {
			t.Fatal(err)
		}
		pc.SetFont(font, 12)
		pc.DrawText(fmt.Sprintf("Page number %d of the fixture", i+1), 20, 250)
		pc.DrawText("second line of text", 20, 230)
		pc.Rectangle(20, 20, 100, 50)
		pc.Fill(device.NonZero)
		pc.DrawImage(img, 150, 20, 64, 64)
		if err := pc.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if err := doc.Save(&out, WithXRefFormat(XRefStream), WithObjectStreams(true), WithCompressedStreams(true)); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// pageDigest is everything the concurrent workers compare: it reads the page
// through every path that shares the document.
func pageDigest(t testing.TB, d *Document, i int) string {
	p, err := d.Page(i)
	if err != nil {
		t.Errorf("page %d: %v", i, err)
		return ""
	}
	pt, err := rootText(p)
	if err != nil {
		t.Errorf("text %d: %v", i, err)
		return ""
	}
	var content int
	for _, s := range p.Contents() {
		b, err := s.Decode()
		if err != nil {
			t.Errorf("decode %d: %v", i, err)
		}
		content += len(b)
	}
	list, err := p.InterpretToList()
	if err != nil {
		t.Errorf("interpret %d: %v", i, err)
		return ""
	}
	imgs := 0
	for xo := range p.Resources().Dict("XObject").All() {
		s := p.Resources().Dict("XObject").Stream(xo)
		if s == nil {
			continue
		}
		im, err := s.DecodeImage(ImageOptions{})
		if err != nil || im.Kind != ImageDecoded || len(im.Samples) != 16*16*3 {
			t.Errorf("image %d: %v %+v", i, err, im)
			continue
		}
		imgs += int(im.Samples[5])
	}
	return fmt.Sprintf("%q|%d|%d|%s", pt.Text(), content, imgs, list.Text())
}

// TestConcurrentDocumentUse drives many goroutines against one Document, as the
// Document comment promises is safe, through pages, text, interpretation and
// stream and image decoding. Run it with -race. A tiny cache budget makes the
// cache evict constantly while the workers read.
func TestConcurrentDocumentUse(t *testing.T) {
	data := concurrentFixture(t, 24)
	for _, budget := range []int64{0, 4096, -1} {
		t.Run(fmt.Sprintf("budget=%d", budget), func(t *testing.T) {
			ref, err := OpenBytes(data, WithObjectCacheBytes(-1))
			if err != nil {
				t.Fatal(err)
			}
			want := make([]string, ref.PageCount())
			for i := range want {
				want[i] = pageDigest(t, ref, i)
			}
			doc, err := OpenBytes(data, WithObjectCacheBytes(budget))
			if err != nil {
				t.Fatal(err)
			}
			rounds := 3
			if testing.Short() {
				rounds = 1
			}
			var wg sync.WaitGroup
			for g := 0; g < 16; g++ {
				wg.Add(1)
				go func(g int) {
					defer wg.Done()
					for r := 0; r < rounds; r++ {
						for k := range want {
							i := (k + g*5) % len(want)
							if got := pageDigest(t, doc, i); got != want[i] {
								t.Errorf("page %d differs under concurrency", i)
								return
							}
							for n := 1 + g; n < doc.ObjectCount(); n += 7 {
								doc.Object(n)
							}
						}
					}
				}(g)
			}
			wg.Wait()
			if d := doc.Diagnostics(); len(d) != 0 {
				t.Errorf("diagnostics: %v", d)
			}
		})
	}
}
