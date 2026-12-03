package onepdf

// infoDict returns the document information dictionary (ISO 32000-2 14.3.3), creating it when create is set.
func (d *Document) infoDict(create bool) (*Dict, error) {
	switch v := d.trailer.Get("Info").(type) {
	case *Dict:
		return v, nil
	}
	if !create {
		return nil, nil
	}
	info := NewDict()
	ref, err := d.AddObject(info)
	if err != nil {
		return nil, err
	}
	if err := d.trailer.Put("Info", ref); err != nil {
		return nil, err
	}
	return info, nil
}

// SetInfo sets an entry of the document information dictionary to a text string,
// creating the dictionary when the document has none. The text is stored as a PDF text string
// (PDFDocEncoding when it can be, UTF-16BE otherwise; see TextString).
//
// It needs a document opened with WithEditing (else ErrNotEditable); an empty key is ErrArgument.
func (d *Document) SetInfo(key, value string) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if key == "" {
		return argErr("an information key cannot be empty")
	}
	info, err := d.infoDict(true)
	if err != nil {
		return err
	}
	return info.Put(key, TextString(value))
}

// RemoveInfo removes an entry of the document information dictionary. A missing
// entry or dictionary is not an error. It fails like SetInfo on a document that cannot be edited.
func (d *Document) RemoveInfo(key string) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	info, err := d.infoDict(false)
	if err != nil || info == nil {
		return err
	}
	return info.Remove(key)
}

// SetXMP replaces the document's XMP metadata stream (ISO 32000-2 14.3.2) with data, stored as given
// and unfiltered, creating the stream and the catalog's /Metadata entry when missing. The packet is not
// checked or kept in step with the information dictionary.
//
// It fails like SetInfo on a document that cannot be edited.
func (d *Document) SetXMP(data []byte) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	cat := d.Catalog()
	if cat == nil {
		return editErr("the document has no catalog")
	}
	st := cat.Stream("Metadata")
	if st == nil {
		st = NewStream(NewDict(), nil)
		st.dict.Set("Type", Name("Metadata"))
		st.dict.Set("Subtype", Name("XML"))
		if err := st.SetData(data, false); err != nil {
			return err
		}
		return cat.Put("Metadata", st)
	}
	if err := st.dict.Put("Type", Name("Metadata")); err != nil {
		return err
	}
	if err := st.dict.Put("Subtype", Name("XML")); err != nil {
		return err
	}
	return st.SetData(data, false)
}
