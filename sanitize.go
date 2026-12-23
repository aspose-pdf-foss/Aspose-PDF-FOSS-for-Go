// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"slices"
	"strings"
)

// HiddenDataSanitizationOptions configures (*Document).Sanitize. Mirrors
// Aspose.PDF for .NET's Aspose.Pdf.Security.HiddenDataSanitization.
// HiddenDataSanitizationOptions; this library composes it as a Document
// method (like Optimize/ConvertToPDFA/FlattenTransparency) rather than a
// separate executor object, since every operation the .NET HiddenDataSanitizer
// class performs already exists here as a primitive this type composes.
type HiddenDataSanitizationOptions struct {
	// RemoveMetadata clears the /Info dictionary and the XMP packet, the
	// metadata streams of everything else that may have one (pages, images,
	// forms, fonts), and the information of article threads (title, author).
	// A JPEG or JPEG 2000 image loses what its file says of it (Exif with the
	// place it was taken, XMP, IPTC, comments, thumbnails), and no pixel of
	// it changes; so does a JPEG written in a content stream (an inline
	// image) of a page, form, tiling pattern, Type3 glyph or annotation
	// appearance, whose stream is then written again: text found on such a
	// page before cannot be edited after. A JPEG keeps its color profile only when the image has no
	// /ColorSpace, which a reader then takes from the file. A JPEG 2000 file
	// keeps the profile of its colr box, which decoders read, and the
	// comments of its codestream are blanked in place, keeping their length.
	RemoveMetadata bool
	// RemoveAttachments drops every embedded file: document-level and
	// page-pinned ones, those associated with a page or another object
	// (/AF), and those a multimedia annotation plays, which plays nothing
	// after. A portfolio becomes an ordinary document.
	RemoveAttachments bool
	// RemoveJavaScriptsAndActions strips document-level and per-annotation
	// JavaScript and Launch actions.
	RemoveJavaScriptsAndActions bool
	// RemoveAnnotations applies any pending redactions (ApplyRedactions)
	// and then removes every remaining annotation from every page, except
	// form-field widgets: those are FlattenForms's job (deleting a widget
	// without also removing its field from /AcroForm/Fields would leave a
	// dangling reference). Set FlattenForms too to also clear forms.
	RemoveAnnotations bool
	// RemoveSearchIndexAndPrivateInfo removes /PieceInfo private
	// application data (a known privacy leak: Illustrator/InDesign's "PDF
	// compatibility" mode keeps the original editable artwork here even
	// in an otherwise-flattened PDF) wherever it is, and drops any embedded
	// file named like an Acrobat Catalog full-text search index (a *.pdx
	// attachment). What no viewer shows goes too: page thumbnails, which
	// may show a page as it was; page templates, which are hidden pages,
	// and pages taken out of the document and still in the file; named appearances and alternate presentations; and the record of a
	// web capture. Best-effort: Aspose does not document this option's
	// exact scope.
	RemoveSearchIndexAndPrivateInfo bool
	// FlattenForms bakes every form field's current appearance into page
	// content and removes the AcroForm (Document.Flatten). A widget on a
	// page that no field of the form has is baked as well, or removed when
	// it is hidden, and so is what the document says of its signatures
	// (permissions, validation data), which are no longer there.
	FlattenForms bool
	// FlattenLayers removes the optional-content (layer) configuration
	// and every layer-scoped resource reference, so content that used to
	// be conditionally hidden under a layer is unconditionally visible
	// and the layer dictionaries (including their /Name) become
	// unreachable. Limitation: only checks each page's own
	// /Resources/Properties, not a nested Form XObject's.
	FlattenLayers bool
	// ConvertPagesToImages replaces every page's content with a single
	// rasterized image at ImageDPI, discarding whatever vector/text
	// content survived every option above as a last line of defense. The
	// logical structure goes as a whole, since its elements carry text
	// for the content that is gone (alternate and replacement text): the
	// document is not tagged any more. So do the page thumbnails, what
	// else a page says of its content (metadata, private data, viewports),
	// and page templates and named appearances, which are not pictures. It
	// does not touch annotations (a sticky note's /Contents, an
	// attachment's bytes, an annotation's own /AA JavaScript) — combine
	// with RemoveAnnotations/RemoveAttachments/RemoveJavaScriptsAndActions
	// if those must go too. Runs after every other option. When set,
	// ImageCompressionOptions is ignored.
	ConvertPagesToImages bool
	// ImageDPI is the resolution used by ConvertPagesToImages; 0 -> 150.
	ImageDPI float64
	// ImageCompressionOptions, used only when ConvertPagesToImages is
	// false, recompresses the document's existing images in place.
	ImageCompressionOptions *ImageCompressionOptions
}

// ImageCompressionOptions configures the lossy recompression Sanitize
// applies to a document's existing images when ConvertPagesToImages is not
// set. Mirrors Aspose.PDF for .NET's ImageCompressionOptions (consumed by
// HiddenDataSanitizationOptions.ImageCompressionOptions); implemented here
// as a thin mapping onto the existing (*Document).OptimizeImages.
type ImageCompressionOptions struct {
	// ResizeImages downscales images above MaxResolution DPI. Leaving
	// MaxResolution at its zero value together with ResizeImages true is
	// rejected by Sanitize (it would otherwise silently downscale nothing).
	ResizeImages bool
	// MaxResolution is the DPI ceiling used when ResizeImages is set.
	MaxResolution float64
	// CompressImages converts opaque PNG images to JPEG.
	CompressImages bool
}

// AllHiddenDataSanitizationOptions returns every removal and flattening
// option enabled, leaving page rasterization and image compression off —
// either can noticeably change how the document looks, so the caller opts
// into ConvertPagesToImages/ImageDPI or ImageCompressionOptions separately.
// Mirrors Aspose.PDF for .NET's static HiddenDataSanitizationOptions.All().
func AllHiddenDataSanitizationOptions() HiddenDataSanitizationOptions {
	return HiddenDataSanitizationOptions{
		RemoveMetadata:                  true,
		RemoveAttachments:               true,
		RemoveJavaScriptsAndActions:     true,
		RemoveAnnotations:               true,
		RemoveSearchIndexAndPrivateInfo: true,
		FlattenForms:                    true,
		FlattenLayers:                   true,
	}
}

// HiddenDataSanitizationResult reports what Sanitize changed.
type HiddenDataSanitizationResult struct {
	MetadataRemoved    bool
	AttachmentsRemoved int
	ActionsRemoved     bool
	PrivateInfoRemoved int
	FormsFlattened     bool
	LayersRemoved      int
	RedactionsApplied  bool
	AnnotationsRemoved int
	PagesRasterized    int
	ImagesOptimized    int
}

// Sanitize removes hidden data per opts and returns a report of what
// changed. Mirrors the intent of Aspose.PDF for .NET's
// Aspose.Pdf.Security.HiddenDataSanitization.HiddenDataSanitizer +
// HiddenDataSanitizationOptions, composed here over this library's
// existing primitives (ClearInfo/ClearXMP, EmbeddedFiles, JavaScript/action
// stripping, ApplyRedactions, annotation deletion, Document.Flatten,
// optional-content removal, page rasterization, OptimizeImages) rather than
// new mechanics.
//
// Order: metadata -> attachments -> scripts/actions -> search index and
// private data -> flatten forms -> flatten layers -> apply redactions and
// remove annotations -> rasterize pages (or recompress existing images).
// Rasterization runs last, after every other step has already narrowed
// what there is to rasterize, matching Aspose's own ordering note.
// RemoveUnusedObjects runs once at the end when anything was removed,
// reclaiming whatever the steps above orphaned (OCG dictionaries,
// filespecs, action objects, …).
//
// On error, res still reports whatever an earlier step already completed
// in this call, including a step that failed partway through (e.g.
// ConvertPagesToImages: res.PagesRasterized counts the pages already
// rasterized in place before the failing one) — mirroring
// FlattenTransparency's own partial-progress-on-error convention.
func (d *Document) Sanitize(opts HiddenDataSanitizationOptions) (HiddenDataSanitizationResult, error) {
	defer d.holdDecoded().release()
	var res HiddenDataSanitizationResult
	// Pending text edits are drawn first: this rewrites page content.
	if err := d.ApplyTextChanges(); err != nil {
		return res, err
	}
	if opts.ImageDPI < 0 {
		return res, fmt.Errorf("asposepdf: Sanitize: ImageDPI must be >= 0, got %v", opts.ImageDPI)
	}
	if ico := opts.ImageCompressionOptions; ico != nil {
		if ico.MaxResolution < 0 {
			return res, fmt.Errorf("asposepdf: Sanitize: ImageCompressionOptions.MaxResolution must be >= 0, got %v", ico.MaxResolution)
		}
		if ico.ResizeImages && ico.MaxResolution == 0 {
			return res, fmt.Errorf("asposepdf: Sanitize: ImageCompressionOptions.ResizeImages is set but MaxResolution is 0, which would silently downscale nothing")
		}
	}

	didWork := false

	if opts.RemoveMetadata {
		d.ClearInfo()
		d.ClearXMP()
		d.removeObjectMetadata()
		d.removeImageFileMetadata()
		d.removeInlineImageMetadata()
		d.removeThreadInfo()
		res.MetadataRemoved = true
		didWork = true
	}

	if opts.RemoveAttachments {
		before := d.countEmbeddedFiles()
		d.removePDFAEmbeddedFiles()
		d.takeOut(d.catalog, "/Collection")
		res.AttachmentsRemoved = before - d.countEmbeddedFiles()
		didWork = true
	}

	if opts.RemoveJavaScriptsAndActions {
		d.stripPDFAActions(PDFA2B)
		res.ActionsRemoved = true
		didWork = true
	}

	if opts.RemoveSearchIndexAndPrivateInfo {
		res.PrivateInfoRemoved = d.removeSearchIndexAndPrivateInfo()
		didWork = true
	}

	if opts.FlattenForms {
		if err := d.Flatten(); err != nil {
			return res, fmt.Errorf("asposepdf: Sanitize: FlattenForms: %w", err)
		}
		if err := d.flattenStrayWidgets(); err != nil {
			return res, fmt.Errorf("asposepdf: Sanitize: FlattenForms: %w", err)
		}
		d.takeOut(d.catalog, "/Perms", "/DSS")
		res.FormsFlattened = true
		didWork = true
	}

	if opts.FlattenLayers {
		res.LayersRemoved = d.flattenLayers()
		didWork = true
	}

	if opts.RemoveAnnotations {
		if err := d.ApplyRedactions(); err != nil {
			return res, fmt.Errorf("asposepdf: Sanitize: RemoveAnnotations: %w", err)
		}
		res.RedactionsApplied = true
		res.AnnotationsRemoved = d.removeNonWidgetAnnotations()
		didWork = true
	}

	if opts.ConvertPagesToImages {
		dpi := opts.ImageDPI
		if dpi <= 0 {
			dpi = DefaultDPI
		}
		pages := d.Pages()
		for i, p := range pages {
			// The point here is that nothing but the picture remains.
			if err := p.flattenTransparency(dpi, false); err != nil {
				// Pages [0,i) were already rasterized in place before this
				// one failed -- report that partial progress rather than
				// silently claiming nothing happened.
				res.PagesRasterized = i
				if didWork || i > 0 {
					d.RemoveUnusedObjects()
				}
				return res, fmt.Errorf("asposepdf: Sanitize: ConvertPagesToImages: page %d: %w", p.Number(), err)
			}
		}
		res.PagesRasterized = len(pages)
		d.dropStructure()
		d.removeNames(hiddenContentNames...)
		d.dropStrayPages()
		didWork = true
	} else if ico := opts.ImageCompressionOptions; ico != nil && (ico.ResizeImages || ico.CompressImages) {
		maxDPI := 0.0
		if ico.ResizeImages {
			maxDPI = ico.MaxResolution
		}
		n, err := d.OptimizeImages(OptimizeImageOptions{MaxDPI: maxDPI, ConvertPNGToJPEG: ico.CompressImages})
		if err != nil {
			return res, fmt.Errorf("asposepdf: Sanitize: ImageCompressionOptions: %w", err)
		}
		res.ImagesOptimized = n
		didWork = true
	}

	if didWork {
		d.RemoveUnusedObjects()
	}
	return res, nil
}

// SanitizeAllToImages rasterizes every page of doc at dpi (0 -> 150) after
// removing every other kind of hidden data first. Mirrors Aspose.PDF for
// .NET's static HiddenDataSanitizer.SanitizeAllToImages.
func SanitizeAllToImages(doc *Document, dpi float64) (HiddenDataSanitizationResult, error) {
	opts := AllHiddenDataSanitizationOptions()
	opts.ConvertPagesToImages = true
	opts.ImageDPI = dpi
	return doc.Sanitize(opts)
}

// removeNonWidgetAnnotations deletes every annotation on every page except
// WidgetAnnotations (form fields, left to FlattenForms). Returns the count
// removed.
func (d *Document) removeNonWidgetAnnotations() int {
	removed := 0
	for _, p := range d.Pages() {
		promoteDirectAnnotations(p) // the collection lists objects only
		coll := p.Annotations()
		for _, a := range coll.All() {
			if a.AnnotationType() == AnnotationTypeWidget {
				continue
			}
			if coll.Delete(a) {
				removed++
			}
		}
	}
	return removed
}

// removeThreadInfo takes the information dictionary of every article thread,
// which is what /Info is to the document. The thread itself is a way to read
// the pages. Its beads name it too, listed in the catalog or not.
func (d *Document) removeThreadInfo() {
	threads := slices.Clone(d.resolveArray(d.catalog["/Threads"]))
	for _, p := range d.Pages() {
		for _, v := range d.resolveArray(p.pageDict()["/B"]) {
			bead, _ := resolveRefToDict(d.objects, v)
			threads = append(threads, bead["/T"])
		}
	}
	for _, v := range threads {
		thread, _ := resolveRefToDict(d.objects, v)
		d.takeOut(thread, "/I")
	}
}

// countEmbeddedFiles counts the attachments, as EmbeddedFiles and the file
// attachment annotations list them, and the other file specifications in use
// that hold a file.
func (d *Document) countEmbeddedFiles() int {
	names, pinned := d.EmbeddedFiles().All(), d.pdfaFileAttachmentAnnotations()
	seen := map[string]bool{}
	for _, f := range names {
		seen[dictIdentity(f.filespec)] = true
	}
	for _, a := range pinned {
		fs, _ := resolveRefToDict(d.objects, a.annotationBaseRef().dict["/FS"])
		seen[dictIdentity(fs)] = true
	}
	n := len(names) + len(pinned)
	inUse := d.reachableIDs(false)
	count := func(dict pdfDict) {
		if _, ok := dict["/EF"]; ok && !seen[dictIdentity(dict)] {
			seen[dictIdentity(dict)] = true
			n++
		}
	}
	walkDicts(d.catalog, count)
	for num, obj := range d.objects {
		if inUse[num] {
			walkDicts(obj.Value, count)
		}
	}
	return n
}

// flattenStrayWidgets does for the widgets still in the document after the
// form was flattened, which no field of it has, what that did for the others.
func (d *Document) flattenStrayWidgets() error {
	for _, p := range d.Pages() {
		promoteDirectAnnotations(p)
		for _, a := range p.Annotations().All() {
			if a.AnnotationType() != AnnotationTypeWidget {
				continue
			}
			if err := a.Flatten(); err != nil {
				return err
			}
		}
	}
	// The structure tree may name one that is on no page either.
	for num, obj := range d.objects {
		if dict, ok := obj.Value.(pdfDict); ok && isFieldWidget(dict) {
			d.dropAnnotation(num)
		}
	}
	return nil
}

// dropStrayPages deletes the pages that are not in the document and are kept
// in the file all the same, because a bookmark, a link or the structure tree
// names them: another program took them out of the page tree and no more. It
// returns how many there were.
func (d *Document) dropStrayPages() int {
	listed := make(map[*pdfObject]bool, len(d.pages))
	for _, p := range d.pages {
		listed[p] = true
	}
	inUse := d.reachableIDs(false)
	var stray []*pdfObject
	for num, obj := range d.objects {
		dict, _ := obj.Value.(pdfDict)
		if inUse[num] && dictGetName(dict, "/Type") == "/Page" && !listed[obj] {
			stray = append(stray, obj)
		}
	}
	for _, page := range stray {
		d.unlinkPage(page)
	}
	return len(stray)
}

// hiddenContentNames are the trees of the catalog's /Names that hold content
// no viewer shows by itself: page templates, appearance streams and slide
// shows.
var hiddenContentNames = []string{"/Templates", "/AP", "/AlternatePresentations"}

// removeNames takes trees out of the catalog's /Names, and returns how many
// there were.
func (d *Document) removeNames(keys ...string) int {
	names, _ := resolveRefToDict(d.objects, d.catalog["/Names"])
	return d.takeOut(names, keys...)
}

// removeSearchIndexAndPrivateInfo strips /PieceInfo (private,
// producer-specific application data) from whatever has it (the catalog,
// pages, Form XObjects), what no viewer shows (thumbnails, hidden content
// among the names, pages that are not in the document, the record of a web
// capture), and any embedded file named
// like an Acrobat Catalog full-text search index (*.pdx). Returns the number
// of items removed.
func (d *Document) removeSearchIndexAndPrivateInfo() int {
	n := 0
	d.pdfaWalkDicts(func(dict pdfDict) {
		if d.takeOut(dict, "/PieceInfo") > 0 {
			d.takeOut(dict, "/LastModified") // there for /PieceInfo
			n++
		}
	})
	n += d.dropStrayPages() + d.takeOut(d.catalog, "/SpiderInfo") + d.removeNames(hiddenContentNames...) + d.removeNames("/IDS", "/URLS")
	for _, p := range d.Pages() {
		n += d.takeOut(p.pageDict(), "/Thumb")
	}
	for _, name := range d.EmbeddedFiles().Names() {
		if strings.HasSuffix(strings.ToLower(name), ".pdx") && d.EmbeddedFiles().Remove(name) {
			n++
		}
	}
	pages := d.Pages()
	for _, fa := range d.pdfaFileAttachmentAnnotations() {
		if !strings.HasSuffix(strings.ToLower(fa.FileName()), ".pdx") {
			continue
		}
		idx := fa.PageIndex()
		if idx < 1 || idx > len(pages) {
			continue
		}
		if pages[idx-1].Annotations().Delete(fa) {
			n++
		}
	}
	return n
}

// flattenLayers removes the optional-content configuration
// (/Catalog/OCProperties) and drops every /Resources/Properties entry on
// every page that points at an OCG or OCMD, so content that used to be
// conditionally hidden under a layer is unconditionally visible — a
// missing /OCProperties means no optional content group is ever reported
// OFF (ocOffSet, render_oc.go). Returns the number of layers that existed
// before flattening; the now-unreachable layer dictionaries (and their
// /Name) are reclaimed by the caller's RemoveUnusedObjects pass.
func (d *Document) flattenLayers() int {
	n := len(d.Layers())
	if n == 0 {
		return 0
	}
	delete(d.catalog, "/OCProperties")
	for _, p := range d.Pages() {
		pd := p.pageDict()
		if pd == nil {
			continue
		}
		resources, ok := resolveRefToDict(d.objects, pd["/Resources"])
		if !ok {
			continue
		}
		props, ok := resolveRefToDict(d.objects, resources["/Properties"])
		if !ok {
			continue
		}
		for name, v := range props {
			dict, ok := resolveRefToDict(d.objects, v)
			if !ok {
				continue
			}
			switch dictGetName(dict, "/Type") {
			case "/OCG", "/OCMD":
				delete(props, name)
			}
		}
	}
	return n
}
