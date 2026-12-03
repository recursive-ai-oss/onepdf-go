package onepdf

import "strings"

var pdfaBlendModes = map[string]bool{"Normal": true, "Compatible": true, "Multiply": true, "Screen": true, "Overlay": true,
	"Darken": true, "Lighten": true, "ColorDodge": true, "ColorBurn": true, "HardLight": true, "SoftLight": true,
	"Difference": true, "Exclusion": true, "Hue": true, "Saturation": true, "Color": true, "Luminosity": true}

var pdfaIntents = map[string]bool{"AbsoluteColorimetric": true, "RelativeColorimetric": true, "Saturation": true, "Perceptual": true}

// resources walks a resource dictionary and everything it names.
func (c *pdfaCheck) resources(res *Dict, owner int, formNoRes bool) {
	if res == nil || c.seenRes[res] {
		return
	}
	c.seenRes[res] = true
	cs := res.Dict("ColorSpace")
	for _, fam := range []string{"RGB", "Gray", "CMYK"} {
		df := c.defaults[fam]
		if df == nil {
			df = &pdfaDefaults{}
			c.defaults[fam] = df
		}
		if cs != nil && cs.Has("Default"+fam) {
			df.with++
		} else {
			df.without++
		}
	}
	if fd := res.Dict("Font"); fd != nil {
		for k, v := range fd.All() {
			if f, _ := c.d.Resolve(v).(*Dict); f != nil {
				c.font(f, c.refNumOr(v, owner), k)
			}
		}
	}
	if xd := res.Dict("XObject"); xd != nil {
		for _, v := range xd.All() {
			s, _ := c.d.Resolve(v).(*Stream)
			if s == nil {
				continue
			}
			num := c.refNumOr(v, owner)
			switch st, _ := s.dict.Name("Subtype"); st {
			case "Image":
				c.image(s, num)
			case "Form":
				c.formXObject(s, num)
			case "PS":
				c.add("6.2.9", "ps", num, "a PostScript XObject")
			}
		}
	}
	if gd := res.Dict("ExtGState"); gd != nil {
		for _, v := range gd.All() {
			if g, _ := c.d.Resolve(v).(*Dict); g != nil {
				c.extGState(g, c.refNumOr(v, owner))
			}
		}
	}
	if cd := res.Dict("ColorSpace"); cd != nil {
		for _, v := range cd.All() {
			c.colourSpace(c.d.Resolve(v), c.refNumOr(v, owner), 0)
		}
	}
	if pd := res.Dict("Pattern"); pd != nil {
		for _, v := range pd.All() {
			c.pattern(c.d.Resolve(v), c.refNumOr(v, owner))
		}
	}
	if sd := res.Dict("Shading"); sd != nil {
		for _, v := range sd.All() {
			c.shading(c.d.Resolve(v), c.refNumOr(v, owner))
		}
	}
}

func (c *pdfaCheck) refNumOr(o Object, def int) int {
	if r, ok := o.(Ref); ok {
		return r.Number
	}
	return def
}

func (c *pdfaCheck) pattern(o Object, num int) {
	var d *Dict
	var s *Stream
	switch x := o.(type) {
	case *Stream:
		s, d = x, x.dict
	case *Dict:
		d = x
	default:
		return
	}
	if num > 0 {
		if c.seenForm[num] {
			return
		}
		c.seenForm[num] = true
	}
	switch d.IntOr("PatternType", 0) {
	case 1:
		if s == nil {
			return
		}
		res := d.Dict("Resources")
		if res == nil {
			c.add("6.2.2", "noresources", num, "a tiling pattern has no /Resources of its own")
		} else {
			c.resources(res, num, false)
		}
		data, _ := s.Decode()
		c.scanContent(data, res, num, res == nil)
	case 2:
		c.shading(d.Get("Shading"), num)
		if g := d.Dict("ExtGState"); g != nil {
			c.extGState(g, num)
		}
	}
}

func (c *pdfaCheck) shading(o Object, num int) {
	var d *Dict
	switch x := o.(type) {
	case *Stream:
		d = x.dict
	case *Dict:
		d = x
	default:
		return
	}
	c.colourSpace(d.Get("ColorSpace"), num, 0)
}

// formXObject checks a form XObject (or an appearance stream) and reads its content.
func (c *pdfaCheck) formXObject(s *Stream, num int) {
	if num > 0 {
		if c.seenForm[num] {
			return
		}
		c.seenForm[num] = true
	}
	d := s.dict
	for _, k := range []string{"OPI", "PS", "Ref"} {
		if d.Has(k) {
			c.add("6.2.9", "form"+k, num, "the form XObject has /%s", k)
		}
	}
	if g := d.Dict("Group"); g != nil {
		if st, _ := g.Name("S"); st == "Transparency" {
			c.useTransparency(num)
			if cs := g.Get("CS"); cs != nil {
				c.colourSpace(cs, num, 0)
			}
		}
	}
	res := d.Dict("Resources")
	if res != nil {
		c.resources(res, num, false)
	}
	data, err := s.Decode()
	if err != nil && len(data) == 0 {
		return // reported by the stream rule
	}
	c.scanContent(data, res, num, res == nil)
}

func (c *pdfaCheck) useTransparency(num int) {
	if c.transparency == nil {
		c.transparency = &pdfaUse{num, c.page}
	}
}

func (c *pdfaCheck) extGState(g *Dict, num int) {
	if tr := g.Get("TR"); tr != nil {
		if n, ok := tr.(Name); !ok || n != "Identity" {
			c.add("6.2.5", "tr", num, "the graphics state has /TR other than /Identity")
		}
	}
	if tr := g.Get("TR2"); tr != nil {
		if n, ok := tr.(Name); !ok || n != "Default" {
			c.add("6.2.5", "tr2", num, "the graphics state has /TR2 other than /Default")
		}
	}
	if g.Has("HTP") {
		c.add("6.2.5", "htp", num, "the graphics state has /HTP")
	}
	if ht := g.Get("HT"); ht != nil {
		c.halftone(ht, num)
	}
	if bm := g.Get("BM"); bm != nil {
		ok := true
		switch x := bm.(type) {
		case Name:
			ok = pdfaBlendModes[string(x)]
			if x != "Normal" && x != "Compatible" {
				c.useTransparency(num)
			}
		case *Array:
			ok = false
			for i := 0; i < x.Len(); i++ {
				if n, isN := x.Get(i).(Name); isN && pdfaBlendModes[string(n)] {
					ok = true
					break
				}
			}
		}
		if !ok {
			c.add("6.2.10", "blend", num, "the graphics state names a blend mode PDF/A does not allow")
		}
	}
	if ri, ok := g.Get("RI").(Name); ok && !pdfaIntents[string(ri)] {
		c.add("6.2.6", "ri", num, "the graphics state has the rendering intent /%s", ri)
	}
	switch sm := g.Get("SMask").(type) {
	case *Dict:
		c.useTransparency(num)
		if tr := sm.Get("TR"); tr != nil {
			if n, ok := tr.(Name); !ok || n != "Identity" {
				c.add("6.2.10", "smasktr", num, "the soft mask has /TR other than /Identity")
			}
		}
		if grp, _ := sm.Get("G").(*Stream); grp != nil {
			c.formXObject(grp, c.refNumOr(sm.Raw("G"), num))
		}
	}
	for _, k := range []string{"CA", "ca"} {
		if v, ok := g.Get(k).(Real); ok && v < 1 {
			c.useTransparency(num)
		} else if i, ok := g.Get(k).(Int); ok && i < 1 {
			c.useTransparency(num)
		}
	}
}

func (c *pdfaCheck) halftone(o Object, num int) {
	switch x := o.(type) {
	case Name:
		if x != "Default" {
			c.add("6.2.5", "halftonename", num, "the halftone is the name /%s: only /Default is allowed", x)
		}
	case *Dict:
		c.halftoneDict(x, num)
	case *Stream:
		c.halftoneDict(x.dict, num)
	}
}

func (c *pdfaCheck) halftoneDict(h *Dict, num int) {
	if t := h.IntOr("HalftoneType", 0); t != 1 && t != 5 {
		c.add("6.2.5", "halftonetype", num, "the halftone has type %d: only 1 and 5 are allowed", t)
	}
	if h.Has("HalftoneName") {
		c.add("6.2.5", "halftonename", num, "the halftone has /HalftoneName")
	}
}

func (c *pdfaCheck) image(s *Stream, num int) {
	if num > 0 {
		if c.seenForm[num] {
			return
		}
		c.seenForm[num] = true
	}
	d := s.dict
	if d.Has("Alternates") {
		c.add("6.2.8", "alternates", num, "the image has /Alternates")
	}
	if d.Has("OPI") {
		c.add("6.2.8", "opi", num, "the image has /OPI")
	}
	if v, ok := d.Get("Interpolate").(Bool); ok && bool(v) {
		c.add("6.2.8", "interpolate", num, "the image has /Interpolate true")
	}
	jpx := false
	for _, f := range s.Filters() {
		if f.Name == "JPXDecode" {
			jpx = true
		}
	}
	if jpx {
		if data, _, err := s.DecodePartial(); err == nil || len(data) > 0 {
			for _, p := range pdfaJPXProblems(data) {
				c.add("6.2.8.3", "jpx", num, "%s", p)
			}
		}
	}
	if b := d.IntOr("BitsPerComponent", 8); !jpx && !d.BoolOr("ImageMask", false) {
		if b != 1 && b != 2 && b != 4 && b != 8 && b != 16 {
			c.add("6.2.8", "bpc", num, "the image has /BitsPerComponent %d", b)
		}
	}
	if ri, ok := d.Get("Intent").(Name); ok && !pdfaIntents[string(ri)] {
		c.add("6.2.6", "ri", num, "the image has the rendering intent /%s", ri)
	}
	if cs := d.Get("ColorSpace"); cs != nil {
		c.colourSpace(cs, num, 0)
	}
	if sm, _ := d.Get("SMask").(*Stream); sm != nil {
		c.useTransparency(num)
		c.image(sm, c.refNumOr(d.Raw("SMask"), num))
	}
	if m, _ := d.Get("Mask").(*Stream); m != nil {
		c.image(m, c.refNumOr(d.Raw("Mask"), num))
	}
}

// useDevice records the first use of a device colour space.
func (c *pdfaCheck) useDevice(name string, owner int) {
	var fam string
	switch name {
	case "DeviceRGB", "RGB":
		fam = "RGB"
	case "DeviceGray", "G", "DeviceGrey":
		fam = "Gray"
	case "DeviceCMYK", "CMYK":
		fam = "CMYK"
	default:
		return
	}
	if _, ok := c.uses[fam]; !ok {
		c.uses[fam] = pdfaUse{owner, c.page}
	}
}

// colourSpace checks a colour space object: device names are recorded, ICC profiles read, bases and alternates followed.
func (c *pdfaCheck) colourSpace(o Object, owner, depth int) {
	if depth > 8 || o == nil {
		return
	}
	switch x := o.(type) {
	case Name:
		c.useDevice(string(x), owner)
	case *Array:
		fam, _ := x.Name(0)
		switch fam {
		case "ICCBased":
			if s, _ := x.Get(1).(*Stream); s != nil {
				c.iccBased(s, c.refNumOr(x.Raw(1), owner))
			}
		case "Indexed", "I":
			c.colourSpace(x.Get(1), owner, depth+1)
		case "Separation", "DeviceN":
			c.spot(x, fam, owner)
			c.colourSpace(x.Get(2), owner, depth+1)
		case "Pattern":
			if x.Len() > 1 {
				c.colourSpace(x.Get(1), owner, depth+1)
			}
		case "DeviceRGB", "DeviceGray", "DeviceCMYK":
			c.useDevice(string(fam), owner)
		}
	}
}

func (c *pdfaCheck) iccBased(s *Stream, num int) {
	if num > 0 && c.seenICC[num] {
		return
	}
	data, err := s.Decode()
	if err != nil && len(data) == 0 {
		c.add("6.2.4.2", "profile", num, "the ICC profile cannot be read: %v", err)
		if num > 0 {
			c.seenICC[num] = true
		}
		return
	}
	h, ok := parseICCHeader(data)
	if !ok {
		c.add("6.2.4.2", "profile", num, "the ICC profile is not valid (no header or no \"acsp\" signature)")
		if num > 0 {
			c.seenICC[num] = true
		}
		return
	}
	c.iccHeaderCheck(num, h, s.dict, "6.2.4.2", false)
	if num <= 0 {
		return
	}
}

// deviceColour decides the device colour spaces against the output intent (6.2.4.3).
func (c *pdfaCheck) deviceColour() {
	fam := []struct{ name, intent, space string }{{"RGB", "RGB", "DeviceRGB"}, {"CMYK", "CMYK", "DeviceCMYK"}}
	for _, f := range fam {
		u, used := c.uses[f.name]
		if !used {
			continue
		}
		if df := c.defaults[f.name]; df != nil && df.with > 0 && df.without == 0 {
			continue
		}
		okIntent := c.hasIntent
		if f.intent != "" && c.intent != f.intent {
			okIntent = false
		}
		if !okIntent {
			need := f.intent + " output intent"
			c.addAt(u.page, "6.2.4.3", "device"+f.name, u.obj, "%s is used but the file has no %s (and no Default%s space in every resource dictionary)", f.space, need, f.name)
		}
	}
	if c.transparency != nil && !c.hasIntent && !c.pageGroupCS {
		u := c.transparency
		c.addAt(u.page, "6.2.10", "transparency", u.obj, "transparency is used with no output intent and no page group colour space")
	}
}

var _ = strings.TrimSpace
