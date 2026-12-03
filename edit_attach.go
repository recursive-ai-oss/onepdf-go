package onepdf

import (
	"crypto/md5"
	"fmt"
	"time"
)

// AFRelationship says how an attached file relates to the document that carries it
// (ISO 32000-2 7.11.3, Table 43), the "associated file" relationship PDF/A-3 asks for.
type AFRelationship string

// Relationships of an attached file.
const (
	// RelUnspecified is the default: the relationship is not stated.
	RelUnspecified AFRelationship = "Unspecified"
	// RelSource is the original source material of the document.
	RelSource AFRelationship = "Source"
	// RelData is data the document presents, such as the values behind a chart.
	RelData AFRelationship = "Data"
	// RelAlternative is an alternative representation, such as a different format of the same content.
	RelAlternative AFRelationship = "Alternative"
	// RelSupplement is a supplement to the document.
	RelSupplement AFRelationship = "Supplement"
	// RelFormData is the data of a form.
	RelFormData AFRelationship = "FormData"
	// RelSchema is a schema that describes the data.
	RelSchema AFRelationship = "Schema"
)

// Attachment describes a file to embed with AttachFile.
type Attachment struct {
	// Name is the file name, shown by readers and used as the name-tree key. It must not be empty.
	Name string
	// Data is the file's content.
	Data []byte
	// Description is optional free text (/Desc).
	Description string
	// MIMEType is the media type, written as the embedded stream's /Subtype. Default "application/octet-stream".
	MIMEType string
	// Relationship is the /AFRelationship. Default RelUnspecified.
	Relationship AFRelationship
	// Created and Modified are written to the embedded file's /Params when they are not the zero time.
	Created, Modified time.Time
}

// AttachFile embeds a file: a Flate-compressed embedded-file stream with its size, MD5 check sum and
// dates, a file specification with /F, /UF, /EF, /Desc and /AFRelationship, an entry in the catalog's
// /Names /EmbeddedFiles name tree (kept sorted by name; an existing entry of the same name is replaced)
// and an entry in the catalog's /AF array. It returns the reference of the file specification.
//
// An empty name, or a relationship that is not one of the constants, is ErrArgument; it needs a
// document opened with WithEditing.
func (d *Document) AttachFile(a Attachment) (Ref, error) {
	if err := d.editCheck(d.newest); err != nil {
		return Ref{}, err
	}
	if a.Name == "" {
		return Ref{}, argErr("an attached file needs a name")
	}
	rel := a.Relationship
	if rel == "" {
		rel = RelUnspecified
	}
	switch rel {
	case RelUnspecified, RelSource, RelData, RelAlternative, RelSupplement, RelFormData, RelSchema:
	default:
		return Ref{}, argErr("unknown relationship %q", string(rel))
	}
	cat := d.Catalog()
	if cat == nil {
		return Ref{}, editErr("the document has no catalog")
	}
	mime := a.MIMEType
	if mime == "" {
		mime = "application/octet-stream"
	}

	params := NewDict()
	params.set("Size", Int(len(a.Data)))
	if !a.Created.IsZero() {
		params.set("CreationDate", String(pdfDate(a.Created)))
	}
	if !a.Modified.IsZero() {
		params.set("ModDate", String(pdfDate(a.Modified)))
	}
	sum := md5.Sum(a.Data)
	params.set("CheckSum", String(sum[:]))
	file := NewStream(NewDict(), nil)
	file.dict.set("Type", Name("EmbeddedFile"))
	file.dict.set("Subtype", Name(mime))
	file.dict.set("Params", params)
	if err := file.SetData(a.Data, true); err != nil {
		return Ref{}, err
	}
	fileRef, err := d.AddObject(file)
	if err != nil {
		return Ref{}, err
	}

	name := TextString(a.Name)
	spec := NewDict()
	spec.set("Type", Name("Filespec"))
	spec.set("F", name)
	spec.set("UF", name)
	ef := NewDict()
	ef.set("F", fileRef)
	ef.set("UF", fileRef)
	spec.set("EF", ef)
	if a.Description != "" {
		spec.set("Desc", TextString(a.Description))
	}
	spec.set("AFRelationship", Name(string(rel)))
	specRef, err := d.AddObject(spec)
	if err != nil {
		return Ref{}, err
	}

	if err := d.nameTreeInsert(cat, "EmbeddedFiles", name, specRef); err != nil {
		return Ref{}, err
	}
	af := cat.Array("AF")
	if af == nil {
		if err := cat.Set("AF", NewArray()); err != nil {
			return Ref{}, err
		}
		af = cat.Array("AF")
	}
	return specRef, af.Append(specRef)
}

// pdfDate formats t as a PDF date (ISO 32000-2 7.9.4): D:YYYYMMDDHHmmSS then Z or the offset.
func pdfDate(t time.Time) string {
	s := t.Format("20060102150405")
	_, off := t.Zone()
	if off == 0 {
		return "D:" + s + "Z"
	}
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	return fmt.Sprintf("D:%s%c%02d'%02d'", s, sign, off/3600, off%3600/60)
}

// nameTreeInsert stores key and value in the catalog's /Names tree called tree (7.9.6), creating the
// tree when missing. It descends through /Kids with an explicit loop, widens /Limits on the way and
// keeps the leaf's /Names sorted by key bytes. An existing key has its value replaced.
func (d *Document) nameTreeInsert(cat *Dict, tree string, key String, value Object) error {
	names := cat.Dict("Names")
	if names == nil {
		if err := cat.Set("Names", NewDict()); err != nil {
			return err
		}
		names = cat.Dict("Names")
	}
	node := names.Dict(tree)
	if node == nil {
		if err := names.Set(tree, NewDict()); err != nil {
			return err
		}
		node = names.Dict(tree)
	}
	seen := map[*Dict]bool{}
	for depth := 0; depth < 64; depth++ {
		if seen[node] {
			break
		}
		seen[node] = true
		if kids := node.Array("Kids"); kids != nil && kids.Len() > 0 && !node.Has("Names") {
			// Choose the first child whose upper limit is not below the key, else the last.
			pick := kids.Len() - 1
			for i := 0; i < kids.Len(); i++ {
				k, _ := kids.Get(i).(*Dict)
				if k == nil {
					continue
				}
				if lim := k.Array("Limits"); lim.Len() == 2 {
					if hi, ok := lim.Get(1).(String); ok && string(hi) >= string(key) {
						pick = i
						break
					}
				}
			}
			child, _ := kids.Get(pick).(*Dict)
			if child == nil {
				return editErr("the %s name tree has an unreadable child", tree)
			}
			if err := widenLimits(child, key); err != nil {
				return err
			}
			node = child
			continue
		}
		arr := node.Array("Names")
		if arr == nil {
			if err := node.Set("Names", NewArray()); err != nil {
				return err
			}
			arr = node.Array("Names")
		}
		at := arr.Len() &^ 1
		for i := 0; i+1 < arr.Len(); i += 2 {
			k, _ := arr.Get(i).(String)
			if string(k) == string(key) {
				return arr.SetAt(i+1, value)
			}
			if string(k) > string(key) {
				at = i
				break
			}
		}
		if err := arr.Insert(at, key); err != nil {
			return err
		}
		if err := arr.Insert(at+1, value); err != nil {
			return err
		}
		if node != names.Dict(tree) {
			return widenLimits(node, key)
		}
		return nil
	}
	return editErr("the %s name tree is nested too deeply", tree)
}

// widenLimits makes n's /Limits cover key.
func widenLimits(n *Dict, key String) error {
	lim := n.Array("Limits")
	if lim.Len() != 2 {
		return n.Set("Limits", NewArray(key, key))
	}
	lo, _ := lim.Get(0).(String)
	hi, _ := lim.Get(1).(String)
	if string(key) < string(lo) {
		if err := lim.SetAt(0, key); err != nil {
			return err
		}
	}
	if string(key) > string(hi) {
		return lim.SetAt(1, key)
	}
	return nil
}
