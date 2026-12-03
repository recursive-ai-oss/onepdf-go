package onepdf

// sigContentsPlain returns the cipher for the strings of obj with the /Contents
// string of a signature dictionary left as it is (ISO 32000-2 7.6.2: the value
// of /Contents in a signature dictionary is never encrypted, because the
// signature covers the file as written). A dictionary is a signature dictionary
// when it has both /ByteRange and a /Contents string.
func sigContentsPlain(obj Object, enc func(String) String) func(String) String {
	if enc == nil {
		return nil
	}
	d, ok := obj.(*Dict)
	if !ok || !d.Has("ByteRange") {
		return enc
	}
	c, ok := d.Raw("Contents").(String)
	if !ok {
		return enc
	}
	return func(v String) String {
		if len(v) == len(c) && v == c {
			return v
		}
		return enc(v)
	}
}
