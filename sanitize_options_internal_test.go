// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

// hiddenPlaces are the places of hidden data in the document of
// withHiddenData, by the option of Sanitize that clears them. Each holds a
// marker with its name.
var hiddenPlaces = map[string][]string{
	"metadata":    {"info", "xmp", "pagemeta", "imagemeta", "imagefile", "annotmeta", "thread", "beadthread"},
	"attachments": {"named", "pinned", "catalogaf", "pageaf", "imageaf", "elementaf", "media", "related", "portfolio"},
	"private":     {"catalogpiece", "pagepiece", "pagemod", "formpiece", "formmod", "thumb", "straypage", "template", "namedlook", "slides", "spider", "ids", "urls"},
	"forms":       {"fieldvalue", "strayvalue", "strayoff", "hiddenwidget", "unlisted", "perms", "dss"},
	// What a page says of its content goes when a picture takes its place.
	"images": {"pagemeta", "pagepiece", "pagemod", "thumb", "separation", "viewport", "geo", "straypage", "template", "namedlook", "slides"},
}

// visiblePlaces hold what no option takes: a reader of the document sees it.
var visiblePlaces = []string{"label", "bookmark"}

func withHiddenData(t *testing.T) *Document {
	t.Helper()
	d := NewDocument(200, 200)
	mustT(t, d.AddBlankPage(200, 200))
	d.SetInfo(DocumentInfo{Title: removedMark + "-info"})
	mustT(t, d.SetXMP(XMPMetadata{Title: removedMark + "-xmp"}))
	_, err := d.EmbeddedFiles().AddFromStream("a.txt", strings.NewReader(removedMark+"-named"))
	mustT(t, err)

	mark := func(name string) string { return removedMark + "-" + name }
	stream := func(dict pdfDict, name string) pdfRef {
		return asObject(d, &pdfStream{Dict: dict, Data: []byte("% " + mark(name) + "\n0 0 3 3 re f\n"), Decoded: true})
	}
	meta := func(name string) pdfRef {
		return stream(pdfDict{"/Type": pdfName("/Metadata"), "/Subtype": pdfName("/XML")}, name)
	}
	// Neither says its /Type, which may be left out of both.
	file := func(name string) pdfRef {
		return asObject(d, pdfDict{"/F": "b.txt", "/EF": pdfDict{"/F": stream(pdfDict{}, name)}})
	}
	form := func(name string) pdfRef { return asObject(d, plainForm(pdfDict{}, "% "+mark(name)+"\n0 0 3 3 re f\n")) }
	page := d.pages[0].Value.(pdfDict)
	on := pdfRef{Num: d.pages[0].Num}

	image := markedImage(mark("imagefile"))
	image.Dict["/Metadata"], image.Dict["/AF"] = meta("imagemeta"), pdfArray{file("imageaf")}
	drawn := plainForm(pdfDict{}, "0 0 3 3 re f\n")
	drawn.Dict["/PieceInfo"] = pdfDict{"/App": pdfDict{"/Private": stream(pdfDict{}, "formpiece")}}
	drawn.Dict["/LastModified"] = mark("formmod")
	page["/Resources"] = pdfDict{"/XObject": pdfDict{"/Im": asObject(d, image), "/Fm": asObject(d, drawn)}}
	d.unlink(page["/Contents"])
	page["/Contents"] = asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("q 50 0 0 50 100 100 cm /Im Do Q /Fm Do\n"), Decoded: true})

	page["/Metadata"] = meta("pagemeta")
	page["/AF"] = asObject(d, pdfArray{file("pageaf")})
	page["/PieceInfo"] = pdfDict{"/App": pdfDict{"/Private": mark("pagepiece")}}
	page["/LastModified"] = mark("pagemod")
	thumb := markedImage("plain")
	thumb.Dict["/Name"] = mark("thumb")
	page["/Thumb"] = asObject(d, thumb)
	page["/SeparationInfo"] = pdfDict{"/DeviceColorant": mark("separation")}
	page["/VP"] = pdfArray{pdfDict{"/Type": pdfName("/Viewport"), "/BBox": pdfArray{0, 0, 9, 9}, "/Name": mark("viewport")}}
	page["/LGIDict"] = pdfDict{"/Description": mark("geo")}
	thread := asObject(d, pdfDict{"/I": pdfDict{"/Title": mark("thread")}})
	loose := asObject(d, pdfDict{"/I": asObject(d, pdfDict{"/Title": mark("beadthread")})})
	bead := func(of pdfRef) pdfRef {
		b := pdfDict{"/T": of, "/P": on, "/R": pdfArray{0, 0, 9, 9}}
		ref := asObject(d, b)
		b["/N"], b["/V"] = ref, ref
		d.objects[of.Num].Value.(pdfDict)["/F"] = ref
		return ref
	}
	page["/B"] = pdfArray{bead(loose)} // the other thread is in the catalog's list alone

	widget := func(name string, flags int) pdfDict {
		return pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Widget"), "/FT": pdfName("/Tx"), "/T": name,
			"/V": mark(name), "/F": flags, "/Rect": pdfArray{10, 10, 60, 24}}
	}
	field := widget("fieldvalue", 4)
	fieldRef := asObject(d, field)
	stray := widget("strayvalue", 4)
	stray["/AS"] = pdfName("/On")
	stray["/AP"] = pdfDict{"/N": pdfDict{"/On": asObject(d, plainForm(pdfDict{}, "1 0 0 rg 0 0 300 14 re f % "+keptMark+"-straylook\n")), "/Off": form("strayoff")}}
	unseen := widget("hiddenwidget", 2)
	unseen["/AP"] = pdfDict{"/N": form("hiddenwidget")}
	screen := pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/Screen"), "/Rect": pdfArray{0, 0, 9, 9}, "/Metadata": meta("annotmeta"),
		"/A": pdfDict{"/S": pdfName("/Rendition"), "/R": pdfDict{"/S": pdfName("/MR"), "/C": pdfDict{"/S": pdfName("/MCD"),
			"/D": pdfDict{"/F": "c.mp4", "/EF": pdfDict{"/F": stream(pdfDict{}, "media")}, "/RF": pdfDict{"/F": pdfArray{"r", stream(pdfDict{}, "related")}}}}}}}
	pinned := pdfDict{"/Type": pdfName("/Annot"), "/Subtype": pdfName("/FileAttachment"), "/Rect": pdfArray{0, 0, 9, 9}, "/FS": file("pinned")}
	page["/Annots"] = pdfArray{fieldRef, asObject(d, stray), unseen, asObject(d, screen), asObject(d, pinned)}
	d.catalog["/AcroForm"] = pdfDict{"/Fields": pdfArray{fieldRef}}
	d.catalog["/Perms"] = pdfDict{"/DocMDP": asObject(d, pdfDict{"/Type": pdfName("/Sig"), "/Name": mark("perms")})}
	d.catalog["/DSS"] = asObject(d, pdfDict{"/Certs": pdfArray{stream(pdfDict{}, "dss")}})

	tree := pdfDict{"/Type": pdfName("/StructTreeRoot")}
	root := asObject(d, tree)
	tree["/K"] = asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/P"), "/P": root, "/AF": pdfArray{file("elementaf")}})
	unlisted := asObject(d, widget("unlisted", 4)) // on no page, and no field has it
	lost := asObject(d, pdfDict{"/Type": pdfName("/Page"), "/MediaBox": pdfArray{0, 0, 9, 9}, "/Contents": stream(pdfDict{}, "straypage")})
	tree["/K"] = pdfArray{tree["/K"],
		asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/Form"), "/P": root, "/K": pdfDict{"/Type": pdfName("/OBJR"), "/Obj": unlisted}}),
		asObject(d, pdfDict{"/Type": pdfName("/StructElem"), "/S": pdfName("/P"), "/P": root, "/Pg": lost, "/K": 0})}
	d.catalog["/StructTreeRoot"] = root

	d.catalog["/Threads"] = pdfArray{thread}
	d.catalog["/AF"] = pdfArray{pdfDict{"/F": "d.txt", "/EF": pdfDict{"/F": stream(pdfDict{}, "catalogaf")}}}
	d.catalog["/Collection"] = pdfDict{"/D": mark("portfolio")}
	d.catalog["/PieceInfo"] = pdfDict{"/App": pdfDict{"/Private": mark("catalogpiece")}}
	d.catalog["/SpiderInfo"] = pdfDict{"/C": pdfArray{asObject(d, pdfDict{"/AU": mark("spider")})}}
	names, _ := resolveRefToDict(d.objects, d.catalog["/Names"])
	names["/Templates"] = pdfDict{"/Names": pdfArray{"one", asObject(d, pdfDict{"/Type": pdfName("/Template"), "/MediaBox": pdfArray{0, 0, 9, 9}, "/Contents": stream(pdfDict{}, "template")})}}
	names["/AP"] = asObject(d, pdfDict{"/Names": pdfArray{"look", form("namedlook")}})
	names["/AlternatePresentations"] = pdfDict{"/Names": pdfArray{"one", pdfDict{"/Type": pdfName("/SlideShow"), "/StartResource": mark("slides")}}}
	names["/IDS"] = pdfDict{"/Names": pdfArray{"id", asObject(d, pdfDict{"/S": pdfName("/SPS"), "/SI": pdfDict{"/AU": mark("ids")}})}}
	names["/URLS"] = pdfDict{"/Names": pdfArray{"u", asObject(d, pdfDict{"/S": pdfName("/SPS"), "/SI": pdfDict{"/AU": mark("urls")}})}}

	d.catalog["/PageLabels"] = pdfDict{"/Nums": pdfArray{0, pdfDict{"/P": mark("label")}}}
	item := pdfDict{"/Title": mark("bookmark"), "/Dest": pdfArray{on, pdfName("/Fit")}}
	itemRef := asObject(d, item)
	toLost := asObject(d, pdfDict{"/Title": "lost", "/Dest": pdfArray{lost, pdfName("/Fit")}, "/Prev": itemRef})
	item["/Next"] = toLost
	item["/Parent"] = asObject(d, pdfDict{"/First": itemRef, "/Last": toLost, "/Count": 2})
	d.objects[toLost.Num].Value.(pdfDict)["/Parent"] = item["/Parent"]
	d.catalog["/Outlines"] = item["/Parent"]
	return d
}

func allHiddenPlaces() []string {
	all := slices.Clone(visiblePlaces)
	for _, places := range hiddenPlaces {
		all = append(all, places...)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func without(all, gone []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return slices.Contains(gone, s) })
}

func TestWithHiddenDataHoldsEveryMark(t *testing.T) {
	checkHolds(t, saved(t, withHiddenData(t)), nil, append(marked(removedMark, allHiddenPlaces()...), keptMark+"-straylook"))
}

// Each option of Sanitize clears its places, whichever objects hold them, and
// nothing of the other options.
func TestSanitizeOptionsClearWhatTheySay(t *testing.T) {
	for _, tc := range []struct {
		option string
		opts   HiddenDataSanitizationOptions
		also   []string // that it clears besides its own places
		check  func(t *testing.T, res HiddenDataSanitizationResult)
	}{
		{"metadata", HiddenDataSanitizationOptions{RemoveMetadata: true}, nil, nil},
		{"attachments", HiddenDataSanitizationOptions{RemoveAttachments: true}, nil, func(t *testing.T, res HiddenDataSanitizationResult) {
			if res.AttachmentsRemoved != 7 {
				t.Errorf("AttachmentsRemoved = %d, want 7", res.AttachmentsRemoved)
			}
		}},
		{"private", HiddenDataSanitizationOptions{RemoveSearchIndexAndPrivateInfo: true}, nil, func(t *testing.T, res HiddenDataSanitizationResult) {
			if res.PrivateInfoRemoved != 11 {
				t.Errorf("PrivateInfoRemoved = %d, want 11", res.PrivateInfoRemoved)
			}
		}},
		{"forms", HiddenDataSanitizationOptions{FlattenForms: true}, nil, nil},
		// The form and the image are drawn no more, with what they hold; the
		// structure goes as a whole.
		{"images", HiddenDataSanitizationOptions{ConvertPagesToImages: true, ImageDPI: 36},
			[]string{"formpiece", "formmod", "imagemeta", "imagefile", "imageaf", "elementaf", "unlisted"}, nil},
	} {
		t.Run(tc.option, func(t *testing.T) {
			builtAndOpened(t, withHiddenData, func(t *testing.T, d *Document) {
				res, err := d.Sanitize(tc.opts)
				mustT(t, err)
				file := saved(t, d)
				gone := append(slices.Clone(hiddenPlaces[tc.option]), tc.also...)
				checkHolds(t, file, marked(removedMark, gone...), marked(removedMark, without(allHiddenPlaces(), gone)...))
				checkSavedFile(t, d, file)
				if tc.check != nil {
					tc.check(t, res)
				}
			})
		})
	}
}

// A file the document holds and does not use is not an attachment of it, nor is
// such a page something that was found in it.
func TestSanitizeCountsWhatIsInUse(t *testing.T) {
	d := NewDocument(200, 200)
	asObject(d, pdfDict{"/F": "x", "/EF": pdfDict{"/F": asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte(removedMark + "-unused"), Decoded: true})}})
	asObject(d, pdfDict{"/Type": pdfName("/Page"), "/MediaBox": pdfArray{0, 0, 9, 9}})
	res, err := d.Sanitize(HiddenDataSanitizationOptions{RemoveAttachments: true, RemoveSearchIndexAndPrivateInfo: true})
	mustT(t, err)
	if res.AttachmentsRemoved != 0 || res.PrivateInfoRemoved != 0 {
		t.Errorf("AttachmentsRemoved = %d, PrivateInfoRemoved = %d, want 0 and 0", res.AttachmentsRemoved, res.PrivateInfoRemoved)
	}
	checkHolds(t, saved(t, d), marked(removedMark, "unused"), nil)
}

// All the options together leave what a reader sees, with or without the
// pages turned into pictures.
func TestSanitizeAllLeavesWhatIsSeen(t *testing.T) {
	gone := marked(removedMark, without(allHiddenPlaces(), visiblePlaces)...)
	seen := marked(removedMark, visiblePlaces...)
	t.Run("pages as they are", func(t *testing.T) {
		builtAndOpened(t, withHiddenData, func(t *testing.T, d *Document) {
			_, err := d.Sanitize(AllHiddenDataSanitizationOptions())
			mustT(t, err)
			file := saved(t, d)
			// The viewports and the colorant of a page stay with its content.
			checkHolds(t, file, without(gone, marked(removedMark, "separation", "viewport", "geo")), append(seen, keptMark+"-straylook"))
			checkSavedFile(t, d, file)
		})
	})
	t.Run("pictures", func(t *testing.T) {
		builtAndOpened(t, withHiddenData, func(t *testing.T, d *Document) {
			_, err := SanitizeAllToImages(d, 36)
			mustT(t, err)
			file := saved(t, d)
			checkHolds(t, file, append(gone, keptMark+"-straylook"), seen)
			checkSavedFile(t, d, file)
		})
	})
}

// A widget no field has is drawn where it was, and one that is not shown is
// not drawn. The document may have no form at all.
func TestSanitizeFlattensWidgetsOutsideTheForm(t *testing.T) {
	for _, withForm := range []bool{true, false} {
		d := withHiddenData(t)
		if !withForm {
			delete(d.catalog, "/AcroForm")
		}
		before := renderOf(t, d)
		_, err := d.Sanitize(HiddenDataSanitizationOptions{FlattenForms: true})
		mustT(t, err)
		after := renderOf(t, reopened(t, saved(t, d)))
		if !bytes.Equal(before, after) {
			t.Errorf("with a form %v: the page looks different", withForm)
		}
		for _, a := range pageOf(t, d, 1).Annotations().All() {
			if a.AnnotationType() == AnnotationTypeWidget {
				t.Errorf("with a form %v: a widget is left: %v", withForm, a.annotationBaseRef().dict)
			}
		}
	}
}

func renderOf(t *testing.T, d *Document) []byte {
	t.Helper()
	var b bytes.Buffer
	mustT(t, pageOf(t, d, 1).RenderPNG(&b, RenderOptions{DPI: 72}))
	return b.Bytes()
}

// PDF/A-1 allows no embedded file, whatever names it.
func TestConvertToPDFA1DropsEveryEmbeddedFile(t *testing.T) {
	builtAndOpened(t, withHiddenData, func(t *testing.T, d *Document) {
		// One that nothing names, as another program's edit may leave it.
		asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/EmbeddedFile")}, Data: []byte(removedMark + "-orphan"), Decoded: true})
		_, err := d.ConvertToPDFA(PDFA1B)
		mustT(t, err)
		checkHolds(t, saved(t, d), marked(removedMark, append(without(hiddenPlaces["attachments"], []string{"portfolio"}), "orphan")...), nil)
	})
}

// What a conversion takes out is not left in the file as an object nothing
// uses.
func TestConvertToPDFADoesNotSaveWhatItRemoves(t *testing.T) {
	build := func(t *testing.T) *Document {
		d := NewDocument(200, 200)
		mustT(t, d.SetXMP(XMPMetadata{Title: "kept"}))
		script := func(name string) pdfRef {
			return asObject(d, pdfDict{"/S": pdfName("/JavaScript"),
				"/JS": asObject(d, &pdfStream{Dict: pdfDict{}, Data: []byte("// " + removedMark + "-" + name), Decoded: true})})
		}
		page := d.pages[0].Value.(pdfDict)
		page["/AA"] = asObject(d, pdfDict{"/O": pdfDict{"/S": pdfName("/URI"), "/URI": asObject(d, removedMark+"-opened")}})
		page["/Metadata"] = asObject(d, &pdfStream{Dict: pdfDict{"/Type": pdfName("/Metadata")}, Data: []byte(removedMark + "-pagemeta"), Decoded: true})
		d.catalog["/OpenAction"] = pdfDict{"/S": pdfName("/GoTo"), "/D": pdfArray{pdfRef{Num: d.pages[0].Num}, pdfName("/Fit")},
			"/Next": asObject(d, pdfArray{script("next"), pdfDict{"/S": pdfName("/URI"), "/URI": keptMark + "-uri"}})}
		d.catalog["/Names"] = pdfDict{"/JavaScript": asObject(d, pdfDict{"/Names": pdfArray{"one", script("named")}})}
		return d
	}
	for _, format := range []PDFAFormat{PDFA1B, PDFA2B, PDFA3B} {
		t.Run(format.String(), func(t *testing.T) {
			builtAndOpened(t, build, func(t *testing.T, d *Document) {
				_, err := d.ConvertToPDFA(format)
				mustT(t, err)
				file := saved(t, d)
				checkHolds(t, file, marked(removedMark, "opened", "pagemeta", "next", "named"), marked(keptMark, "uri"))
				checkSavedFile(t, d, file)
			})
		})
	}
}
