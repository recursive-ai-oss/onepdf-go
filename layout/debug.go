package layout

import "recursiveai.org/go/onepdf/device"

// debugLabel is the shaped name drawn on a debug box.
type debugLabel struct{ pl *ParagraphLayout }

var debugRed = Color{R: 255}

// addDebug adds the debug overlay to a placed element: its box outline and
// its name, drawn last so they lie over the content.
func (ctx *Context) addDebug(r *Result, name string, e Element) {
	// A name the caller gave the element wins over the role it plays.
	switch x := e.(type) {
	case *Box:
		if x.Name != "" {
			name = x.Name
		}
	case *Column:
		if x.Name != "" {
			name = x.Name
		}
	case *Row:
		if x.Name != "" {
			name = x.Name
		}
	case *Layers:
		if x.Name != "" {
			name = x.Name
		}
	case *MultiColumn:
		if x.Name != "" {
			name = x.Name
		}
	case *Table:
		if x.Name != "" {
			name = x.Name
		}
	}
	if name == "" {
		name = r.Node.Name
	}
	if r.W <= 0 || r.H <= 0 || name == "" {
		return
	}
	lbl := ctx.debug[name]
	if lbl == nil {
		if ctx.debug == nil {
			ctx.debug = map[string]*debugLabel{}
		}
		lbl = &debugLabel{}
		red := debugRed
		p := Paragraph{Spans: []Span{{Text: name, Style: TextStyle{Size: 5, Color: &red}}}}
		if sp, err := ctx.Engine.Shape(&p); err == nil {
			lbl.pl = sp.Layout(inf)
		}
		ctx.debug[name] = lbl
	}
	w, h := r.W, r.H
	r.Node.Children = append(r.Node.Children, &Node{W: w, H: h, Artifact: true, ArtifactKind: ArtifactLayout, Name: "Debug",
		Paint: func(cv Canvas, d *DrawState, x, y float64) {
			// One closed rectangle, stroked: a viewer draws four joined edges
			// with no gaps at the corners.
			var p device.Path
			p.Move(x, y)
			p.Line(x+w, y)
			p.Line(x+w, y+h)
			p.Line(x, y+h)
			p.Close()
			red := debugRed
			cv.DrawPath(&p, &PathStyle{Stroke: &red, Width: 0.25})
			if lbl.pl != nil {
				lbl.pl.Draw(cv, x+1, y, 0, len(lbl.pl.Lines))
			}
		}})
}
