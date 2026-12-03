package sign

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

type imageInfo struct {
	ref  onepdf.Ref
	w, h float64
}

// lookupImage checks that ref is an image XObject of the document and reads its size.
func lookupImage(doc *onepdf.Document, ref onepdf.Ref) (*imageInfo, error) {
	o, err := doc.Object(ref.Number)
	if err != nil {
		return nil, argument("the appearance image is not an object of the document: %v", err)
	}
	st, ok := o.(*onepdf.Stream)
	if !ok {
		return nil, argument("the appearance image is not a stream")
	}
	if sub, _ := st.Dict().Name("Subtype"); sub != "Image" {
		return nil, argument("the appearance image is not an image XObject")
	}
	w, h := st.Dict().Real("Width", 0), st.Dict().Real("Height", 0)
	if !(w > 0 && h > 0) {
		return nil, argument("the appearance image has no size")
	}
	return &imageInfo{ref: onepdf.Ref{Number: ref.Number, Generation: st.Ref().Generation}, w: w, h: h}, nil
}

func num(f float64) string {
	s := strconv.FormatFloat(f, 'f', 3, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// winAnsi converts text to the single bytes of a WinAnsi string; characters outside Latin-1 become '?'.
func winAnsi(s string) []byte {
	var out []byte
	for _, r := range s {
		switch {
		case r >= 0x20 && r < 0x7f, r >= 0xa0 && r <= 0xff:
			out = append(out, byte(r))
		default:
			out = append(out, '?')
		}
	}
	return out
}

func literal(b []byte) []byte {
	out := []byte{'('}
	for _, c := range b {
		switch c {
		case '(', ')', '\\':
			out = append(out, '\\', c)
		default:
			out = append(out, c)
		}
	}
	return append(out, ')')
}

func textWidth(face *fontdata.Core14, b []byte, size float64) float64 {
	var w float64
	for _, c := range b {
		w += face.ByCode[c]
	}
	return w * size / 1000
}

// defaultLines are the lines of a visible signature when none are given.
func defaultLines(signer string, when time.Time, cfg *signConfig) []string {
	var lines []string
	if signer != "" {
		lines = append(lines, "Digitally signed by "+signer)
	}
	lines = append(lines, "Date: "+when.UTC().Format("2006.01.02 15:04:05")+" UTC")
	if cfg.reason != "" {
		lines = append(lines, "Reason: "+cfg.reason)
	}
	if cfg.location != "" {
		lines = append(lines, "Location: "+cfg.location)
	}
	return lines
}

// writeAppearance draws the signature's normal appearance into a new Form XObject and attaches it to the widget.
func writeAppearance(doc *onepdf.Document, widget *onepdf.Dict, rect onepdf.Rect, ap *Appearance, img *imageInfo, signer string, cfg *signConfig, when time.Time) error {
	w, h := rect.Right-rect.Left, rect.Top-rect.Bottom
	if !(w > 0 && h > 0) {
		return nil
	}
	const pad = 3.0
	lines := ap.Lines
	if lines == nil {
		lines = defaultLines(signer, when, cfg)
	}
	face := fontdata.Core14Face("Helvetica")
	if face == nil {
		return fmt.Errorf("%w: the standard font metrics are missing", onepdf.ErrUnsupported)
	}
	var content bytes.Buffer
	textX := pad
	if img != nil {
		boxW := float64(0.4 * w)
		scale := min((boxW-pad)/img.w, (h-2*pad)/img.h)
		if scale > 0 {
			dw, dh := float64(img.w*scale), float64(img.h*scale)
			fmt.Fprintf(&content, "q %s 0 0 %s %s %s cm /Im0 Do Q\n", num(dw), num(dh), num(pad), num((h-dh)/2))
			textX = float64(2*pad) + dw
		}
	}
	if !ap.NoBorder {
		fmt.Fprintf(&content, "q 0 G 0.5 w 0.25 0.25 %s %s re S Q\n", num(w-0.5), num(h-0.5))
	}
	encoded := make([][]byte, len(lines))
	for i, l := range lines {
		encoded[i] = winAnsi(l)
	}
	size := ap.FontSize
	if !(size > 0) {
		size = 10
		for ; size > 2; size -= 0.5 {
			if float64(len(lines))*size*1.2 > h-2*pad {
				continue
			}
			widest := 0.0
			for _, e := range encoded {
				widest = max(widest, textWidth(face, e, size))
			}
			if widest <= w-textX-pad {
				break
			}
		}
	}
	for i, e := range encoded {
		y := h - pad - size - float64(float64(i)*size*1.2)
		fmt.Fprintf(&content, "BT /Helv %s Tf 0 g %s %s Td %s Tj ET\n", num(size), num(textX), num(y), literal(e))
	}

	font := onepdf.NewDict()
	font.Set("Type", onepdf.Name("Font"))
	font.Set("Subtype", onepdf.Name("Type1"))
	font.Set("BaseFont", onepdf.Name("Helvetica"))
	font.Set("Encoding", onepdf.Name("WinAnsiEncoding"))
	fonts := onepdf.NewDict()
	fonts.Set("Helv", font)
	res := onepdf.NewDict()
	res.Set("Font", fonts)
	if img != nil {
		xo := onepdf.NewDict()
		xo.Set("Im0", img.ref)
		res.Set("XObject", xo)
	}
	sd := onepdf.NewDict()
	sd.Set("Type", onepdf.Name("XObject"))
	sd.Set("Subtype", onepdf.Name("Form"))
	sd.Set("BBox", onepdf.NewArray(onepdf.Int(0), onepdf.Int(0), onepdf.Real(w), onepdf.Real(h)))
	sd.Set("Resources", res)
	ref, err := doc.AddObject(onepdf.NewStream(sd, content.Bytes()))
	if err != nil {
		return err
	}
	apd := onepdf.NewDict()
	apd.Set("N", ref)
	return widget.Put("AP", apd)
}
