// SPDX-License-Identifier: MIT

// Package asposepdf is a pure Go PDF library — no CGo, no native
// dependencies, standard library only, MIT-licensed. It reads, creates,
// edits, renders, signs, encrypts, converts, and validates PDF documents.
//
// Capabilities include: page manipulation (split, merge, extract, rotate,
// N-up/booklet imposition); text extraction in reading order with layout,
// search (literal/regex) and replace; drawing text (with word wrap, Unicode,
// RTL/Arabic shaping), vector graphics (paths, gradients, tiling patterns)
// and tables with automatic pagination; a flow document generator; TrueType
// and OpenType font embedding with subsetting; AcroForm reading, filling,
// creation, styling and flattening with JSON/FDF/XFDF interchange; the full
// annotation family with generated appearance streams; encryption (RC4-128,
// AES-128, AES-256) and digital signatures (PKCS#7, PAdES, DocMDP
// certification, RFC 3161 timestamps, multiple signatures) with
// verification; bookmarks, named destinations, page labels, Info and XMP
// metadata, embedded files, optional-content layers; PDF/A validation and
// conversion, Tagged PDF authoring and PDF/UA validation; redaction;
// linearization (fast web view); and a unified size optimizer.
//
// Converters: render pages to PNG, JPEG, GIF, BMP and multi-page TIFF with
// the built-in dependency-free rasterizer; export documents to HTML (four
// modes, including fillable forms), SVG (true vector) and Markdown; convert
// Markdown (CommonMark + GFM, 652/652 official test suite), SVG and raster
// images to PDF. The ai subpackage adds AI copilots — summarization, OCR
// with a searchable-PDF pipeline, document Q&A and image description — over
// any OpenAI-compatible endpoint.
//
// The public API is shaped to mirror Aspose.PDF for .NET (Document, Page,
// TextFragment, Table, Form, OutlineItemCollection, …), adapted to Go
// idioms: error returns, io.Reader/io.Writer streams, and exported
// functions over constructors. Spec references follow ISO 32000-1 (PDF 1.7)
// and ISO 32000-2 (PDF 2.0).
package asposepdf

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
)

// Document is a PDF document. Operations directly mutate the receiver.
type Document struct {
	objects   map[int]*pdfObject // all PDF objects by ID
	pages     []*pdfObject       // ordered /Page objects
	pageCache []*Page            // cached live views by index, lazy-allocated
	pageMu    sync.Mutex         // guards pageCache, so Page is safe from several goroutines
	// lazy holds what a call decodes of the streams opening left encoded,
	// while it runs (holdDecoded, decodes).
	lazy atomic.Pointer[lazyDecodes]
	// importedPages remembers the Form XObject a page of another document
	// was imported as (ImportPage, PdfPageStamp), and importMaps the object
	// numbers given to each source's objects, so a page imported again, or
	// another page of the same source, reuses what is already here.
	importedPages map[pageImportKey]importedPage
	// formGroups are the transparency groups made of forms for translucent
	// stamps, by the number of the form (groupOfForm).
	formGroups map[int]int
	// colorBarInks caches the ink read from a colour bar's appearance;
	// listing annotations fills it, so colorBarMu guards it for readers on
	// several goroutines.
	colorBarInks map[colorBarInkKey]ColorsOfCMYK
	colorBarMu   sync.Mutex
	importMaps   map[*Document]map[int]int
	catalog      pdfDict                // /Catalog dict
	info         pdfDict                // /Info dict; nil = no metadata
	sourceName   string                 // base name of the file opened from; "" otherwise
	version      pdfVersion             // header version of the file opened from (or the highest appended); 0 = none
	versionSet   bool                   // version chosen by SetVersion: written as is, even below 1.4
	linearized   bool                   // the source file is linearized (IsLinearized)
	encrypt      *encryptConfig         // nil = no encryption
	preserved    *encryptState          // captured verbatim at OpenWithPassword time; nil after any explicit mutation
	nextID       int                    // next available object ID
	outlinesRoot *OutlineItemCollection // nil until first Outlines() call
	namedDests   *NamedDestinations     // nil until first NamedDestinations() call
	js           *JavaScriptCollection  // nil until first JavaScript() call
	tagged       *TaggedContent         // nil until first TaggedContent() call
	sign         *signConfig            // nil unless Sign() configured a digital signature
	source       []byte                 // raw bytes the document was opened from; nil for built docs (used by VerifySignatures for /ByteRange)
	repair       RepairReport           // what had to be reconstructed to open the file; zero when it parsed as written
	tableWrong   bool                   // the file's cross-reference table does not lead to an object the document uses; set while opening
	// revisionAppended marks a document whose source bytes already carry an
	// appended revision built in memory (AddValidationInfo). Rebuilding such a
	// document would drop that revision, so it is written back verbatim.
	revisionAppended bool

	// boundFragments are the text fragments drawn by a TextBuilder or found
	// by an absorber, whose edits are applied on save.
	boundFragments []*TextFragment
	// editGlyphCache keeps the glyph check's reading of a page between
	// applications while its content is unchanged (pageEditGlyphs).
	editGlyphCache map[editGlyphKey][]editGlyph
	boundSet       map[*TextFragment]struct{}
	// textBgNext is, per page (or form canvas) dictionary, the next id for
	// the marked-content section of a background a TextBuilder draws.
	textBgNext map[*pdfObject]int
	// liveForms are the XForm handles given out (CreateForm, Page.Forms,
	// ImportForm): their forms survive the cleanup after a text edit.
	liveForms map[*XForm]struct{}
	formsMu   sync.Mutex // guards liveForms: Page.Forms is safe from several goroutines

	// unlinked is what calls have taken out of the document since the
	// objects only it used were last dropped (dropUnlinked): the number of
	// each object named by a removed value, and the next object number at
	// the time. See unlinked.go.
	unlinked map[int]int
	// unlinkedPages and unlinkedAnnots are the pages and annotations deleted
	// since then: what they drew may be listed for other pages too. See
	// dropUndrawn.
	unlinkedPages, unlinkedAnnots []takenOut
	// unlinkedEntries is what a call took out of the resources of one page,
	// and other resources may list (see unlinkListed).
	unlinkedEntries map[entryKey]takenEntry
	// replaced are the objects calls replaced and may still be used, each
	// to be dropped on its own when nothing uses it (dropUnusedLater).
	replaced map[int]*pdfObject
	// gone is what the pages deleted since the structure tree was last
	// pruned had that the tree may name. See unlinked_pages.go.
	gone *pagesGone
	// goneWidgets has the form widgets of the pages deleted since the form
	// was last read (dropGoneFields). goneMu guards taking either record up,
	// which calls that only read a document do.
	goneWidgets map[int]bool
	goneMu      sync.Mutex
	// dropMu guards dropUnlinked, which the validations call, so that several
	// may run at once: the first drops, the others find nothing left to.
	dropMu sync.Mutex

	// redacting is what the redactions being applied changed that the
	// structure tree may stand for, while ApplyRedactions runs on a tagged
	// document (redact_structure.go).
	redacting *redactMarks

	// unlisted is what left the resources of the content a running call
	// rewrites (unlist); nil while none runs. See removed_listed.go.
	unlisted map[entryKey]pdfValue

	// signaturesRewritten marks a signed document a conversion has changed: the
	// next save rewrites the file, which its signatures do not cover.
	signaturesRewritten bool

	// compressObjects makes Save/WriteTo pack non-stream objects into object
	// streams and write a cross-reference stream (OptimizationOptions.CompressObjects).
	compressObjects bool

	// Captured at open time from the trailer, used by incremental save
	// (signing an existing PDF without rewriting it). Zero for built docs.
	catalogNum    int      // original /Root object number
	docID         pdfArray // original trailer /ID (carried into the incremental trailer)
	origSize      int      // original trailer /Size (new object numbers start here)
	encryptObjNum int      // original /Encrypt object number (0 if unencrypted)
	// encryptDict is the trailer's /Encrypt when the dictionary is written
	// there in place, which Table 15 allows; encryptObjNum is then 0
	// (pdf-go-62wr). sourceEncrypted tells either.
	encryptDict pdfDict
	infoNum     int // original trailer /Info object number (0 if none), repeated in appended trailers
	// sourceObjects is the number of indirect objects of the file opened
	// from: the entries of its cross-reference that are in use, its object
	// streams and cross-reference stream among them. Zero for a built
	// document, and once a conversion has made the document another.
	sourceObjects int

	// embeddedFonts lists every TTF loaded via LoadFont, in load order, so
	// (*Document).SubsetFonts can walk them and shrink each /FontFile2 to
	// only the glyphs that were actually drawn.
	embeddedFonts []*embeddedFont

	// formFonts maps an /AcroForm/DR/Font resource name (e.g. "Helv") to
	// the Go Font registered under it, so widget /AP generators can render
	// a field's styled text with the exact font the caller chose — including
	// embedded TTFs that FindFont can't reconstruct from a /BaseFont alone.
	// Populated by (*Form).ensureFont; nil until the first field is created
	// or styled. Not persisted: after a Save+Open round-trip it is empty and
	// generators fall back to resolving Standard 14 fonts from /DR/Font.
	formFonts map[string]Font

	// Phase 3b: SVG text font resolution callback (nil = heuristic only).
	svgFontResolver SVGFontResolver
}

// Open opens a PDF file and returns a Document. An encrypted file that needs
// no password to open (its user password is empty, as when only permissions
// are restricted) is opened and decrypted, as a viewer would; Permissions
// reports what it allows, and a Save keeps the encryption. ErrEncrypted is
// returned when a password is needed. It decrypts as leniently as
// OpenWithPassword does, unless OpenOptions.StrictDecryption is set.
//
// Example:
//
//	doc, err := asposepdf.Open("input.pdf")
func Open(path string, opts ...OpenOptions) (*Document, error) {
	data, err := readFile(path)
	if err != nil {
		return nil, fmt.Errorf("open PDF: %w", err)
	}
	return withSourceName(path)(OpenStream(bytes.NewReader(data), opts...))
}

// OpenOptions are what the Open functions take besides the file and what
// unlocks it.
type OpenOptions struct {
	// StrictDecryption opens an encrypted file only when every string and
	// stream it encrypts is ciphertext of its algorithm, as ISO 32000-1
	// §7.6.2 has it; the call returns ErrInvalidEncryptedData otherwise.
	// By default decryption is lenient (see OpenWithPassword), and a file can
	// so carry text in the clear among encrypted values unnoticed. For AES,
	// strict takes no value that is printable text, or no whole number of
	// blocks after its IV, or wrongly padded; for RC4, where any bytes are
	// ciphertext, it decrypts every string, so a string this library wrote
	// in the clear into a stream dictionary up to v0.19.6 reads as noise.
	// Exempt as the standard has them: signature /Contents, cross-reference
	// streams, and /Metadata under /EncryptMetadata false. A file opened so
	// and saved again is written whole and opens strictly. No effect on a
	// file that is not encrypted.
	StrictDecryption bool
}

// openOptions merges the options of a call; the last given wins.
func openOptions(opts []OpenOptions) OpenOptions {
	if len(opts) == 0 {
		return OpenOptions{}
	}
	return opts[len(opts)-1]
}

// withSourceName records the file a document was opened from.
func withSourceName(path string) func(*Document, error) (*Document, error) {
	return func(d *Document, err error) (*Document, error) {
		if err == nil {
			d.sourceName = filepath.Base(path)
		}
		return d, err
	}
}

// OpenStream reads a PDF from r and returns a Document. As Open, it opens an
// encrypted input whose user password is empty; it returns ErrEncrypted if a
// password is needed, in which case retry with OpenStreamWithPassword.
//
// Example:
//
//	doc, err := asposepdf.OpenStream(file)
func OpenStream(r io.Reader, opts ...OpenOptions) (*Document, error) {
	return openStreamCore(r, nil, openOptions(opts))
}

// OpenWithPassword opens a password-protected PDF file. Use Open for
// unencrypted files. The password is tried as both user and owner
// password; either unlocks the document for editing. Returns
// ErrInvalidPassword if it matches neither.
//
// Edit-in-place: the original /O, /U, /P, and /ID bytes from the file
// are preserved on the returned Document so a subsequent Save reuses them
// verbatim — BOTH the original user and owner passwords continue to work
// after re-save, and permissions are preserved bit-for-bit.  If you call
// SetPassword, SetPermissions, SetEncryption, or RemoveEncryption after
// open, the preserved state is discarded and the document is re-encrypted
// from the new configuration.
//
// Decryption is lenient, to read files that earlier versions of this library
// and other producers wrote with some strings in the clear: an AES string
// that is printable text or whose length is no multiple of 16 is taken as it
// is, an RC4 string of a stream dictionary as it is when it reads as text of
// 12 characters or more and would not once decrypted, and AES data whose
// padding is wrong or that is cut short as far as it decrypts. A file can so
// carry text in the clear among its encrypted strings, and nothing tells
// which; PDF encryption does not guard the integrity of a file in any case.
// OpenOptions.StrictDecryption refuses such a file instead.
//
// Example:
//
//	doc, err := asposepdf.OpenWithPassword("locked.pdf", "secret")
func OpenWithPassword(path, password string, opts ...OpenOptions) (*Document, error) {
	data, err := readFile(path)
	if err != nil {
		return nil, fmt.Errorf("open PDF: %w", err)
	}
	return withSourceName(path)(OpenStreamWithPassword(bytes.NewReader(data), password, opts...))
}

// OpenStreamWithPassword reads a password-protected PDF from r. Plain
// (unencrypted) PDFs are also accepted — the password is silently
// ignored — so this method is a safe drop-in for code that doesn't know
// up front whether the input is encrypted.
//
// See OpenWithPassword for the edit-in-place preservation semantics.
func OpenStreamWithPassword(r io.Reader, password string, opts ...OpenOptions) (*Document, error) {
	return openStreamCore(r, &openCredentials{password: &password}, openOptions(opts))
}

// OpenWithCertificate opens a PDF encrypted for certificate recipients
// (the public-key security handler, /Filter /Adobe.PubSec) using the
// recipient's certificate and its private key. The key is any
// crypto.Decrypter — an *rsa.PrivateKey satisfies it — so no .p12 file is
// required. Plain and password-protected files are rejected with a message
// pointing at the right entry point.
//
// Example:
//
//	doc, err := asposepdf.OpenWithCertificate("secret.pdf", cert, key)
func OpenWithCertificate(path string, cert *x509.Certificate, key crypto.Decrypter, opts ...OpenOptions) (*Document, error) {
	data, err := readFile(path)
	if err != nil {
		return nil, fmt.Errorf("open PDF: %w", err)
	}
	return withSourceName(path)(OpenStreamWithCertificate(bytes.NewReader(data), cert, key, opts...))
}

// OpenStreamWithCertificate reads a certificate-encrypted PDF from r.
// See OpenWithCertificate.
func OpenStreamWithCertificate(r io.Reader, cert *x509.Certificate, key crypto.Decrypter, opts ...OpenOptions) (*Document, error) {
	return openStreamCore(r, &openCredentials{cert: cert, key: key}, openOptions(opts))
}

// openCredentials carries whatever the caller supplied to unlock an
// encrypted document: a password (standard handler) or a certificate plus
// its private key (public-key handler).
type openCredentials struct {
	password *string
	cert     *x509.Certificate
	key      crypto.Decrypter
}

// openStreamCore is the shared implementation. cred == nil means "no
// credentials supplied"; an encrypted file then returns ErrEncrypted.
func openStreamCore(r io.Reader, cred *openCredentials, opts OpenOptions) (*Document, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read PDF: %w", err)
	}

	// Primary path: locate and parse the cross-reference table/stream, then
	// build the document. If anything in that chain fails — a missing or
	// corrupt xref, or a catalog/page tree that doesn't resolve (e.g. an
	// off-by-one xref subsection) — fall back to reconstructing the xref by
	// scanning the file for object headers and retry. ErrEncrypted is not a
	// failure to recover from: the file parsed fine, it just needs a password.
	// Nor is a failure to set up decryption (wrong password, unsupported
	// handler): /Encrypt was read, so the xref is sound, and a file with only
	// a cross-reference stream has no `trailer` keyword for reconstruction to
	// recover /Encrypt from — the retry would open the ciphertext as a plain
	// document, whatever the password.
	var firstErr error
	var primaryTrailer pdfDict
	// fromTable is the document built from a table with an entry that does
	// not lead to its object — at its offset is another object or none —
	// for an object the document uses (pdf-go-niy7). Such a table is
	// rebuilt, as one that cannot be read is; fromTable, with nothing read
	// for the entries that are wrong, is the answer when rebuilding fails
	// or loses pages, so that no file opens worse for it.
	var fromTable *Document
	// One budget for everything it takes to open the file: what an attempt
	// that failed decoded is not there for the next.
	budget := newOpenBudget(len(data))
	// primary builds the document from the file's own cross-reference table;
	// done reports that the answer, document or error, is final.
	primary := func(data []byte) (doc *Document, done bool, err error) {
		startOff, err := findStartXRef(data)
		if err != nil {
			return nil, false, err
		}
		xref, trailer, err := parseXRef(data, startOff, budget)
		if err != nil {
			return nil, false, err
		}
		if primaryTrailer == nil {
			primaryTrailer = trailer
		}
		doc, err = buildWithEmptyUserPassword(data, xref, trailer, cred, opts, budget)
		if err == nil {
			doc.source = data
			doc.ownStreams(len(data))
			doc.version = headerVersion(data)
			doc.linearized = fileIsLinearized(data)
			if doc.tableWrong {
				if fromTable == nil {
					fromTable = doc
				}
				return nil, false, errors.New("the cross-reference table does not lead to an object in use")
			}
			return doc, true, nil
		}
		if errors.Is(err, ErrEncrypted) {
			return nil, true, err
		}
		var setupErr *encryptionSetupError
		if errors.As(err, &setupErr) {
			return nil, true, setupErr.err
		}
		return nil, false, err
	}
	doc, done, err := primary(data)
	if done {
		return doc, err
	}
	firstErr = err
	// A file whose header is not at its start, as in a PDF wrapped in a signed
	// container (.p7m), counts its offsets from %PDF, as readers take them; read
	// from the start of the file, every offset missed (pdf-go-47d9).
	if base := pdfHeaderOffset(data); base > 0 {
		if doc, done, err := primary(data[base:]); done {
			return doc, err
		}
	}

	var trailerSynthesised bool
	xref, trailer, rerr := reconstructXRef(data, &trailerSynthesised, budget)
	if rerr != nil {
		if fromTable != nil {
			return fromTable, nil
		}
		return nil, fmt.Errorf("parse PDF: %w", coalesceErr(firstErr, rerr))
	}
	// The file's own trailer parsed but the document did not build from it
	// (e.g. /Encrypt could not be fetched through a broken xref); its /Encrypt
	// and /ID still describe the file, so carry them into the rebuilt trailer.
	for _, k := range []string{"/Encrypt", "/ID"} {
		if v, ok := primaryTrailer[k]; ok {
			if _, has := trailer[k]; !has {
				trailer[k] = v
			}
		}
	}
	doc, derr := buildWithEmptyUserPassword(data, xref, trailer, cred, opts, budget)
	if fromTable != nil && (derr != nil || len(doc.pages) < len(fromTable.pages)) {
		return fromTable, nil
	}
	if derr != nil {
		if errors.Is(derr, ErrEncrypted) {
			return nil, derr
		}
		var setupErr *encryptionSetupError
		if errors.As(derr, &setupErr) {
			return nil, setupErr.err
		}
		return nil, fmt.Errorf("parse PDF: %w", coalesceErr(firstErr, derr))
	}
	doc.source = data
	doc.ownStreams(len(data))
	doc.version = headerVersion(data)
	doc.linearized = fileIsLinearized(data)
	// The file did not parse as written; record what it took to open it so
	// the caller can report the damage (see repair.go).
	doc.repair.XRefReconstructed = true
	doc.repair.ObjectsRecovered = len(xref.entries)
	doc.repair.TrailerRecovered = trailerSynthesised
	return doc, nil
}

// buildWithEmptyUserPassword is buildFromXRef, except that with no
// credentials an encrypted file is tried with the empty user password
// (pdf-go-sso1): a file protected only by an owner password restricts what
// may be done with it but needs no password to open, and every viewer opens
// it without asking. ErrEncrypted stays the answer when a password is
// actually needed, or the file is encrypted for certificate recipients.
func buildWithEmptyUserPassword(data []byte, xref *xrefTable, trailer pdfDict, cred *openCredentials, opts OpenOptions, budget *openBudget) (*Document, error) {
	doc, err := buildFromXRef(data, xref, trailer, cred, opts, budget)
	if cred != nil || !errors.Is(err, ErrEncrypted) {
		return doc, err
	}
	empty := ""
	doc, err = buildFromXRef(data, xref, trailer, &openCredentials{password: &empty}, opts, budget)
	if err == nil || errors.Is(err, ErrInvalidEncryptedData) {
		return doc, err
	}
	return nil, ErrEncrypted
}

// coalesceErr returns the first non-nil error, preferring first.
func coalesceErr(first, second error) error {
	if first != nil {
		return first
	}
	return second
}

// buildFromXRef assembles a Document from a parsed (or reconstructed)
// cross-reference table and trailer. Returns ErrEncrypted (unwrapped) when
// the file is encrypted and no password was supplied. Streams are decoded
// within budget.
func buildFromXRef(data []byte, xref *xrefTable, trailer pdfDict, cred *openCredentials, opts OpenOptions, budget *openBudget) (*Document, error) {
	raw := newRawDocumentBudget(data, xref, trailer, budget)

	// pendingEncrypt is set when the file was opened with a password so
	// that the resulting Document re-encrypts on Save by default.
	var pendingEncrypt *encryptConfig
	var pendingPreserved *encryptState
	var encryptDict pdfDict

	if encVal, ok := trailer["/Encrypt"]; ok {
		if cred == nil {
			return nil, ErrEncrypted
		}
		// The dictionary is an object, or in place in the trailer, which is
		// never encrypted (pdf-go-62wr: it was refused). The object is not
		// encrypted either, so it is read before decryption is set up.
		var encRef pdfRef
		encDict, inPlace := encVal.(pdfDict)
		if !inPlace {
			ref, ok := encVal.(pdfRef)
			if !ok {
				return nil, fmt.Errorf("/Encrypt is neither a dictionary nor a reference to one")
			}
			encObj, err := raw.getObject(ref.Num)
			if err != nil {
				return nil, fmt.Errorf("read /Encrypt: %w", err)
			}
			if encDict, ok = encObj.Value.(pdfDict); !ok {
				return nil, fmt.Errorf("/Encrypt is not a dict")
			}
			encRef = ref
		} else {
			encryptDict = encDict
		}
		state, err := buildDecryptState(encDict, trailer, cred)
		if err != nil {
			return nil, &encryptionSetupError{err: err}
		}
		state.strict = opts.StrictDecryption
		raw.decryptWith(state, encRef.Num)
		// Capture the parsed encryptState verbatim so re-Save can reuse the
		// original /O, /U, /P, and /ID bytes without re-deriving from a single
		// password.  Both original passwords (user and owner) continue to work
		// because neither hash has changed.
		pendingPreserved = state
		// Also build a minimal encryptConfig so that callers who immediately
		// query Permissions() get a correct answer, and so the encrypt!=nil
		// sentinel works. The supplied password is stored as both slots —
		// it's only consulted if the user explicitly calls SetPassword et al.
		// and thereby clears pendingPreserved.
		pendingEncrypt = &encryptConfig{
			permissions:    state.permissions,
			hasPermissions: true,
		}
		if cred.password != nil {
			pendingEncrypt.userPassword = *cred.password
			pendingEncrypt.ownerPassword = *cred.password
		}
	}

	objects, err := parseAllObjectsFrom(raw)
	if err != nil {
		return nil, err
	}
	if raw.invalidData != nil {
		// Final: a rebuilt cross-reference table reads the same objects.
		return nil, &encryptionSetupError{err: raw.invalidData}
	}

	resolveIndirectStreamFilters(objects, raw.eager)

	// /Encrypt object — drop it from the working set; the writer rebuilds
	// /Encrypt from d.encrypt on save (or omits it for plain saves).
	if raw.encState != nil {
		delete(objects, raw.encryptObjNum)
	}

	catalog, err := extractCatalog(objects, trailer)
	if err != nil {
		return nil, err
	}

	pages, err := resolvePageTree(objects, catalog)
	if err != nil {
		return nil, fmt.Errorf("read pages: %w", err)
	}
	pageTreeRecovered := false
	if len(pages) == 0 && !pageTreeDeclaredEmpty(objects, catalog) {
		if pages = recoverPagesWithoutTree(objects); len(pages) > 0 {
			pageTreeRecovered = true
		}
	}
	// Before the page tree's nodes go: a page may be reached only through them.
	roots := []pdfValue{trailer}
	for _, p := range pages {
		roots = append(roots, p.Value)
	}
	tableWrong := raw.usesMisplaced(objects, roots...)

	// Remove structural page-tree and catalog objects — the writer rebuilds them.
	// Keeping them would produce orphaned /Pages nodes that fail validation.
	for id, obj := range objects {
		if d, ok := obj.Value.(pdfDict); ok {
			switch dictGetName(d, "/Type") {
			case "/Pages", "/Catalog":
				delete(objects, id)
			}
		}
	}

	// The information dictionary is the document's from here on, and a save
	// writes it as an object of its own, as it does the catalog. Left among
	// the objects it was written twice, so every open and save added an
	// object to the file, and after ClearInfo or SetInfo the file still held
	// the dictionary that was replaced (GitHub issue #36). Its number is not
	// given to a new object: an incremental save writes the dictionary under
	// it. Where something else in the file refers to the object it stays one:
	// in four files of the test corpus a catalog entry, private data of a
	// page, or a bookmark the trailer names as /Info by mistake.
	info, nextID := extractInfo(objects, trailer), maxObjectID(objects)+1
	if r, ok := trailer["/Info"].(pdfRef); ok && info != nil && !refersTo(objects, catalog, r.Num) {
		delete(objects, r.Num)
	}

	doc := &Document{
		objects:   objects,
		pages:     pages,
		catalog:   catalog,
		info:      info,
		nextID:    nextID,
		encrypt:   pendingEncrypt,
		preserved: pendingPreserved,
		repair:    RepairReport{PageTreeRecovered: pageTreeRecovered},

		tableWrong: tableWrong,
	}
	// Capture trailer facts needed for incremental save (Document.Sign on an
	// existing PDF appends a revision rather than rewriting).
	if r, ok := trailer["/Root"].(pdfRef); ok {
		doc.catalogNum = r.Num
	}
	if id, ok := trailer["/ID"].(pdfArray); ok {
		doc.docID = id
	}
	if r, ok := trailer["/Info"].(pdfRef); ok {
		doc.infoNum = r.Num
	}
	if sz := dictGetInt(trailer, "/Size"); sz > 0 {
		doc.origSize = sz
	}
	if doc.origSize < doc.nextID {
		doc.origSize = doc.nextID
	}
	for n, e := range xref.entries {
		if n != 0 && !e.Free {
			doc.sourceObjects++
		}
	}
	doc.encryptObjNum = raw.encryptObjNum
	doc.encryptDict = encryptDict
	return doc, nil
}

// PageCount returns the number of pages in the document.
func (d *Document) PageCount() int {
	return len(d.pages)
}

// Pages returns a live view of all pages in the document.
func (d *Document) Pages() []*Page {
	pages := make([]*Page, len(d.pages))
	for i := range d.pages {
		p, _ := d.Page(i + 1) // uses cache
		pages[i] = p
	}
	return pages
}

// Page returns a live view of the page at the given 1-based number.
func (d *Document) Page(n int) (*Page, error) {
	if n < 1 || n > len(d.pages) {
		return nil, fmt.Errorf("page number %d out of range (1..%d)", n, len(d.pages))
	}
	index := n - 1
	// Reading a document from several goroutines is safe (GitHub issue #26
	// point 2): the cache is the one thing a read fills.
	d.pageMu.Lock()
	defer d.pageMu.Unlock()
	// Lazily allocate and grow the page cache. Pages added after the cache
	// was first populated (via AddBlankPage etc.) extend len(d.pages) past the
	// cache length, so we must resize before indexing.
	if len(d.pageCache) < len(d.pages) {
		grown := make([]*Page, len(d.pages))
		copy(grown, d.pageCache)
		d.pageCache = grown
	}
	if d.pageCache[index] == nil {
		d.pageCache[index] = &Page{doc: d, index: index}
	}
	return d.pageCache[index], nil
}

// Append adds all pages from others to this document, merging their objects.
// Nil arguments are silently skipped.
//
// Example:
//
//	doc1, _ := asposepdf.Open("part1.pdf")
//	doc2, _ := asposepdf.Open("part2.pdf")
//	doc1.Append(doc2)
//	doc1.Save("combined.pdf")
//
// Pending edits to text fragments of the receiver and of every source are
// applied first (ApplyTextChanges); an error there appends nothing.
func (d *Document) Append(others ...*Document) error {
	if err := d.ApplyTextChanges(); err != nil {
		return err
	}
	for _, other := range others {
		if other != nil {
			if err := other.ApplyTextChanges(); err != nil {
				return err
			}
			// Every object of a source is copied: not what it has removed.
			other.dropUnlinked()
		}
	}
	for _, other := range others {
		if other == nil {
			continue
		}
		// The appended pages may use features of their own file's version.
		d.version = max(d.version, other.version)
		// Build ID mapping: other's object IDs → new IDs in d, in the order
		// of the old ones, so that the file written is the same every run.
		idMap := make(map[int]int, len(other.objects))
		for _, oldID := range sortedObjectIDs(other.objects) {
			idMap[oldID] = d.nextID
			d.nextID++
		}
		// Copy objects with rewritten refs.
		for oldID, obj := range other.objects {
			newID := idMap[oldID]
			d.objects[newID] = &pdfObject{
				Num:   newID,
				Gen:   obj.Gen,
				Value: rewriteRefs(obj.Value, idMap),
			}
			d.ownStream(d.objects[newID].Value)
		}
		// Add pages (using new IDs).
		for _, page := range other.pages {
			d.pages = append(d.pages, d.objects[idMap[page.Num]])
		}
	}
	return nil
}

// RemoveUnusedObjects removes objects from the document that are not
// reachable from any page or from the document catalog (/Root). The catalog
// is a GC root in its own right — /Metadata, /OutputIntents, /AcroForm,
// /StructTreeRoot, /Names and similar catalog-only-referenced content is
// never dropped just because no page happens to reference it too. Returns
// the number of objects removed.
func (d *Document) RemoveUnusedObjects() int {
	return d.removeUnused(false)
}

// sweepUnused is the RemoveUnusedObjects pass an operation runs on its own
// (ReplaceText, ApplyRedactions, FlattenTransparency) to drop the content it
// replaced. It keeps the fonts loaded into the document in this session: a
// font loaded for later drawing (ReplaceOptions.Font, a face kept for the
// next AddText) is used by no page yet, and deleting it left the next text
// drawn with it pointing at nothing (pdf-go-2tdw).
func (d *Document) sweepUnused() int {
	return d.removeUnused(true)
}

func (d *Document) removeUnused(keepSessionFonts bool) int {
	d.dropGoneFields()
	d.pruneStructure()
	d.unlinkRebuilt()
	if d.tookOut() {
		d.dropUndrawn(d.reachableIDs(false))
	}
	reachable := d.reachableIDs(keepSessionFonts)
	// Everything not in use goes, what calls have taken out included.
	d.unlinked, d.replaced = nil, nil

	removed := 0
	for id := range d.objects {
		if !reachable[id] {
			delete(d.objects, id)
			removed++
		}
	}
	d.forgetLostFonts()
	return removed
}

// catalogKeyRebuiltByWriter reports whether the writer replaces a catalog
// entry rather than copying it, so what the parsed value points at is not in
// use. /Pages always: the page tree is rebuilt from d.pages, and its old
// object number is free for reuse on a reopened file — following it would
// keep whatever new object took the number. /Outlines once the outline tree
// has been loaded into memory: the writer then builds a fresh tree from it,
// and the parsed one is dead weight.
func catalogKeyRebuiltByWriter(d *Document, key string) bool {
	switch key {
	case "/Pages":
		return true
	case "/Outlines":
		return d.outlinesRoot != nil
	}
	return false
}

// SetPassword configures the document to be encrypted when saved.
// userPassword is required to open; ownerPassword controls permissions.
// If ownerPassword is empty, it defaults to userPassword.
//
// Password encoding: The password bytes are passed unchanged to the PDF
// Standard Security Handler (RC4-128, V=2 R=3). For ASCII passwords this
// matches both the PDF specification and every major PDF viewer. For
// non-ASCII passwords the raw UTF-8 bytes are used, which is compatible
// with pypdf 6.x and Adobe Acrobat DC but may not be accepted by strictly
// legacy PDFDocEncoding-only viewers (e.g. Adobe Reader 9 and older).
// For international passwords with guaranteed interop, AES-256 (R=6) is
// the only complete solution — not yet supported by this library.
//
// Example:
//
//	doc.SetPassword("secret", "")
//	doc.Save("encrypted.pdf")
func (d *Document) SetPassword(userPassword, ownerPassword string) {
	d.preserved = nil // explicit mutation overrides preserved state
	if d.encrypt == nil {
		d.encrypt = &encryptConfig{}
	}
	d.encrypt.userPassword = userPassword
	d.encrypt.ownerPassword = ownerPassword
}

// SetPermissions configures what operations a viewer allows on the
// encrypted document (printing, copying, modifying, etc.). Permissions
// only take effect if the document is also encrypted — call SetPassword
// to set the user and owner passwords. If SetPermissions is never called,
// all operations are allowed by default, matching the historical behavior.
//
// Example:
//
//	doc.SetPassword("secret", "owner-secret")
//	doc.SetPermissions(asposepdf.Permissions{AllowPrint: true, AllowCopy: true})
//	doc.Save("restricted.pdf")
func (d *Document) SetPermissions(p Permissions) {
	d.preserved = nil // explicit mutation overrides preserved state
	if d.encrypt == nil {
		d.encrypt = &encryptConfig{}
	}
	d.encrypt.permissions = p.toPDFBits()
	d.encrypt.hasPermissions = true
}

// Permissions returns the viewer-permission settings currently configured
// on this document, plus a boolean indicating whether the document is
// configured for encryption at all. For a document opened via
// OpenWithPassword, the permissions reflect the /P value read from the
// original file. Returns the zero Permissions and false for unencrypted
// documents.
func (d *Document) Permissions() (Permissions, bool) {
	if d.encrypt == nil {
		return Permissions{}, false
	}
	bits := d.encrypt.effectivePermissions()
	return permissionsFromPDFBits(bits), true
}

// RemoveEncryption clears any previously configured encryption (passwords
// and permissions) so the next Save produces a plaintext PDF. This is the
// way to "decrypt" an encrypted file via the public API: open with a
// password, call RemoveEncryption, save.
//
// Example:
//
//	doc, _ := asposepdf.OpenWithPassword("locked.pdf", "secret")
//	doc.RemoveEncryption()
//	doc.Save("plain.pdf")
func (d *Document) RemoveEncryption() {
	d.preserved = nil // explicit mutation overrides preserved state
	d.encrypt = nil
}

// ChangePassword re-encrypts the document with new passwords on the next Save,
// keeping the current encryption algorithm and permissions. The document must
// already be open and decrypted (via OpenWithPassword / OpenStreamWithPassword)
// — the password that unlocked it is the "old" password. If newOwnerPassword is
// empty it defaults to newUserPassword. Returns an error if the document is not
// encrypted; to encrypt a plaintext document use SetPassword / SetEncryption.
// Mirrors Aspose.PDF for .NET's Document.ChangePasswords.
//
// Example:
//
//	doc, _ := asposepdf.OpenWithPassword("locked.pdf", "old")
//	doc.ChangePassword("new", "")
//	doc.Save("locked.pdf")
func (d *Document) ChangePassword(newUserPassword, newOwnerPassword string) error {
	var (
		alg      EncryptionAlgorithm
		permBits int32
		hasPerms bool
	)
	switch {
	case d.preserved != nil:
		// The original /Encrypt parsed at open time carries the true algorithm
		// and /P bits — preserve both so only the passwords change.
		alg, permBits, hasPerms = d.preserved.algorithm, d.preserved.permissions, true
	case d.encrypt != nil:
		alg, permBits, hasPerms = d.encrypt.algorithm, d.encrypt.permissions, d.encrypt.hasPermissions
	default:
		return fmt.Errorf("ChangePassword: document is not encrypted (use SetPassword or SetEncryption)")
	}
	if newOwnerPassword == "" {
		newOwnerPassword = newUserPassword
	}
	d.preserved = nil // re-encrypt from the new config rather than reuse originals
	d.encrypt = &encryptConfig{
		algorithm:      alg,
		userPassword:   newUserPassword,
		ownerPassword:  newOwnerPassword,
		permissions:    permBits,
		hasPermissions: hasPerms,
	}
	return nil
}

// SetEncryption configures every encryption-related setting at once from
// an EncryptionOptions struct. It replaces any prior configuration set by
// SetPassword or SetPermissions. See EncryptionOptions for field-level
// semantics; nil Permissions means "grant all".
//
// SetPassword and SetPermissions remain convenient for one-liner updates
// and compose cleanly either before or after SetEncryption.
//
// Example:
//
//	doc.SetEncryption(asposepdf.EncryptionOptions{
//	    UserPassword:  "user",
//	    OwnerPassword: "owner",
//	    Permissions:   &asposepdf.Permissions{AllowPrint: true, AllowCopy: true},
//	})
//	doc.Save("restricted.pdf")
func (d *Document) SetEncryption(opts EncryptionOptions) {
	d.preserved = nil // explicit mutation overrides preserved state
	cfg := &encryptConfig{
		algorithm:     opts.Algorithm, // zero value = EncryptionAlgAES128
		userPassword:  opts.UserPassword,
		ownerPassword: opts.OwnerPassword,
	}
	if opts.Permissions != nil {
		cfg.permissions = opts.Permissions.toPDFBits()
		cfg.hasPermissions = true
	}
	if len(opts.Recipients) > 0 {
		cfg.recipients = append([]Recipient(nil), opts.Recipients...)
	}
	d.encrypt = cfg
}

// WriteTo writes the document to w. It implements io.WriterTo.
func (d *Document) WriteTo(w io.Writer) (int64, error) {
	if d.revisionAppended {
		// Edits pending then would be lost: ApplyTextChanges refuses them.
		if err := d.ApplyTextChanges(); err != nil {
			return 0, err
		}
		n, err := w.Write(d.source)
		return int64(n), err
	}
	if len(d.pages) == 0 {
		return 0, fmt.Errorf("document has no pages")
	}
	data, err := buildDocumentPDF(d)
	if err != nil {
		return 0, err
	}
	n, err := w.Write(data)
	return int64(n), err
}

// Save writes the document to outputPath.
func (d *Document) Save(outputPath string) error {
	f, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	if _, err := d.WriteTo(f); err != nil {
		_ = f.Close() // best-effort; the write error takes precedence
		return err
	}
	// The file was written for output: a failed Close can mean lost data,
	// so its error is returned rather than ignored.
	return f.Close()
}

// validateRange validates from/to against [1, total].
func validateRange(from, to, total int) (int, int, error) {
	if from < 1 || from > total {
		return 0, 0, fmt.Errorf("page range from=%d out of bounds (1..%d)", from, total)
	}
	if to < 1 || to > total {
		return 0, 0, fmt.Errorf("page range to=%d out of bounds (1..%d)", to, total)
	}
	if from > to {
		return 0, 0, fmt.Errorf("invalid page range: from=%d > to=%d", from, to)
	}
	return from, to, nil
}

// resolvePageIndices converts 1-based page numbers to 0-based indices.
// If pageNums is empty, returns all indices. Duplicates are silently removed.
func resolvePageIndices(total int, pageNums []int) ([]int, error) {
	if len(pageNums) == 0 {
		indices := make([]int, total)
		for i := range indices {
			indices[i] = i
		}
		return indices, nil
	}
	seen := make(map[int]bool, len(pageNums))
	indices := make([]int, 0, len(pageNums))
	for _, n := range pageNums {
		if n < 1 || n > total {
			return nil, fmt.Errorf("page number %d out of range (1..%d)", n, total)
		}
		if !seen[n] {
			seen[n] = true
			indices = append(indices, n-1)
		}
	}
	return indices, nil
}

// resolveIndirectStreamFilters materialises indirect /Filter and /DecodeParms
// references in stream dictionaries (ISO 32000-1 §7.3.8.2 allows them, e.g.
// /Filter 11 0 R → [/ASCII85Decode /RunLengthDecode]) and decodes streams the
// parse-time pass had to leave raw because the filter chain wasn't visible
// while the referenced object was still unparsed.
func resolveIndirectStreamFilters(objects map[int]*pdfObject, budget *eagerBudget) {
	for _, num := range slices.Sorted(maps.Keys(objects)) { // as parseAllObjectsFrom: the budget is shared
		obj := objects[num]
		st, ok := obj.Value.(*pdfStream)
		if !ok {
			continue
		}
		resolveIndirectStreamKeys(objects, st.Dict)
		if st.Decoded {
			continue
		}
		changed := false
		for _, key := range []string{"/Filter", "/DecodeParms", "/DP"} {
			v, ok := st.Dict[key]
			if !ok {
				continue
			}
			if rv, didChange := resolveValueShallow(objects, v); didChange && filterValueOK(key, rv) {
				st.Dict[key], v = rv, rv
				changed = true
			}
			if key == "/Filter" {
				continue
			}
			if rv, didChange := resolveParmValues(objects, v); didChange {
				st.Dict[key] = rv
				changed = true
			}
		}
		if changed {
			// As at parse time, within the document's budget: a stream past
			// it stays encoded and is decoded when used (GHSA-rjcr-8c3j-4jpm).
			budget.decode(st)
		}
	}
}

// resolveParmValues replaces the indirect references among the values of a
// decode-parameters dictionary, or of each one in an array, with the number,
// boolean or name they refer to (/Columns 14 0 R). A reference to no object
// is the null the file says it is, so that entry goes and the default
// applies. The dictionary is copied, since one named by several streams is
// their shared object. Anything else behind a reference stays where it is,
// /JBIG2Globals, a stream, among them.
func resolveParmValues(objects map[int]*pdfObject, v pdfValue) (pdfValue, bool) {
	one := func(el pdfValue) (pdfValue, bool) {
		d, _ := el.(pdfDict)
		var out pdfDict
		for key, pv := range d {
			ref, isRef := pv.(pdfRef)
			if !isRef || key == "/JBIG2Globals" {
				continue
			}
			obj, exists := objects[ref.Num]
			if exists {
				switch obj.Value.(type) {
				case int, int64, float64, bool, pdfName, pdfNull:
				default:
					continue
				}
			}
			if out == nil {
				out = maps.Clone(d)
			}
			if exists {
				out[key] = obj.Value
			} else {
				delete(out, key)
			}
		}
		return out, out != nil
	}
	arr, ok := v.(pdfArray)
	if !ok {
		if rv, changed := one(v); changed {
			return rv, true
		}
		return v, false
	}
	var out pdfArray
	for i, el := range arr {
		if rv, changed := one(el); changed {
			if out == nil {
				out = slices.Clone(arr)
			}
			out[i] = rv
		}
	}
	if out == nil {
		return v, false
	}
	return out, true
}

// indirectStreamKeys are the stream-dictionary entries every reader of an
// XObject takes as direct values; some producers (Acrobat among them) store
// them as indirect references to a name, a number or an array.
var indirectStreamKeys = []string{"/Type", "/Subtype", "/FormType", "/BBox", "/Matrix"}

// resolveIndirectStreamKeys replaces an indirect value of indirectStreamKeys
// with the name, number or array it refers to (array elements resolved one
// level), so a Form XObject stored that way is recognised as one by text
// extraction, rendering, Page.Forms and every other walk. Anything else
// behind the reference is left alone.
func resolveIndirectStreamKeys(objects map[int]*pdfObject, d pdfDict) {
	for _, key := range indirectStreamKeys {
		v, ok := d[key]
		if !ok {
			continue
		}
		if _, isRef := v.(pdfRef); !isRef {
			if arr, isArr := v.(pdfArray); !isArr || !arrayHasRef(arr) {
				continue
			}
		}
		rv, changed := resolveValueShallow(objects, v)
		if !changed || !streamKeyValueOK(key, rv) {
			continue
		}
		d[key] = rv
	}
}

// streamKeyValueOK reports whether a resolved value has the type its key
// takes all the way down: a name for /Type and /Subtype, a number for
// /FormType, an array of four or six numbers for /BBox and /Matrix.
// Anything else stays a reference: taking a dictionary or a stream in,
// the stream itself among them, made a value that contains itself, and
// every walk over it overflowed the stack (GHSA-rjcr-8c3j-4jpm).
func streamKeyValueOK(key string, v pdfValue) bool {
	switch key {
	case "/Type", "/Subtype":
		_, ok := v.(pdfName)
		return ok
	case "/FormType":
		return isPDFNumber(v)
	case "/BBox", "/Matrix":
		arr, ok := v.(pdfArray)
		if !ok || (key == "/BBox" && len(arr) != 4) || (key == "/Matrix" && len(arr) != 6) {
			return false
		}
		for _, el := range arr {
			if !isPDFNumber(el) {
				return false
			}
		}
		return true
	}
	return false
}

// filterValueOK is streamKeyValueOK for /Filter (a name or names) and
// /DecodeParms (a dictionary or null, or an array of them).
func filterValueOK(key string, v pdfValue) bool {
	one := func(el pdfValue) bool {
		switch el.(type) {
		case pdfName:
			return key == "/Filter"
		case pdfDict, pdfNull:
			return key != "/Filter"
		}
		return false
	}
	if arr, ok := v.(pdfArray); ok {
		for _, el := range arr {
			if !one(el) {
				return false
			}
		}
		return true
	}
	return one(v)
}

func isPDFNumber(v pdfValue) bool {
	switch v.(type) {
	case int, int64, float64:
		return true
	}
	return false
}

func arrayHasRef(a pdfArray) bool {
	for _, el := range a {
		if _, ok := el.(pdfRef); ok {
			return true
		}
	}
	return false
}

// resolveValueShallow resolves an indirect reference (and, for arrays, each
// element) one level deep, reporting whether anything changed.
func resolveValueShallow(objects map[int]*pdfObject, v pdfValue) (pdfValue, bool) {
	changed := false
	if ref, ok := v.(pdfRef); ok {
		if obj, exists := objects[ref.Num]; exists {
			v = obj.Value
			changed = true
		} else {
			return v, false
		}
	}
	if arr, ok := v.(pdfArray); ok {
		out := make(pdfArray, len(arr))
		for i, el := range arr {
			out[i] = el
			if ref, ok := el.(pdfRef); ok {
				if obj, exists := objects[ref.Num]; exists {
					out[i] = obj.Value
					changed = true
				}
			}
		}
		return out, changed
	}
	return v, changed
}
