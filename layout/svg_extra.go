package layout

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// nullCanvas paints nothing; ParseSVG draws on it once to meet every bound.
type nullCanvas struct{ CanvasBase }

// rootText returns the text of the first title or desc element directly
// under the root, with runs of white space folded.
func (img *SVGImage) rootText(name string) string {
	for _, c := range img.root.children {
		if c.name != name {
			continue
		}
		var sb strings.Builder
		for _, t := range c.children {
			if t.name == "#text" {
				sb.WriteString(t.text)
			}
		}
		return strings.Join(strings.Fields(sb.String()), " ")
	}
	return ""
}

// noteOnce records what the picture asks for that is dropped or approximated,
// once each, in the order it is met.
func (img *SVGImage) noteOnce(msg string) {
	for _, n := range img.notes {
		if n == msg {
			return
		}
	}
	if len(img.notes) < 64 {
		img.notes = append(img.notes, msg)
	}
}

// noteElement notes the features of an element this renderer does not draw.
func (img *SVGImage) noteElement(n *svgNode) {
	switch n.name {
	case "foreignobject":
		img.noteOnce("SVG: foreignObject is not drawn")
	case "script":
		img.noteOnce("SVG: scripts are never run")
	case "animate", "set", "animatetransform", "animatemotion", "animatecolor":
		img.noteOnce("SVG: animation is not drawn")
	case "filter":
		img.noteOnce("SVG: filters are not applied")
	case "textpath", "tref":
		img.noteOnce("SVG: " + n.name + " is not drawn")
	}
	if _, ok := n.attrs["filter"]; ok {
		img.noteOnce("SVG: filters are not applied")
	}
	for k := range n.attrs {
		if strings.HasPrefix(k, "on") && len(k) > 2 {
			img.noteOnce("SVG: event attributes are dropped")
			break
		}
	}
	if n.name == "use" {
		if h := strings.TrimSpace(n.attrs["href"]); h != "" && !strings.HasPrefix(h, "#") {
			img.noteOnce("SVG: references outside the document are not followed")
		}
	}
}

// loadImages decodes the data: URIs of image elements. Other references are
// never followed. Each picture and all pictures together are bounded.
func (img *SVGImage) loadImages() error {
	total := 0
	var stack []*svgNode
	stack = append(stack, img.root)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for i := len(n.children) - 1; i >= 0; i-- {
			stack = append(stack, n.children[i])
		}
		if n.name != "image" {
			continue
		}
		href := strings.TrimSpace(n.attrs["href"])
		if !strings.HasPrefix(href, "data:") {
			img.noteOnce("SVG: pictures outside the document are not loaded")
			continue
		}
		meta, payload, ok := strings.Cut(href[5:], ",")
		if !ok || !strings.HasSuffix(strings.ReplaceAll(meta, " ", ""), ";base64") {
			img.noteOnce("SVG: only base64 data: pictures are drawn")
			continue
		}
		mime := asciiLower(strings.TrimSpace(strings.TrimSuffix(strings.ReplaceAll(meta, " ", ""), ";base64")))
		if mime != "image/png" && mime != "image/jpeg" && mime != "image/jpg" {
			img.noteOnce("SVG: only PNG and JPEG pictures are drawn")
			continue
		}
		payload = strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
				return -1
			}
			return r
		}, payload)
		size := len(payload) / 4 * 3
		if size > img.limits.MaxImageBytes+2 {
			return fmt.Errorf("%w: %w: a picture of %d bytes", ErrSVG, ErrLimit, size)
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			if data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "=")); err != nil {
				img.noteOnce("SVG: a picture is not valid base64")
				continue
			}
		}
		if len(data) > img.limits.MaxImageBytes {
			return fmt.Errorf("%w: %w: a picture of %d bytes", ErrSVG, ErrLimit, len(data))
		}
		if total += len(data); total > img.limits.MaxTotalImageBytes {
			return fmt.Errorf("%w: %w: pictures of more than %d bytes together", ErrSVG, ErrLimit, img.limits.MaxTotalImageBytes)
		}
		if _, _, err := ImageSize(data); err != nil {
			img.noteOnce("SVG: a picture is neither PNG nor JPEG")
			continue
		}
		img.images[n] = data
	}
	return nil
}
