// SPDX-License-Identifier: MIT

package asposepdf

// Language returns the document's default natural language, the catalog
// /Lang (for example "en-US"); "" when the document names none.
func (d *Document) Language() string {
	return decodeFormString(pdfStringValue(resolveRef(d.objects, d.catalog["/Lang"])))
}

// SetLanguage sets the document's default natural language, the catalog
// /Lang, as a BCP 47 tag such as "de-DE"; "" removes it. Unlike
// TaggedContent().SetLanguage, which calls it, it does not mark the
// document as tagged (GitHub issue #28): a reader uses the language for
// text-to-speech and search whether or not the document has a structure
// tree.
func (d *Document) SetLanguage(lang string) {
	if lang == "" {
		delete(d.catalog, "/Lang")
		return
	}
	if d.catalog == nil {
		d.catalog = pdfDict{}
	}
	d.catalog["/Lang"] = encodeFormString(lang)
}
