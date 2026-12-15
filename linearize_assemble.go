// SPDX-License-Identifier: MIT

package asposepdf

import "fmt"

// assembled holds the output object set and structural metadata produced by
// (*Document).assemble. Both the normal sequential writer (buildDocumentPDF)
// and the linearized writer (buildLinearizedPDF) consume it, so object IDs,
// the /Pages node, /Catalog, encryption state and the file header are computed
// in exactly one place.
type assembled struct {
	encState     *encryptState
	contentIDs   []int       // old object IDs, ascending
	remap        map[int]int // old ID -> output ID
	pagesObjID   int
	catalogObjID int
	infoObjID    int // 0 if no /Info
	refs         writerRefs
	encryptObjID int // 0 if not encrypted
	totalObjects int // exclusive upper bound (output IDs are 1..totalObjects-1)
	catalog      pdfDict
	header       string
}

// remapFn returns a reference-remapping function over the assembled id map. A
// number with no output object gives 0, which writeValue writes as null: PDF defines
// a reference to a missing object as null (ISO 32000-1 §7.3.10), and keeping the
// number would point it at whatever object has that number in the output.
func (a *assembled) remapFn() func(int) int {
	return func(n int) int {
		return a.remap[n]
	}
}

// assemble builds the full output object set: it injects signature, outline and
// named-destination objects, assigns sequential output IDs to every content
// object plus the structural /Pages, /Catalog, /Info and /Encrypt objects,
// patches each page's /Parent, and constructs the output /Catalog. It mutates
// d.objects (adding writer-built objects) exactly as the previous inline code
// in buildDocumentPDF did.
func (d *Document) assemble() (*assembled, error) {
	d.dropUnlinked()
	d.refreshShapedText()

	var encState *encryptState
	if d.preserved != nil {
		encState = d.preserved
	} else if d.encrypt != nil {
		var err error
		encState, err = newEncryptState(d.encrypt)
		if err != nil {
			return nil, fmt.Errorf("encrypt: %w", err)
		}
	}

	if d.sign != nil {
		d.buildSignatureObjects()
	}

	refs := d.injectWriterObjects()

	// The source file's own structure says nothing about this one: its cross-reference
	// streams hold stale offsets, and its object streams' members are objects already.
	for id, obj := range d.objects {
		if st, ok := obj.Value.(*pdfStream); ok {
			if t := dictGetName(st.Dict, "/Type"); t == "/XRef" || t == "/ObjStm" {
				delete(d.objects, id)
			}
		}
	}

	contentIDs := sortedObjectIDs(d.objects)
	remap := make(map[int]int, len(contentIDs))
	nextOut := 1
	for _, id := range contentIDs {
		remap[id] = nextOut
		nextOut++
	}
	pagesObjID := nextOut
	nextOut++
	catalogObjID := nextOut
	nextOut++
	var infoObjID int
	if d.info != nil {
		infoObjID = nextOut
		nextOut++
	}
	var encryptObjID int
	if encState != nil {
		encryptObjID = nextOut
		nextOut++
	}
	totalObjects := nextOut

	for _, page := range d.pages {
		if dict, ok := page.Value.(pdfDict); ok {
			dict["/Parent"] = pdfDirectRef{Num: pagesObjID}
		}
	}

	// Decided from the encryption state actually used, so a document opened
	// from an AES-256 file keeps its PDF 2.0 header, and from the XMP, like the
	// PDF/A-1 guard on object streams, so a PDF/A-4 document stays PDF 2.0.
	header := d.outputVersion(encState).header()

	catOut := d.outputCatalog(pdfDirectRef{Num: pagesObjID}, refs)

	return &assembled{
		encState:     encState,
		contentIDs:   contentIDs,
		remap:        remap,
		pagesObjID:   pagesObjID,
		catalogObjID: catalogObjID,
		infoObjID:    infoObjID,
		encryptObjID: encryptObjID,
		totalObjects: totalObjects,
		catalog:      catOut,
		header:       header,
		refs:         refs,
	}, nil
}

// writerRefs are the objects the writer builds afresh on every save: the
// outline tree and the named-destination tree, when they were loaded.
type writerRefs struct {
	outlines, ndTree, ndNames pdfRef
	added                     []*pdfObject // what the save put among the objects
	nextBefore, nextAfter     int          // d.nextID before and after that
}

// injectWriterObjects builds the outline and named-destination objects into
// d.objects, as every save does (full, linearized and incremental alike).
// They are the save's, not the document's: releaseWriterObjects takes them
// out again when it is done.
func (d *Document) injectWriterObjects() writerRefs {
	nextBefore := d.nextID
	outlinesRef, outlineObjs := buildOutlineObjects(d)
	for _, obj := range outlineObjs {
		d.objects[obj.Num] = obj
	}

	ndTreeRef, ndNamesDictRef, ndObjs := buildNamedDestTree(d)
	if ndTreeRef.Num != 0 {
		var preserved pdfDict
		switch v := d.catalog["/Names"].(type) {
		case pdfRef:
			if obj, ok := d.objects[v.Num]; ok {
				if dict, ok := obj.Value.(pdfDict); ok {
					preserved = pdfDict{}
					for k, val := range dict {
						if k != "/Dests" {
							preserved[k] = deepCopyValue(val)
						}
					}
				}
			}
		case pdfDict:
			preserved = pdfDict{}
			for k, val := range v {
				if k != "/Dests" {
					preserved[k] = deepCopyValue(val)
				}
			}
		}
		if len(preserved) > 0 {
			namesObj := ndObjs[1]
			if dict, ok := namesObj.Value.(pdfDict); ok {
				for k, val := range preserved {
					dict[k] = val
				}
			}
		}
	}
	for _, obj := range ndObjs {
		d.objects[obj.Num] = obj
	}
	return writerRefs{
		outlines: outlinesRef, ndTree: ndTreeRef, ndNames: ndNamesDictRef,
		added: append(outlineObjs, ndObjs...), nextBefore: nextBefore, nextAfter: d.nextID,
	}
}

// releaseWriterObjects takes out of d.objects what injectWriterObjects put
// there, and gives their numbers back. Left in, a second save wrote the first
// one's trees next to its own, with nothing naming them, and the count of the
// objects a save writes missed them before the first save and had them twice
// after it (GitHub issue #36). The numbers are given back only if no other
// object was made since, so that none is used twice.
func (d *Document) releaseWriterObjects(refs writerRefs) {
	for _, obj := range refs.added {
		if d.objects[obj.Num] == obj {
			delete(d.objects, obj.Num)
		}
	}
	if d.nextID == refs.nextAfter {
		d.nextID = refs.nextBefore
	}
}

// writerObjectCount is the number of objects injectWriterObjects makes.
func (d *Document) writerObjectCount() int {
	n := 0
	if root := d.outlinesRoot; root != nil && root.Count() > 0 {
		n = 1 // the root
		var items func(node *OutlineItemCollection)
		items = func(node *OutlineItemCollection) {
			for _, ch := range node.children {
				n++
				items(ch)
			}
		}
		items(root)
	}
	if namedDestTreeWritten(d) {
		n += 2 // the tree's one node and the /Names dictionary
	}
	return n
}

// outputCatalog builds the catalog the writer saves: d.catalog with /Pages
// set to pages and the rebuilt outline and named-destination trees.
func (d *Document) outputCatalog(pages pdfValue, refs writerRefs) pdfDict {
	catOut := make(pdfDict, len(d.catalog)+2)
	for k, v := range d.catalog {
		if k == "/Pages" {
			continue
		}
		catOut[k] = deepCopyValue(v)
	}
	catOut["/Type"] = pdfName("/Catalog")
	catOut["/Pages"] = pages
	if refs.outlines.Num != 0 {
		catOut["/Outlines"] = refs.outlines
	} else if d.outlinesRoot != nil {
		// The outline tree was loaded and emptied: the parsed /Outlines the
		// catalog still names would bring every removed bookmark back.
		delete(catOut, "/Outlines")
	}
	if refs.ndTree.Num != 0 {
		catOut["/Names"] = refs.ndNames
	}

	return catOut
}
