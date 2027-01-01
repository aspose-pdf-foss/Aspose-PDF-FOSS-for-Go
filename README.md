# Aspose.PDF FOSS for Go

[![test](https://github.com/aspose-pdf-foss/aspose-pdf-foss-for-go/actions/workflows/test.yml/badge.svg)](https://github.com/aspose-pdf-foss/aspose-pdf-foss-for-go/actions/workflows/test.yml) [![lint](https://github.com/aspose-pdf-foss/aspose-pdf-foss-for-go/actions/workflows/lint.yml/badge.svg)](https://github.com/aspose-pdf-foss/aspose-pdf-foss-for-go/actions/workflows/lint.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/aspose-pdf-foss/aspose-pdf-foss-for-go.svg)](https://pkg.go.dev/github.com/aspose-pdf-foss/aspose-pdf-foss-for-go) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT) [![Go Version](https://img.shields.io/badge/go-1.24+-00ADD8?logo=go)](https://go.dev/dl/)

[![Aspose.PDF FOSS for Go](https://products.aspose.org/media/pdf/go/banner-readme.png)](https://products.aspose.org/pdf/go/)

A pure Go PDF library — no CGo, no native libraries, no third-party package dependencies
(standard library only), MIT-licensed. It creates, edits, renders, signs, encrypts, converts, and
validates PDF documents: split/merge/extract pages, extract and search text, fill and build
AcroForms, draw text/vector graphics/tables, embed and subset fonts, apply digital signatures
(PKCS#7, PAdES, timestamps), validate and convert PDF/A, author accessible Tagged PDF, and
render pages to images with a built-in rasterizer that has no third-party package dependencies of
its own, convert PDF to Markdown, HTML, and SVG and build PDF content from Markdown and SVG, and
query documents through a set of AI copilots over any OpenAI-compatible endpoint.

The API shape mirrors Aspose.PDF for .NET where natural, so concepts transfer directly for
developers coming from that library, and spec references throughout follow ISO 32000-1 (PDF 1.7)
and ISO 32000-2 (PDF 2.0). This project is not to be confused with `aspose-pdf-go-cpp` (a CGo
wrapper around a native library) — it is 100% Go source, `go get` and cross-compile anywhere.

## Navigation

- [At a Glance](#at-a-glance)
- [Key Capabilities](#key-capabilities)
- [Installation](#installation)
- [Dependencies](#dependencies)
- [Quick Start](#quick-start)
- [Feature Showcase](#feature-showcase)
- [Additional Examples](#additional-examples)
- [API Reference](#api-reference)
- [Documentation & Resources](#documentation--resources)
- [Scope and Limitations](#scope-and-limitations)
- [Development and Testing](#development-and-testing)
- [Third-Party Notices](#third-party-notices)
- [License](#license)

## At a Glance

```mermaid
%%{init: {"flowchart": {"useMaxWidth": true}}}%%
flowchart TD
  subgraph StartingPoints["Starting Points"]
    direction LR
    i1["An existing PDF document (including encrypted)"]
    i2["Nothing — authored from scratch"]
  end
  PRODUCT["Aspose.PDF FOSS for Go"]
  subgraph Capabilities["Core Capabilities"]
    direction LR
    subgraph capl[" "]
      direction TB
      c1["Page-level operations (split, merge, extract, impose)"]
      c2["Encryption and digital signatures"]
      c3["Content authoring via the Flow layout engine"]
      c4["Tables and vector graphics"]
      c5["AcroForm fields"]
      c6["Annotations, bookmarks, redaction, and portfolios"]
      c7["Stamps and watermarks"]
    end
    subgraph capr[" "]
      direction TB
      c8["Tagged PDF and PDF/UA accessibility"]
      c9["PDF/A and structural validation"]
      c10["Rendering to raster images"]
      c11["HTML, SVG, and Markdown conversion"]
      c12["AI copilots"]
      c13["Text extraction, search, and replace"]
      c14["Table detection and Office/eBook conversion"]
    end
  end
  subgraph Outputs["Outputs"]
    direction TB
    o1["PDF documents (file path or in-memory stream)"]
    o2["PNG, JPEG, GIF, BMP, and TIFF raster images"]
    o3["HTML (single-file)"]
    o4["SVG"]
    o5["Markdown"]
    o6["Plain text"]
    o7["DOCX (Word), XLSX (Excel), and EPUB"]
  end
  StartingPoints --> PRODUCT --> Capabilities --> Outputs
```

## Key Capabilities

- **Page-level operations and metadata** — `Document.Split()` breaks a document into per-page
  documents; `Extract` builds a new document from selected `PageRange`s without touching the
  source (a page covered by overlapping ranges is saved once); `Append` combines multiple PDFs into one by merging another document's pages in place;
  `Rotate`/`SetRotation` turn pages, and `Reorder` rearranges them by an explicit 1-based index
  slice (a page left out is deleted, and a page number listed twice is saved only once, so duplicate
  pages with `Append`; an empty order leaves a document with no pages, which cannot be saved); `Document.NUp`/`Document.Booklet`
  impose pages onto larger sheets for N-up printing or saddle-stitch binding, each returning a new
  document built from Form XObjects and leaving the source untouched; and blank PDFs can be
  created from scratch with `NewDocument`/`NewDocumentFromFormat`. Each `*Page` exposes its own
  `Number()`, `Size()` (a `PageSize{Width, Height}` in points), and `Rotation()` getters, and page
  geometry (`MediaBox`/`CropBox`/`TrimBox`/`BleedBox`/`ArtBox`) is readable and, via
  `SetMediaBox`/`SetCropBox`/`SetTrimBox`/`SetBleedBox`/`SetArtBox` (plus the `SetPageSize`
  shorthand for resizing the MediaBox), writable without scaling existing content —
  `Document.ResizeContents` (`ResizePage`, `ResizeMargins`, `ResizeContentSize`, …) rescales the
  content with the page instead, annotations included; the `/Info`
  dictionary round-trips through `Document.Info()`/`SetInfo()`/`ClearInfo()` and a `DocumentInfo`
  struct, distinct from the XMP metadata packet available via
  `Document.XMP()`/`SetXMP()`/`ClearXMP()` (backed by the `/Catalog/Metadata` stream, with a raw
  `XMPRaw()`/`SetXMPRaw()` escape hatch and `SyncInfoToXMP()` to mirror `/Info` into XMP, keeping the rest of the packet); and the
  `/PageLabels` numbering tree is written with `Document.SetPageLabels` (roman/decimal/alphabetic
  styles, prefix, and start value per range) and read back per-page via `Page.Label()`.
  `Document.Version()`/`SetVersion()` read and choose the PDF version (saving never writes a version lower than the document's own,
  except that a document claiming PDF/A-1, 2 or 3 is written as at most 1.7),
  `Document.ConvertToPDF20()` turns a document into PDF 2.0 (metadata moved into XMP, what PDF 2.0
  deprecates removed; encryption other than AES-256, and AES-256 revision 5, is refused with
  `ErrDeprecatedFeature`; a document claiming PDF/A-1, 2 or 3 is refused with an ordinary error
  pointing to `ConvertToPDFA(PDFA4)`), and
  `Document.ID()` returns the file identifier as a `DocumentID{Original, Modified}` (and false for a
  document built in memory or a file without one);
  `Document.PageMode()`/`SetPageMode()` choose the panel a viewer opens with (bookmarks,
  thumbnails, layers, attachments, or full screen), `Document.Language()`/`SetLanguage()` read and
  set the document's language (`/Lang`) without marking it tagged, and `Page.SetTransition`/`SetDisplayDuration`
  give a page its presentation-mode transition (`PageTransition`) and auto-advance time.
- **Encryption and digital signatures** — `Document.SetPassword(userPassword, ownerPassword)`
  password-protects the document on save with AES-128 (`/CFM /AESV2`), and
  `Document.SetEncryption(EncryptionOptions{Algorithm: ...})` also selects AES-256 (`/CFM /AESV3`,
  bumps the file to PDF 2.0), RC4-128, or the legacy RC4-40 (`EncryptionAlgRC4_40`), with granular
  viewer permissions (print, copy, modify, annotate, fill, accessibility, assemble); sign with a PKCS#7-detached signature
  (SHA-256 by default, SHA-384/512 or SHA-3 through `SignOptions.Digest`; RSA or ECDSA, with a
  `SignOptions.SignHash` callback for a key held in a hardware module or remote signing service)
  that can be PAdES, a DocMDP certification, and/or carry an RFC 3161
  trusted timestamp, over plain or already-encrypted documents, with support for multiple
  incremental signatures and verification via `VerifySignatures` (or `SignatureNames` and
  `VerifySignature` for a single field) — optionally asking the issuer
  whether the signing certificate was revoked (OCSP or CRL, network opt-in through
  `ValidationOptions`) and embedding that evidence as a `/DSS` with `AddValidationInfo`, so the
  signature still verifies after the certificate expires (LTV). Keys are passed as a standard
  `crypto.Signer` plus `*x509.Certificate` — no `.p12` file required. Documents can also be
  encrypted for **certificate recipients** instead of a password
  (`EncryptionOptions.Recipients`, the `/Adobe.PubSec` handler): each recipient gets its own
  permissions, and the file opens with `OpenWithCertificate(path, cert, key)` for any
  `crypto.Decrypter`.
- **Content authoring with the Flow layout engine** — `Document.NewFlow` lays out paragraphs,
  headings, images, tables, and lists top-to-bottom with automatic pagination; floating boxes
  (absolute, in-flow, or floated with text wrap-around) and multi-column layout are built on the
  same engine; `FlowOptions.Tagged` (a `*TaggedContent` from `Document.TaggedContent()`) tags
  each element as it is laid out, and `ConvertToPDFUA()` then prepares the document for PDF/UA-1
  (images need `AddImageAlt`).
- **Tables and vector graphics** — `pdf.NewTable()` builds multi-page tables with repeating
  header rows (auto-fit or explicit `Row.SetHeight`), cell merging via
  `Cell.SetColSpan`/`SetRowSpan`, per-cell styling, and image cells via `Cell.SetImage`, rendered
  onto a page with `(*Page).AddTable(t, rect)`; `(*Page).DrawLine`/`DrawRectangle`/`DrawCircle`/
  `DrawPath` and friends draw first-class vector content directly on a page, and a `Path` fluent
  builder (`MoveTo`/`LineTo`/`CurveTo`/`QuadTo`/`Arc`/`Close`) covers arbitrary shapes; fills
  support solid colours, `ShapeStyle.FillGradient` (linear or radial), and
  `Document.CreateTilingPattern(w, h)` repeating-motif tiling patterns.
- **AcroForms** — read, and build from scratch every standard field type except signature fields (`Sign` creates those) with
  `AddTextField`/`AddCheckbox`/`AddRadioGroup`/`AddComboBox`/`AddListBox`/`AddPushButton` (plus
  the typed password/file-select/rich-text/number/date variants — behavior flags exposed as `/Ff`
  on the underlying field dictionary) and remove one with `RemoveField`; `AddBarcodeField` draws
  Code128, QR, or PDF417 symbols in place of text, encoded by this library's own pure-Go encoders (no
  third-party package dependencies); `Field.SetStyle`/`Style()` control widget appearance (border, background, font),
  and `(*ButtonField).SetAppearance` gives push buttons distinct normal/rollover/down captions
  and an icon; field values round-trip as typed JSON, FDF, and XFDF for template-fill and
  Acrobat-interoperable data interchange.
- **Annotations, bookmarks, and redaction** — the common ISO 32000-1 markup and drawing
  annotation types (listed below) with generated appearance streams, hierarchical outlines (`OutlineItemCollection`)
  and named destinations with all 8 PDF destination types, and mark-then-apply redaction that
  removes text, images, and paths from the marked regions in the saved document (a file that is
  later saved incrementally, or was already signed, still holds the original in its earlier
  revisions). `Document.Flatten()`/
  `Form.Flatten()` bake the interactive form fields, and `Annotation.Flatten()`/
  `AnnotationCollection.Flatten()` (reached through `Page.Annotations()`) bake each annotation's
  appearance stream (an annotation with none, such as a sticky note, or a hidden one is removed and
  draws nothing), into static page content so the result is no longer editable.
  Printer's marks (trim, bleed, registration, colour bars, page information) go in the margin
  outside the TrimBox, one by one or with `AddPrinterMarks`, which returns an error when the page has
  no room there (set a smaller `TrimBox` or a larger `MediaBox` first).
- **Attachments and portfolios** — `Document.EmbeddedFiles()` attaches, reads back, and removes
  document-level files through the `/Catalog/Names/EmbeddedFiles` name tree, while
  `Document.Collection()` turns those attachments into a **PDF portfolio**: a schema of custom
  columns (`Schema().Add("Amount", "Total", CollectionFieldNumber)`), per-file values via
  `EmbeddedFile.CollectionItem()`, an initial file, a sort order, and a details/tiles/hidden
  presentation mode — so viewers show a navigable table instead of a plain attachment list, and
  the cover page still opens anywhere.
- **Tagged PDF and PDF/UA accessibility** — `Document.TaggedContent()` builds a logical structure
  tree as content is drawn (`TagContent`, `AddTaggedTable`, `AddTaggedList`), links and other
  annotations join the tree via `StructElement.AddObjectReference` (an `/OBJR` to the annotation
  itself, not marked content), `Document.AutoTag()` tags a PDF made elsewhere after the fact, on a best-effort basis
  (headings, paragraphs, lists, tables, figures in reading order; headers, footers and drawings
  as artifacts) without changing how it looks, `Document.ConvertToPDFUA()` embeds the fonts and
  writes the PDF/UA identifier, and `Document.ValidatePDFUA()` reports what a program can decide is still missing (a subset of PDF/UA-1).
- **PDF/A and structural validation** — `Validate` checks structural integrity;
  `ValidatePDFA(PDFA1B/2B/3B/1A/2A/3A/2U/3U/4/4E/4F)` reports archival-conformance violations; `ConvertToPDFA`
  moves a document toward conformance in one call (strips encryption and, for PDF/A-1 to 3, JavaScript, embeds
  non-embedded simple fonts (Standard-14 or other single-byte Type1/TrueType) with bundled
  metric-compatible substitutes (Symbol and ZapfDingbats need a registered or installed face), adds an sRGB ICC OutputIntent, writes the `pdfaid` XMP packet). For
  PDF/A-1, pages that really paint with transparency become images with their text kept as an invisible,
  searchable layer; the report's `RasterizedPages` names them. `ConvertDeviceCMYKToRGB` recolours
  DeviceCMYK first for documents that must conform under that sRGB intent.
- **E-invoices (ZUGFeRD / Factur-X)** — `Document.AttachInvoice(xml)` turns a document into a hybrid
  e-invoice: the CII XML is embedded as `factur-x.xml` (`xrechnung.xml` for XRechnung, or any name through
  `InvoiceOptions.FileName`) with the associated-file relationship its
  profile calls for, the Factur-X metadata and extension schema are written, and the document is
  converted to PDF/A-3. `Document.Invoice()` extracts the invoice from incoming Factur-X and ZUGFeRD
  2.x/1.0 files together with its profile. Attachments also gain PDF/A-3 associated-file
  relationships (`EmbeddedFile.SetAFRelationship`).
- **Rendering to raster images** — a pure-Go anti-aliased renderer with no third-party package
  dependencies of its own (its own rasterizer — no `golang.org/x/image`, no cgo) draws vector
  graphics, images (including CCITT fax, JBIG2, and JPEG2000 (`/JPXDecode`) scans), and text
  (embedded and non-embedded via fonts registered with `AddFontFolder`/`AddFontFile`/
  `AddSystemFonts`, covering `.ttc`/`.otf` faces, including non-embedded CJK) to PNG, JPEG, GIF,
  BMP, and single- or multi-page
  TIFF via `Page.RenderImage`/`RenderPNG`/`RenderTIFF`/… and `Document.RenderTIFF`.
- **HTML, SVG, and Markdown conversion** — `SaveHTML` exports a single-file HTML document that by default has
  no external assets, in four modes (faithful raster, visible text, native SVG-per-page, and
  reflowable), with `HTMLSaveOptions.InteractiveForms` turning text (number and date included),
  checkbox, radio, combo, and list fields into fillable controls and submit/reset push buttons into
  HTML buttons in the text and native modes (other push buttons and signatures keep their static
  look); in text/native modes, embedded TrueType/
  OpenType fonts are re-wrapped as WOFF `@font-face` data URLs (for a composite font, with a browser cmap synthesized
  from the font's `/ToUnicode` mapping), so text renders in the document's real faces. `SaveSVG`
  exports standalone true-vector SVG pages with all binary parts embedded as `data:` URLs by
  default, or externalized via `ResourceWriter`, and `AddSVG` imports SVG 1.1 content (shapes,
  gradients, clipping, masks) back onto a page; `MarkdownToDocument` renders CommonMark + GFM as a
  paginated PDF (652/652 on the official test suite), `Flow.AddMarkdown` mixes Markdown into a
  Flow document, `Page.AddMarkdown(md, rect)` draws it into a `Rectangle` on an existing page, and
  `SaveMarkdown` re-assembles a PDF as GFM Markdown, writing the tables `TableAbsorber`
  detects as pipe tables.
- **Stamps and watermarks** — `Document.AddTextWatermark`/`AddSVGWatermark` overlay a text or SVG
  watermark across selected pages (or every page); `(*Page).AddStamp`/`(*Document).AddStamp` place
  a `TextStamp`, `ImageStamp`, `PageNumberStamp`, `PdfPageStamp`, or `FormStamp` (a form of the
  document itself, rotated and translucent) on one or more pages.
- **Table detection and Office/eBook conversion** — `TableAbsorber` (`Visit(page)` then
  `TableList()`) recognizes ruled and borderless tables from a page's text layout and vector rules (no
  rasterization), with conservative guards against mistaking ordinary prose, lists, TOCs, and code
  listings for tables; `Remove` and `Replace` delete a found table or draw a new `Table` in
  its place (on `main`, not yet in a tagged release, `TableList()` returns a copy, so removing in a
  loop over it takes every table). Detection feeds `Document.SaveDocx`/`WriteDocx` (a pure-stdlib OOXML
  writer producing styled runs, heading styles, hyperlinks, and lists, plus real Word tables —
  `EnhancedFlow`, the default mode — from detected table structure), `Document.SaveXlsx`/
  `WriteXlsx` (detected tables are stacked on one `Tables` worksheet, with a `Page N` caption per page, real
  numeric cells, merged cells, and header shading, or `XlsxFullPage` gives one worksheet per page with a row per text line, split into cells at
  wide gaps), and `Document.SaveEpub`/`WriteEpub` (a
  reflowable, spec-correct OCF-container EPUB 3 book with chapters split at headings and a real
  navigation TOC).
- **Document comparison** — `CompareDocumentsPageByPage` and `CompareFlatDocuments` report what
  changed between two PDFs word by word, with the page and rectangle of every difference;
  `ComparisonResult.SaveMarkup` writes a marked-up copy of the second document (or of the first,
  with `DiffMarkupOptions.Side`): spans present in that copy are highlighted (insertions) or
  struck out (deletions), and spans absent from it get a caret annotation whose note holds the
  text, so a reviewer reads the change list in any PDF viewer. `GraphicalPdfComparer.GetDifference` catches what the
  word comparer can't — moved or edited graphics, font substitution — by rasterizing both pages and
  diffing pixels, reporting a changed-pixel ratio and a difference image; `SideBySideComparePages`/
  `SideBySideCompareDocuments` lay the marked-up before/after side by side in one vector spread PDF.
  `HTMLDiffOutputGenerator`/`JSONDiffOutputGenerator`/`MarkdownDiffOutputGenerator`/
  `PDFDiffOutputGenerator` serialize the same differences as an HTML fragment, JSON, GFM Markdown, or
  a generated, colored PDF report. Mirrors Aspose.PDF for .NET's `TextPdfComparer`,
  `GraphicalPdfComparer`, `SideBySidePdfComparer` and the `Aspose.Pdf.Comparison.OutputGenerator`
  namespace.
- **AI copilots** — the `ai` subpackage adds document summarization (`SummaryCopilot`), OCR of
  scanned pages with a `MakeSearchable` pipeline that writes recognized text back as an invisible,
  selectable layer, document Q&A with conversation history (`ChatCopilot`), and automatic
  `/Alt` text generation for tagged figures (`ImageDescriptionCopilot`), over any
  OpenAI-compatible endpoint.
- **Text object model** — the Aspose.PDF for .NET way to write and edit text: `TextBuilder.AppendText`
  draws a `TextFragment` of styled `TextSegment`s (`TextState`: font, size, colours, spacing,
  scaling, hyperlinks, backgrounds), `AppendParagraph` wraps, aligns and justifies a `TextParagraph`,
  and `TextFragmentAbsorber` finds text as editable fragments — set `Text`, `Position`,
  `TextState` or a `Hyperlink` (`WebHyperlink`, `LocalHyperlink` to a page), or `Remove` a
  fragment, and the page changes when the document is saved (or at once with `ApplyTextChanges`;
  a later `TextFragmentAbsorber` or `TextParagraphAbsorber` visit, and any operation that rewrites
  page content, applies it first; `SearchText` and `ExtractText` do not).
  `TextEditOptions.NoCharacterAction` chooses what happens when the page's font lacks a character
  of the new text; `Page`, `Rectangle`, `BaselinePosition` and `CloneWithSegments` mirror .NET's.
- **Incremental save** — `SaveIncremental`/`WriteIncremental` keep the opened file's bytes and
  append only what changed as a new revision, so existing signatures stay valid; earlier revisions stay in the file byte for byte, so content
  redacted or removed before an incremental save is still in them. A built document, one whose
  cross-reference table had to be rebuilt, one with a signature configured, and one whose
  encryption changed are refused.
- **Sanitization and damage reporting** — `Document.Sanitize` with `HiddenDataSanitizationOptions`
  removes hidden data in one call: metadata, attachments, JavaScript and actions, annotations, and
  search-index and private information, with optional flattening of form fields and layers,
  rasterizing pages to images, and downsampling or recompressing images
  (`RemoveSearchIndexAndPrivateInfo` is best-effort); `Document.NeedsRepair()` and `RepairReport()` say whether a file had to be recovered to open
  (cross-reference table rebuilt, page tree reconstructed).
- **Text extraction, fonts, and optimization** — extract text in visual or raw reading order
  (`TextExtractOptions{Mode: TextExtractRaw}`), or laid out on a fixed-pitch character grid
  (`TextExtractFlatten`, every word at its horizontal position), with full layout info, limited to
  the page or a
  rectangle glyph by glyph (`LimitToPageBounds`, `Rectangle`), recover paragraph/column
  structure (`Paragraphs()`, optionally joining paragraphs that run on into the next column or page) and rewrite a paragraph in place (`MarkupParagraph.SetText`), re-align the text already in a
  rectangle — left, right, centred, justified — keeping its fonts (`TextParagraphAbsorber`), search and replace text in place, embed and subset TrueType/
  OpenType fonts — `Document.LoadFont(path)` embeds a `.ttf` or `.otf` file (a CID-keyed OpenType-CFF
  font is refused), and `Document.LoadFontByName("Calibri", bold, italic)` resolves a face by family
  name through fonts registered with `AddFontFolder`/`AddFontFile`/`AddSystemFonts`, then the
  operating system's font directories, including a face of a `.ttc` collection;
  `Document.SubsetFonts()` rebuilds the glyph tables of each font loaded with `LoadFont` or `LoadFontByName` in the current process (`glyf`/`loca`/`hmtx`/
  `CIDToGIDMap`) down to only the glyphs actually used; a name-keyed OpenType-CFF font without
  `seac` glyphs has its unused charstrings emptied and its GSUB/GPOS and other layout tables
  dropped, while a font whose used glyphs include one that uses `seac` (or whose charstring the
  subsetter cannot follow) keeps its whole program; custom glyphs can also be authored
  outright with `Document.CreateType3Font()` — `Type3Font.AddGlyph(rune, width)` hands back a
  drawing canvas in glyph space, so a symbol drawn with the vector API becomes a real font
  character whose text still extracts and searches (an embedded `ToUnicode` CMap carries the
  mapping); `Document.RemoveUnusedObjects()` deletes
  every object that neither a page nor the document catalog uses (metadata, bookmarks,
  attachments and the structure tree are kept) and returns the removed count on its own, or fold that
  same cleanup into a larger pass with the unified `Document.Optimize` pass
  (`DefaultOptimizationOptions()` is the safe, lossless preset — remove unused objects, subset
  fonts loaded in the current process, Flate-compress and dedupe streams, pack objects into object streams; opt into lossy image
  recompression via `OptimizationOptions.Images`, or into dropping a Helvetica/Times/Courier font's
  own embedded program via `OptimizationOptions.UnembedFonts`) or the image-only
  `Document.OptimizeImages(OptimizeImageOptions)`
  pass (max DPI downscaling, JPEG quality, and PNG→JPEG conversion);
  `Document.SaveLinearized`/`WriteToLinearized` write linearized (fast-web-view) output per
  ISO 32000-1 Annex F, so viewers can render page 1 before the whole file downloads
  (`IsLinearized` tells whether an opened file is), and `ConvertToGrayscale` maps colours to their
  luminance grey.

## Installation

```bash
go get github.com/aspose-pdf-foss/aspose-pdf-foss-for-go
```

Requires Go 1.24 or newer. The module has no transitive dependencies — everything is built on
the Go standard library, including the PDF parser/writer, the raster renderer, the SVG and
Markdown engines, and the PKCS#7/CMS signing code.

## Dependencies

### Required Package Dependencies

No required third-party package dependencies.

### Native and System Requirements

- Go 1.24 or later (`go.mod`'s own `go 1.24` directive).

## Quick Start

```go
package main

import (
	"fmt"
	"log"

	pdf "github.com/aspose-pdf-foss/aspose-pdf-foss-for-go"
)

func main() {
	// Open a PDF and split it into per-page documents.
	doc, err := pdf.Open("input.pdf")
	if err != nil {
		log.Fatal(err)
	}
	pages, err := doc.Split()
	if err != nil {
		log.Fatal(err)
	}
	for i, p := range pages {
		p.Save(fmt.Sprintf("page%03d.pdf", i+1))
	}

	// Merge two PDFs into one — Append mutates the receiver in place.
	a, _ := pdf.Open("file1.pdf")
	b, _ := pdf.Open("file2.pdf")
	if err := a.Append(b); err != nil {
		log.Fatal(err)
	}
	fmt.Println("merged:", a.PageCount(), "pages")
	a.Save("merged.pdf")
}
```

See [`_examples/`](_examples/) for runnable programs covering AcroForms, AI copilots, barcodes,
font embedding, Markdown conversion, metadata, page rendering, password protection, text
extraction and search, and tables of contents, plus the end-to-end `feature_showcase` demo (which
also exercises annotations, tables, vector graphics, and SVG), or short focused API
snippets under "Examples" on [pkg.go.dev](https://pkg.go.dev/github.com/aspose-pdf-foss/aspose-pdf-foss-for-go).

## Feature Showcase

[![Feature showcase preview](docs/feature_showcase-preview.png)](docs/feature_showcase.pdf)

[**docs/feature_showcase.pdf**](docs/feature_showcase.pdf) is a single 20-page PDF generated by
[`_examples/feature_showcase`](_examples/feature_showcase/main.go) that walks nearly every
capability above in one document — a clickable table of contents (built with `Page.AddTOC`),
styled AcroForm fields, Code128 / QR / PDF417 barcode fields, transparency flattening shown as
real before/after renders, the four stamp types it demonstrates, a word-level document comparison, an
annotation gallery, redactions, multi-page tables, vector graphics, and a meta "Rendering & Imposition"
page whose thumbnails are renders of the document itself, produced by this library's own renderer.
Cross-cutting metadata — bookmarks, named destinations, page labels, and Info + XMP
metadata — is set once and carried through the whole document. The showcase itself is
deliberately left unencrypted so it previews inline on GitHub and opens in every viewer;
encryption (RC4 / AES-128 / AES-256) is covered in the
[API Reference](#api-reference) below, with an "Encrypt a Document" example under
[Additional Examples](#additional-examples). Regenerate it locally with
`go run ./_examples/feature_showcase`.

## Additional Examples

The most representative example beyond Quick Start is building a document from scratch with the
Flow layout engine — an additive layer over the Rectangle-based drawing API that computes the
rectangles for you — rather than editing an existing one.

### Content Authoring With the Flow Layout Engine

```go
doc := pdf.NewDocumentFromFormat(pdf.PageFormatA4)
flow := doc.NewFlow(pdf.FlowOptions{})
flow.AddHeading(1, "Quarterly Report", pdf.TextStyle{})
flow.AddParagraph("Revenue grew in every region this quarter.", pdf.TextStyle{Size: 11})
flow.AddList([]string{"North: +12%", "South: +8%"}, false, pdf.TextStyle{Size: 11})

pages, err := flow.Render()
if err != nil {
	log.Fatal(err)
}
fmt.Println("pages:", pages)
```

`NewFlow` returns a `*Flow` that lays chained `AddParagraph`/`AddHeading`/`AddImage`/`AddTable`/
`AddList` calls out top-to-bottom, paginating automatically; `Render()` returns the number of
pages produced. `FlowOptions.Tagged` (a `*TaggedContent` from `Document.TaggedContent()`) tags
each element as it is laid out; follow with `ConvertToPDFUA()` for PDF/UA-1 (images need
`AddImageAlt`).

<details>
<summary>View Additional Code Examples</summary>

### Encrypt a Document

```go
doc := pdf.NewDocumentFromFormat(pdf.PageFormatA4)
doc.SetEncryption(pdf.EncryptionOptions{
	UserPassword:  "secret",
	OwnerPassword: "owner-secret",
	Permissions:   &pdf.Permissions{AllowPrint: true, AllowCopy: true},
	Algorithm:     pdf.EncryptionAlgAES128,
})

var buf bytes.Buffer
if _, err := doc.WriteTo(&buf); err != nil {
	log.Fatal(err)
}

// The file is now encrypted; Open returns ErrEncrypted.
if _, err := pdf.OpenStream(&buf); err != nil {
	fmt.Println("encrypted")
}
```

### Digitally Sign and Verify

```go
key, _ := ecdsa.GenerateKey(elliptic.P256(), cryptorand.Reader)
tmpl := &x509.Certificate{
	SerialNumber: big.NewInt(1),
	Subject:      pkix.Name{CommonName: "Jane Signer"},
	NotBefore:    time.Now().Add(-time.Hour),
	NotAfter:     time.Now().Add(24 * time.Hour),
	KeyUsage:     x509.KeyUsageDigitalSignature,
}
der, _ := x509.CreateCertificate(cryptorand.Reader, tmpl, tmpl, &key.PublicKey, key)
cert, _ := x509.ParseCertificate(der)

doc := pdf.NewDocumentFromFormat(pdf.PageFormatA4)
if err := doc.Sign(pdf.SignOptions{Certificate: cert, PrivateKey: key, Reason: "Approval"}); err != nil {
	log.Fatal(err)
}
var buf bytes.Buffer
if _, err := doc.WriteTo(&buf); err != nil {
	log.Fatal(err)
}

signed, _ := pdf.OpenStream(&buf)
sigs, err := signed.VerifySignatures()
if err != nil {
	log.Fatal(err)
}
fmt.Printf("signatures: %d, valid: %v, reason: %s\n", len(sigs), sigs[0].Valid, sigs[0].Reason)
```

### Build a Table

```go
doc := pdf.NewDocument(595, 842)
page, _ := doc.Page(1)

table := pdf.NewTable().
	SetColumnWidths([]float64{120, 200, 80}).
	SetBorder(pdf.BorderInfo{Sides: pdf.BorderSideAll, Width: 1}).
	SetDefaultCellBorder(pdf.BorderInfo{Sides: pdf.BorderSideAll, Width: 0.5}).
	SetDefaultCellMargin(pdf.MarginInfo{Top: 4, Right: 6, Bottom: 4, Left: 6}).
	SetDefaultCellStyle(pdf.TextStyle{Font: pdf.FontHelvetica, Size: 10})

header := table.AddRow()
header.AddCells("Name", "Description", "Qty")
for _, c := range header.Cells() {
	c.SetBackground(&pdf.Color{R: 0.9, G: 0.9, B: 0.9, A: 1})
	c.SetHAlign(pdf.HAlignCenter)
}

row := table.AddRow()
row.AddCells("Widget", "Standard widget", "5")

pagesAdded, _ := page.AddTable(table, pdf.Rectangle{LLX: 50, LLY: 600, URX: 545, URY: 750})
fmt.Printf("table flowed to %d additional pages\n", pagesAdded)
doc.Save("table.pdf")
```

### Render a Page to an Image

```go
doc := pdf.NewDocumentFromFormat(pdf.PageFormatA4)
page, _ := doc.Page(1)
_ = page.AddText("Preview me", pdf.TextStyle{Size: 24},
	pdf.Rectangle{LLX: 50, LLY: 700, URX: 545, URY: 780})

img, err := doc.RenderImage(1, pdf.RenderOptions{DPI: 96})
if err != nil {
	log.Fatal(err)
}
fmt.Println("rendered:", img.Bounds().Dx() > 0 && img.Bounds().Dy() > 0)
```

</details>

## API Reference

The public API lives in the root package `asposepdf` (imported as `pdf`), centered on
`Document` — opened via `Open`/`OpenStream`/`OpenWithPassword`/`OpenStreamWithPassword` (the
stream forms take any `io.Reader`) and serialized via `Document.WriteTo` (implements
`io.WriterTo`, so it writes to any `io.Writer`); its `Pages()` method returns live `*Page` views,
and nearly every mutating method (rotation, reorder, metadata, passwords, …) modifies the
receiver in place; `Split`, `Extract`, `NUp` and `Booklet` are the exceptions, each returning a fresh, fully
independent `*Document`. AI copilots live in the separate `ai` subpackage so the root package's
only network access is the opt-in RFC 3161 timestamp request (`SignOptions.TimestampURL`) and
OCSP/CRL revocation fetching.

<details>
<summary>View the Core API Surface</summary>

### Core API

| Class | Description |
|---|---|
| `AbsorbedCell` | AbsorbedCell is one logical grid position. |
| `AbsorbedRow` | AbsorbedRow is one logical table row. |
| `AbsorbedTable` | AbsorbedTable is one recognized table. |
| `BmpDevice` | BmpDevice renders a page to BMP. |
| `BookletBinding` | BookletBinding selects the binding edge of a booklet. |
| `BookletOptions` | BookletOptions configures Booklet imposition. |
| `BorderInfo` | BorderInfo describes a border drawn around a table or cell. |
| `BorderSide` | BorderSide is a bitmask selecting which sides of a rectangular border are drawn. |
| `ButtonAppearance` | ButtonAppearance configures a push button's rich appearance: separate captions for the normal / rollover / down states, an optional icon image, and face/border/text colours. |
| `ButtonField` | ButtonField is a push button — action only, no value semantics. |
| `ButtonIconPosition` | ButtonIconPosition controls how a push button lays out its icon and caption — the /MK /TP entry per ISO 32000-1 §12.5.6.19 Table 189. |
| `Cell` | Cell is a single cell within a Row. |
| `CheckboxField` | CheckboxField is a checkbox with on/off state. |
| `ChoiceOption` | ChoiceOption is one option of a ComboBoxField or ListBoxField. |
| `Color` | Color represents an RGBA color with values in [0, 1]. |
| `ComboBoxField` | ComboBoxField is a single-select dropdown choice field. |
| `DateField` | DateField is a text field with a JavaScript date-format action and a format mask (e.g. "mm/dd/yyyy"). |
| `Document` | Document is a PDF document. |
| `DocumentInfo` | DocumentInfo contains document information from the PDF Info dictionary. |
| `EmbeddedFile` | EmbeddedFile is one attachment: a /Filespec dictionary with an embedded stream. |
| `EmbeddedFiles` | EmbeddedFiles is the document's collection of attached (embedded) files — the /Catalog/Names/EmbeddedFiles name tree (ISO 32000-1 §7.11.4). |
| `Field` | Field is the common interface implemented by every concrete form field type (TextBoxField, CheckboxField, RadioButtonField, etc.). |
| `FieldStyle` | FieldStyle is the visual styling applied to a form field's widget(s). |
| `FigureAlt` | FigureAlt is a /Figure structure element that has no alternate text, paired with the image it brackets (when resolvable). |
| `FileSelectBoxField` | FileSelectBoxField is a text field whose value is a file path (FileSelect flag), used to attach a local file on submit. |
| `FloatSide` | FloatSide selects which edge a floated box hugs while text wraps around it. |
| `FloatingBox` | FloatingBox is a positioned content container (Tier 2 of the flow model): a box with an optional border, background and padding that lays its own content (paragraphs, headings, images, lists) inside its width. |
| `Flow` | Flow is a document generator that lays content out top-to-bottom and paginates automatically — the "flow" counterpart to the Rectangle-based drawing API. |
| `FlowOptions` | FlowOptions configures a Flow. |
| `Font` | Font is implemented by standard 14 fonts and embedded TTF fonts. |
| `Form` | Form is the document's AcroForm view. |
| `FormFieldType` | FormFieldType identifies the kind of form field. |
| `GifDevice` | GifDevice renders a page to GIF. |
| `Gradient` | Gradient is a fill that varies colour across a shape: either a LinearGradient or a RadialGradient. |
| `GradientStop` | GradientStop is one colour stop in a gradient, positioned at Offset (0 at the gradient's start, 1 at its end). |
| `HAlign` | HAlign specifies horizontal text alignment within a rectangle. |
| `HTMLMode` | HTMLMode selects how SaveHTML / WriteHTML represents page text. |
| `HTMLSaveOptions` | HTMLSaveOptions configures SaveHTML / WriteHTML. |
| `Image` | Image holds an extracted image with its encoded data and metadata. |
| `ImageColorSpace` | ImageColorSpace describes the original color space of the image in the PDF. |
| `ImageFormat` | ImageFormat describes the output format of an extracted image. |
| `ImageInfo` | ImageInfo holds metadata about an image found on a page without decoding pixel data. |
| `ImageToDocumentOptions` | ImageToDocumentOptions controls page sizing for ImageToDocument. |
| `JSONExportOptions` | JSONExportOptions controls (*Form).ExportJSON / WriteJSON. |
| `JavaScriptCollection` | JavaScriptCollection is the document-level JavaScript store, backed by the /Catalog/Names/JavaScript name tree (ISO 32000-1 §7.7.4 / §8.5.1). |
| `Layer` | Layer is one Optional Content Group (OCG) in the document, created with `Document.AddLayer(name)`, bracketed on a page with `Page.BeginLayer`/`EndLayer`, and toggled with `Layer.SetVisible`. |
| `LineCap` | LineCap is the /J line cap style per ISO 32000-1 §8.4.3.3 Table 54. |
| `LineJoin` | LineJoin is the /j line join style per ISO 32000-1 §8.4.3.4 Table 55. |
| `LineStyle` | LineStyle describes how a stroked path is drawn. |
| `LinearGradient` | LinearGradient interpolates colour along the line from (X1, Y1) to (X2, Y2). |
| `ListBoxField` | ListBoxField is a single- or multi-select list choice field. |
| `MarginInfo` | MarginInfo describes margins or padding in points: Top / Right / Bottom / Left. |
| `NUpOptions` | NUpOptions configures NUp imposition. |
| `NUpOrder` | NUpOrder controls the order in which source pages fill the grid cells of an N-up sheet. |
| `NumberField` | NumberField is a text field with a JavaScript number-format action, so viewers display and validate the value as a formatted number. |
| `NumberFormatOptions` | NumberFormatOptions configures a NumberField's display formatting (maps to Acrobat's AFNumber_Format). |
| `OptimizationOptions` | OptimizationOptions selects which reductions Document.Optimize applies. |
| `OptimizationResult` | OptimizationResult reports what Document.Optimize changed. |
| `OptimizeImageOptions` | OptimizeImageOptions controls image optimization behavior. |
| `Page` | Page is a live view of a single page within a Document. |
| `PageFormat` | PageFormat describes a page size in points (1/72 inch). |
| `PageLabelRange` | PageLabelRange describes a contiguous run of pages that share a numbering style. |
| `PageLabelStyle` | PageLabelStyle is the numbering style applied within a PageLabelRange. |
| `PageRange` | PageRange specifies an inclusive range of pages (1-based). |
| `PageSize` | PageSize holds the width and height of a PDF page in points (1/72 inch). |
| `PasswordBoxField` | PasswordBoxField is a text field whose input is masked (Password flag). |
| `Path` | Path is a sequence of MoveTo/LineTo/CurveTo/Close operations defining an arbitrary 2D path in PDF user space (origin at page bottom-left, Y up). |
| `PngDevice` | PngDevice renders a page to PNG at a fixed resolution. |
| `RadialGradient` | RadialGradient interpolates colour from the focal point (FX, FY) out to the circle centred at (CX, CY) with radius R. |
| `RadioButtonField` | RadioButtonField is a group of mutually exclusive options. |
| `RadioButtonOptionField` | RadioButtonOptionField is one of the option widgets inside a RadioButtonField. |
| `RadioItem` | RadioItem describes one widget inside a radio group. |
| `Rectangle` | Rectangle represents a PDF rectangle [llx, lly, urx, ury] in points (1/72 inch). |
| `RenderOptions` | RenderOptions controls page rasterization. |
| `ReplaceOptions` | ReplaceOptions tunes how ReplaceText matches the search text and lays out the replacement. |
| `Resolution` | Resolution is a rendering resolution in DPI. |
| `RichTextBoxField` | RichTextBoxField is a text field that carries a rich-text value (RichText flag + /RV) in addition to its plain /V. |
| `RotationAngle` | RotationAngle represents a valid PDF page rotation in clockwise degrees. |
| `Row` | Row is a single row within a Table. |
| `SVG` | SVG is the pre-parsed SVG document. |
| `SVGFontResolver` | SVGFontResolver maps an SVG font-family + style to a `pdf.Font`. |
| `SVGSaveOptions` | SVGSaveOptions configures SaveSVG / WriteSVG. |
| `SearchOptions` | SearchOptions tunes how SearchText interprets the query. |
| `ShapeStyle` | ShapeStyle combines a stroke (LineStyle) with an optional fill color. |
| `SignOptions` | SignOptions configures a digital signature. |
| `StructElement` | StructElement is a node in the logical structure tree. |
| `StructType` | StructType is a PDF standard structure type (ISO 32000-1 §14.8.4), used as the /S value of a structure element. |
| `Table` | Table is a transient builder for a tabular layout drawn onto a Page. |
| `TableAbsorber` | TableAbsorber detects tables on a page and exposes their logical structure. |
| `TaggedContent` | TaggedContent is the facade for authoring a Tagged PDF (ISO 32000-1 §14.8): it owns the document's logical structure tree and sets the catalog marks PDF/UA requires. |
| `TextBoxField` | TextBoxField is a single- or multi-line text input. |
| `TextExtractOptions` | TextExtractOptions configures ExtractText. |
| `TextExtractionMode` | TextExtractionMode selects how ExtractText orders the extracted text. |
| `TextFragment` | TextFragment represents a contiguous run of text with uniform font. |
| `TextLine` | TextLine represents a horizontal line of text fragments at a common Y position. |
| `TextMatch` | TextMatch is a single occurrence located by SearchText. |
| `TextStyle` | TextStyle defines reusable text formatting properties. |
| `TilingPattern` | TilingPattern is a repeating fill (PatternType 1, ISO 32000-1 §8.7.3.1): a small cell of content tiled across whatever shape it fills. |
| `VAlign` | VAlign specifies vertical text alignment within a rectangle. |
| `ValidationIssue` | ValidationIssue describes a single problem found in a PDF file. |
| `ValidationReport` | ValidationReport is returned by Validate and summarises the structural integrity of a PDF. |
| `XForm` | XForm is a reusable Form XObject (ISO 32000-1 §8.10) — an independent content stream (with its own resources) that can be placed on any number of pages and positions with a single Do invocation. Create one with `Document.CreateForm(w, h)` and draw into it via `Canvas()`, place it with `Page.AddForm(form, rect)`, list a page's existing forms with `Page.Forms()`, or copy one (with its whole resource graph) from another document with `Document.ImportForm`. `Document.ImportPage(src, n)` imports a page of another document (or of this one) as a form once, sized as the page is shown, so a letterhead or cover can be placed on every page without copying it again. |
| `XMPMetadata` | XMPMetadata is the document's XMP packet modelled as common schema fields plus a list of arbitrary Custom properties. |
| `XMPProperty` | XMPProperty is a single simple (string-valued) XMP property in an arbitrary namespace. |
| `XlsxRecognitionMode` | XlsxRecognitionMode selects what lands in the workbook. |
| `XlsxSaveOptions` | XlsxSaveOptions configures SaveXlsx / WriteXlsx. |

---

### Ai

| Class | Description |
|---|---|
| `AIClient` | AIClient is the contract every copilot consumes: one call, one chat completion. |
| `APIError` | APIError is returned when the AI endpoint answers with a non-2xx status. |
| `ChatCopilot` | ChatCopilot answers questions about a document, keeping conversation history. |
| `ChatOptions` | ChatOptions configures a ChatCopilot. |
| `CompletionRequest` | CompletionRequest describes one chat-completion call. |
| `CompletionResponse` | CompletionResponse is the model's reply. |
| `ImageDescriptionCopilot` | ImageDescriptionCopilot describes images with a vision model. |
| `ImageDescriptionOptions` | ImageDescriptionOptions configures an ImageDescriptionCopilot. |
| `LLMOCREngine` | LLMOCREngine recognizes text by sending the page image to a vision-capable chat model. |
| `LLMOCROptions` | LLMOCROptions configures the vision-model OCR engine. |
| `Message` | Message is a single chat message. |
| `MessageImage` | MessageImage is an inline image attached to a message, sent as a base64 data: URL. |
| `OCRBox` | OCRBox is a rectangle in image pixel space: origin at the top-left corner, Y increasing downward (the usual raster convention — distinct from PDF user space on purpose). |
| `OCREngine` | OCREngine recognizes text on one page image. |
| `OCRLine` | OCRLine is one physical text line. |
| `OCRResult` | OCRResult is the recognized content of one page image. |
| `OCRWord` | OCRWord is word-level detail within a line, for engines that provide it. |
| `OcrCopilot` | OcrCopilot recognizes text on scanned pages. |
| `OcrOptions` | OcrOptions configures an OcrCopilot. |
| `OpenAIClient` | OpenAIClient talks to an OpenAI-compatible chat-completions endpoint using only the standard library. |
| `OpenAIClientOptions` | OpenAIClientOptions configures NewOpenAIClient. |
| `SummaryCopilot` | SummaryCopilot produces document summaries with an AI model. |
| `SummaryOptions` | SummaryOptions configures a SummaryCopilot. |
| `TextRecognitionResult` | TextRecognitionResult is the recognized text of one processed page. |
| `Usage` | Usage reports token counts when the provider returns them. |

---

### Annotations

| Class | Description |
|---|---|
| `Action` | Action is the common interface implemented by every concrete action type. |
| `ActionType` | ActionType identifies the kind of action attached to an annotation (typically a LinkAnnotation's /A entry). |
| `Annotation` | Annotation is the common interface implemented by every concrete annotation type. |
| `AnnotationCollection` | AnnotationCollection is the live, ordered set of annotations attached to a single page. |
| `AnnotationType` | AnnotationType identifies the kind of annotation. |
| `BorderEffect` | BorderEffect controls the /BE/S entry per ISO 32000-1 §12.5.4 Table 167. |
| `BorderStyle` | BorderStyle controls the /BS dict for drawing annotations per ISO 32000-1 §12.5.4 Table 168. |
| `CaretAnnotation` | CaretAnnotation marks a point of text insertion or deletion, drawn as an upward caret ("^") filled with the annotation colour; an optional paragraph symbol is set with `SetSymbol(pdf.CaretSymbolParagraph)`. |
| `CaretSymbol` | CaretSymbol is the /Sy entry of a Caret annotation per ISO 32000-1 §12.5.6.11 Table 180 — an optional symbol drawn together with the caret to associate it with an editing action. |
| `CircleAnnotation` | CircleAnnotation draws an elliptical annotation. |
| `FileAttachmentAnnotation` | FileAttachmentAnnotation embeds a file in the document and shows an icon at the annotation's /Rect. |
| `FileAttachmentIcon` | FileAttachmentIcon names per ISO 32000-1 §12.5.6.15 Table 178. |
| `FreeTextAnnotation` | FreeTextAnnotation displays text directly on the page, rendered into /AP/N using an embedded font. |
| `FreeTextIntent` | FreeTextIntent per ISO 32000-1 §12.5.6.6 /IT entry. |
| `GenericAnnotation` | GenericAnnotation is the catch-all surface for /Subtype values this release does not model (for example Popup or Sound). |
| `GoToAction` | GoToAction navigates to a destination within the same document: a page and top, or any Destination. |
| `GoToURIAction` | GoToURIAction opens a URI in the user's default handler (typically a web browser). |
| `HighlightAnnotation` | HighlightAnnotation marks a region with semi-transparent highlight color. |
| `ImageStamp` | ImageStamp overlays a raster image (PNG or JPEG), stretched to fill Rect. |
| `InkAnnotation` | InkAnnotation draws a series of free-form strokes — typically used to represent handwritten ink. |
| `JavaScriptAction` | JavaScriptAction holds a JavaScript snippet attached to an annotation. |
| `LineAnnotation` | LineAnnotation draws a straight line between two points, with optional line endings on each end (arrows, circles, etc. |
| `LineEndingStyle` | LineEndingStyle is one of the 10 line-ending shapes per ISO 32000-1 §12.5.6.7 Table 176, used in /Line annotations' /LE entry. |
| `LinkAnnotation` | LinkAnnotation is a clickable region. |
| `LinkHighlightMode` | LinkHighlightMode controls the visual feedback when the link is activated by the user (the /H entry per ISO 32000-1 §12.5.6.5). |
| `MarkupParagraph` | MarkupParagraph is a run of consecutive lines forming one paragraph. |
| `MarkupSection` | MarkupSection is a column of paragraphs (left-to-right across the page). |
| `NamedAction` | NamedAction triggers a built-in viewer command (FirstPage, Print, ...). |
| `NamedActionType` | NamedActionType identifies one of the standard viewer commands supported by /Named actions per ISO 32000-1 §12.6.4.11. |
| `PageMarkup` | PageMarkup is the structured text of one page. |
| `PageNumberStamp` | PageNumberStamp stamps the page number (and optionally the total), formatted by Format. |
| `PdfPageStamp` | PdfPageStamp overlays (or underlays) a page from another PDF document as a stamp — the source page is imported once as a Form XObject and drawn into the stamp's Rect, scaled to fit while preserving aspect ratio, positioned by HAlign/VAlign, and honoring Opacity, RotateAngle and Background. |
| `Point` | Point is a single point in PDF user-space coordinates. |
| `PolygonAnnotation` | PolygonAnnotation draws a closed polygon through a `[]pdf.Point` list of vertices, with a stroked border and optional interior fill. |
| `PolylineAnnotation` | PolylineAnnotation draws an open polyline through a `[]pdf.Point` list of vertices, with a stroked border, optional line endings at the first and last vertex, and optional interior fill for closed endings. |
| `QuadPoint` | QuadPoint is one quadrilateral within a markup annotation's /QuadPoints array. |
| `RedactAnnotation` | RedactAnnotation marks regions for redaction. |
| `ResetFormAction` | ResetFormAction resets named form fields to their /DV defaults. |
| `SquareAnnotation` | SquareAnnotation draws a rectangular annotation with stroked border and optional interior fill. |
| `SquigglyAnnotation` | SquigglyAnnotation draws a wavy underline under text (typically used for spell-check style hints). |
| `Stamp` | Stamp is content overlaid on (or behind) a page: a TextStamp, an ImageStamp, a PageNumberStamp, a PdfPageStamp or a FormStamp. |
| `StampAnnotation` | StampAnnotation is a rubber-stamp annotation. |
| `StampName` | StampName names per ISO 32000-1 §12.5.6.13 Table 184. |
| `StrikeOutAnnotation` | StrikeOutAnnotation draws a horizontal line through text. |
| `SubmitFormAction` | SubmitFormAction submits form field values to a URL. |
| `SubmitFormFlags` | SubmitFormFlags is the /Flags bitfield for a /SubmitForm action per ISO 32000-1 Table 237. |
| `TextAnnotation` | TextAnnotation is a sticky-note annotation. |
| `TextIcon` | TextIcon names per ISO 32000-1 §12.5.6.4 Table 172, used in /Subtype /Text annotations' /Name entry. |
| `TextStamp` | TextStamp overlays a line (or wrapped block) of text. |
| `UnderlineAnnotation` | UnderlineAnnotation draws a horizontal line under text. |
| `WidgetAnnotation` | WidgetAnnotation is the read-only view of a form widget annotation surfaced through AnnotationCollection. |

---

### Compliance

| Class | Description |
|---|---|
| `PDFAFormat` | PDFAFormat identifies a PDF/A conformance level. |
| `PDFAIssue` | PDFAIssue describes a single PDF/A conformance violation. |
| `PDFAValidationReport` | PDFAValidationReport is returned by (*Document).ValidatePDFA. |
| `PDFUAIssue` | PDFUAIssue describes a single PDF/UA (accessibility) conformance violation. |
| `PDFUAValidationReport` | PDFUAValidationReport is returned by (*Document).ValidatePDFUA. |

---

### Conversion

| Class | Description |
|---|---|
| `DocRecognitionMode` | DocRecognitionMode selects the reconstruction algorithm — mirrors Aspose.PDF for .NET's DocSaveOptions.RecognitionMode. |
| `DocSaveOptions` | DocSaveOptions configures SaveDocx / WriteDocx. |
| `EpubSaveOptions` | EpubSaveOptions configures SaveEpub / WriteEpub. |
| `MarkdownOptions` | MarkdownOptions configures Markdown rendering. |
| `MarkdownSaveOptions` | MarkdownSaveOptions configures SaveMarkdown / WriteMarkdown. |
| `TiffDevice` | TiffDevice renders pages to TIFF. |

---

### Images

| Class | Description |
|---|---|
| `JpegDevice` | JpegDevice renders a page to JPEG. |

---

### Navigation

| Class | Description |
|---|---|
| `NamedDestination` | NamedDestination wraps a name reference into the document's NamedDestinations collection. |
| `NamedDestinations` | NamedDestinations is a name-to-destination map per ISO 32000-1 §12.3.2.3. |

---

### Security

| Class | Description |
|---|---|
| `CertifyPermission` | CertifyPermission is the DocMDP permission level of a certification signature (ISO 32000-1 §12.8.2.2 Table 254). |
| `EncryptionAlgorithm` | EncryptionAlgorithm selects the cipher and security-handler revision used by (*Document).SetEncryption. |
| `EncryptionOptions` | EncryptionOptions bundles every knob that controls how a document is encrypted when saved. |
| `Permissions` | Permissions controls what a viewer allows on an encrypted PDF. |
| `SignatureAppearance` | SignatureAppearance controls the visible signature block's content and styling. |
| `SignatureVerification` | SignatureVerification is the result of verifying one digital signature. |

---

### Structure

| Class | Description |
|---|---|
| `Destination` | Destination is the common interface for all explicit destinations. |
| `DestinationFit` | DestinationFit — [page /Fit]. |
| `DestinationFitB` | DestinationFitB — [page /FitB]. |
| `DestinationFitBH` | DestinationFitBH — [page /FitBH top]. |
| `DestinationFitBV` | DestinationFitBV — [page /FitBV left]. |
| `DestinationFitH` | DestinationFitH — [page /FitH top]. |
| `DestinationFitR` | DestinationFitR — [page /FitR left bottom right top]. |
| `DestinationFitV` | DestinationFitV — [page /FitV left]. |
| `DestinationType` | DestinationType identifies the destination flavor. |
| `DestinationXYZ` | DestinationXYZ — [page /XYZ left top zoom]. |
| `OutlineItemCollection` | OutlineItemCollection represents an outline entry and the collection of its children. |
| `TOCEntry` | TOCEntry is one line of a table of contents: a title, an indent level (0 = top level), and the page it points at. |
| `TOCOptions` | TOCOptions controls how a table of contents is rendered. |

---

#### Detailed Member Reference

### Encryption and Signing

- `Permissions` fields map to ISO 32000-1 §7.6.3.2 Table 22 bits 3–12; the library encodes them
  with the Adobe convention (reserved bits set high). In `EncryptionOptions`, `Permissions` is a
  pointer so `nil` means "grant all", distinguishing that default from an explicit
  `&Permissions{}`, which denies everything.
- `OpenWithPassword` reads Standard-handler files encrypted with RC4-40 (R2), RC4 (R3),
  AES-128 (R4, `/AESV2`) and AES-256 in both revision 6 and Acrobat 9's revision 5, and returns
  `ErrInvalidPassword` when the password matches neither the user nor the owner password.
  Writing always uses revision 6 for AES-256. Decryption is lenient by default: a string or
  stream that is not ciphertext (text left in the clear, AES data cut short or wrongly padded)
  is read as it is. `OpenOptions{StrictDecryption: true}`, taken by every Open function (on the
  `main` branch, not yet in a tagged release), refuses such a file with `ErrInvalidEncryptedData`;
  a file this library saves opens strictly.
- `EncryptionOptions.Recipients` switches to the public-key security handler (ISO 32000-1
  §7.6.4): the document is sealed for a list of X.509 certificates — each with optional
  per-recipient `Permissions`, which a password cannot express — and opened with
  `OpenWithCertificate`/`OpenStreamWithCertificate` by supplying the certificate and any
  `crypto.Decrypter` private key. AES-128 (the default, as for a password) and AES-256 are supported; RSA
  recipients only, and the file re-saves for the same recipients after editing.
- `Document.Sign` covers the whole file with one PKCS#7-detached signature, invisible by default
  or visible via `Visible`/`Rect`/`Page`/`SignatureAppearance`; `PAdES` switches the subfilter to
  `ETSI.CAdES.detached`, `Certify` adds a DocMDP certification, and `TimestampURL` embeds an RFC
  3161 timestamp. Re-signing an already-signed document appends an incremental update so the
  earlier signature stays valid. `Document.VerifySignatures` returns `Valid`, `IntegrityOK`,
  `CoversWholeDocument`, and the signer `Certificate` per signature field — trust-chain validation
  against your own store is the caller's responsibility.

### Forms (AcroForm)

- `Form.AddBarcodeField(pageNum, rect, name, symbology, value)` draws a Code128, QR, or PDF417 barcode in
  place of text (`form.AddBarcodeField(1, rect, "sku", pdf.BarcodeQR, "https://example.com/sku/123")`);
  `(*BarcodeField).Symbology()`/`SetSymbology()` read/change the encoding, and `SetValue` validates
  the new value encodes under the current symbology before writing it. All three encoders are pure
  Go, with no third-party package dependencies; a PDF417 symbol picks its column count to match the rectangle.
- Field values containing non-ASCII characters are encoded as UTF-16BE with a BOM. `Form.Export/
  ImportJSON` round-trips every value-carrying field as typed JSON keyed by full name (checkbox →
  bool, list box → array; push buttons are skipped, and `JSONExportOptions.OmitEmpty` drops empty
  fields); `Form.Export/ImportFDF` and `Form.Export/ImportXFDF` provide the same round-trip in
  Acrobat-interoperable FDF and XFDF.
- The `/AP` appearance stream of each text, button, and choice widget the library creates is
  pre-generated and regenerated on every value or style change (the widgets of an opened file keep
  their `/AP` until a change touches them), so a viewer that honours `/AP` (Acrobat, Foxit, browser viewers, MuPDF, Poppler) draws
  them as generated, without depending on `/AcroForm/NeedAppearances`.

### Outlines, Named Destinations, and Table of Contents

- `Document.Outlines()` is the root `OutlineItemCollection`; `NewOutlineItemCollection(doc)`
  constructs an unattached entry with an `IList`-equivalent surface (`Add`/`Insert`/`Remove`/
  `RemoveAt`/`At`/`Count`/`All`). All 8 destination types (XYZ/Fit/FitH/FitV/FitR/FitB/FitBH/
  FitBV) are supported; `Action` and `Destination` may both be set (viewers honor `/Dest` first).
- `Document.NamedDestinations()` reads both `/Catalog/Dests` (legacy) and `/Catalog/Names/Dests`
  (modern), writing modern-only with automatic migration on save.
- `Document.GenerateTOC` builds a clickable table of contents from the outline tree and inserts it
  as new page(s) at the front; `Page.AddTOC` renders a caller-supplied entry list into a
  rectangle, auto-paginating on overflow. `TOCOptions` controls the heading, per-level indent, and
  whether page numbers, dotted leaders, and links are drawn. A runnable example lives in
  [`_examples/toc`](_examples/toc).

### Attachments and Portfolios

- `Document.EmbeddedFiles()` manages document-level attachments through the
  `/Catalog/Names/EmbeddedFiles` name tree (ISO 32000-1 §7.11.4): `Add(path)`/
  `AddFromStream(name, r)` embed a file (MIME type detected from the extension), and each
  `*EmbeddedFile` exposes `Name()`, `Description()`/`SetDescription()`, `MIMEType()`, `Size()`,
  and `Data()`/`WriteTo(w)`/`Save(path)` to read it back. The page-pinned counterpart is
  `FileAttachmentAnnotation`.
- `Document.Collection()` presents those attachments as a **portfolio** (ISO 32000-1 §7.11.6 and
  §12.3.5): `SetView(CollectionViewDetails|Tiles|Hidden)` chooses the presentation mode,
  `Schema().Add(key, header, type)` declares the columns a viewer shows — text, number, and date
  columns carry per-file values, while `CollectionFieldFilename`/`Description`/`ModDate`/
  `CreationDate`/`Size` are derived from the attachment itself (`CollectionField.IsDerived()`) — and `SetInitialFile(name)` plus
  `SetSort(field, ascending)` control what opens first and how the list is ordered. Values are
  written per attachment with `EmbeddedFile.CollectionItem()`
  (`SetText`/`SetNumber`/`SetDate`, read back with `Text`/`Number`/`Date`). `IsPortfolio()`
  reports the state and `Remove()` reverts the document to a plain attachment list without
  touching the files. Folder hierarchies (`/Folders`) are out of scope.

### Document JavaScript and Open Actions

- `Document.JavaScript()` returns the document-level named-script collection, backed by the
  `/Catalog/Names/JavaScript` name tree (ISO 32000-1 §7.7.4 / §8.5.1) — `Add(name, script)`,
  `Get(name)`, `Has(name)`, `Remove(name)`, `Names()`, `Count()`, and `Clear()` manage it
  directly. This is distinct from the action-level `JavaScriptAction` that fires on an
  annotation click, not on the document-open event.
- `Document.OpenAction()`/`Document.SetOpenAction(act)`/`Document.RemoveOpenAction()` read, set,
  and clear the `/Catalog/OpenAction` entry (ISO 32000-1 §12.3.2 / §12.6.1) — the action a viewer
  runs when the document opens (GoTo, JavaScript, Named, …). A `GoTo` open action is bound to the
  document, so its destination resolves to a 1-based page number on read;
  `NewGoToDestinationAction(dest)` takes any of the eight explicit destination kinds or a
  `NamedDestination`, read back through `GoToAction.Destination()`; both round-trip through
  `Save` and coexist with named destinations. Document-level JavaScript executes in the
  recipient's viewer when the file is opened — embed only scripts you authored or audited.

### Deleting Pages and Inserting Blank Pages

- `Document.DeletePages(pageNums ...int)` removes one or more 1-based pages in place — page
  numbers are de-duplicated and validated before anything is removed, so a call that would remove
  every page returns an error and leaves the document unchanged; `Document.DeletePage(n)` is the
  single-page convenience form. A deleted page is not saved, and neither is what only it used
  (its content, its annotations, the images and fonts of no other page), also when pages share one
  resources dictionary: what no remaining page draws leaves it on save, fonts aside. A bookmark, link or named
  destination that pointed at it is left pointing at nothing. The same holds for whatever else a
  call removes (`ClearXMP`, `ImageInfo.Remove`, a deleted or flattened annotation, a removed
  attachment, form field or bookmark): no `RemoveUnusedObjects` is needed for it to be gone from
  the saved file.
  A form field shown only on deleted pages goes with them, value included (`Form().Fields()` no
  longer lists it; a field with widgets on other pages keeps those), and in a tagged document so
  do the structure elements that stood for the page's content, with their alternate and
  replacement text. An element with content on a page that stays is kept whole. The element
  that stood for a deleted annotation or form field goes the same way.
- `Document.AddBlankPage(width, height)`/`Document.AddBlankPageFromFormat(format)` append a blank
  page to the end of an already-open document; `Document.InsertBlankPage(position, width,
  height)`/`Document.InsertBlankPageFromFormat(position, format)` insert one at a specific
  1-based position instead — distinct from building a whole new document from scratch via
  `NewFlow`.

### Text Drawing and Right-to-Left / Arabic Shaping

- `TextStyle.RTL` (or simply including RTL characters) enables right-to-left/bidirectional layout
  for drawn text: a pure-Go Unicode Bidi Algorithm (UAX #9) implementation reorders each line
  into visual order, keeping embedded numbers and Latin runs left-to-right, and RTL paragraphs
  right-align by default. Arabic contextual shaping (connected letterforms plus lam-alef
  ligatures via Presentation Forms-B) renders proper Arabic with any font that covers the block,
  including DejaVu Sans, which ships in the repository's `testdata/` directory.
- Embedded OpenType fonts are shaped by their own GSUB/GPOS tables: a pure-Go shaping engine
  applies contextual forms, ligatures, kerning, and cursive and mark attachment following
  HarfBuzz's model (glyph-identical to HarfBuzz on a 54-string differential suite), so Arabic, Persian, and Urdu join in fonts without Presentation Forms-B
  (Amiri, Noto Naskh Arabic), vowel marks sit on their base letters, and Latin text kerns. It
  needs no API change — `AddText` shapes automatically — and shaped text stays extractable and
  searchable through `ToUnicode` mappings and `ActualText` spans.
- `(*Page).AddTextAt` draws a single line of text at an exact baseline position, and the package-level
  `MeasureText` and `GetFontMetrics` measure text and fonts the way `AddText` draws them, for a
  caller that does its own line breaking.
- `AddText` wraps at white space but never at a no-break space (U+00A0, U+202F, U+2007), starts a
  new line at CR, LF, CRLF, NEL, U+2028 and U+2029, and breaks a word too long for the line after a
  hyphen or at a soft hyphen (drawn as a hyphen there) before cutting it elsewhere. Invisible
  characters (zero-width space, joiners, soft hyphens not used as a break) draw nothing with every
  font, and `TextStyle.MissingGlyph` reports, or replaces, exactly the characters a font cannot show.
- `Document.CreateType3Font()` authors a Type3 font (ISO 32000-1 §9.6.5), whose glyphs are
  content streams rather than outlines: `AddGlyph(r, width)` returns a `*Page` canvas in glyph
  space (1000 units per em, baseline at `y = 0`) that accepts the whole drawing API, and the
  finished font drops into `TextStyle.Font` alongside Standard-14 and embedded faces. The font
  freezes on first use, embedding each glyph as a `/CharProcs` stream plus a generated
  `ToUnicode` CMap, so text drawn with custom symbols still extracts, searches, and renders.

### Vector Graphics and SVG Import

- `AddSVG`/`AddSVGFromStream` render a parsed SVG onto a page: basic shapes, the full SVG 1.1
  path syntax, transforms, `viewBox`/`preserveAspectRatio`, 147 CSS named colors, linear/radial
  gradients (`gradientUnits`/`gradientTransform`), `<text>`/`<tspan>` with font styling and a
  pluggable `SVGFontResolver` for non-Latin text, `<image>` (data URIs), `<defs>`/`<use>`/
  `<symbol>`, `<clipPath>` (clipping paths compile to PDF `W`/`W*` operators), `<mask>` (soft
  masks via a PDF Form XObject transparency group + ExtGState `/SMask`, honoring
  `maskUnits`/`maskContentUnits`), CSS `<style>` blocks, `<filter feDropShadow>`, and `<marker>`
  (`marker-start`/`marker-mid`/`marker-end` rotate via `orient=auto` along the path tangent, using
  `refX`/`refY` anchors). Unsupported and skipped silently: `<textPath>`, vertical writing
  modes, external `<image href>`, real Gaussian blur, and em/ex/% units on ordinary lengths (percentages work in gradient coordinates).

### Annotations

- `Page.Annotations()` returns the page's `AnnotationCollection`, with `Add`/`At`/`Delete`/
  `DeleteAt` managing the list directly.
- Supported subtypes: `Link` (with GoToURI/GoTo/Named/SubmitForm/ResetForm/JavaScript actions),
  `Highlight`, `Underline`, `StrikeOut`, `Squiggly`, `Square`, `Circle`, `Line`, `Ink`, `Text`,
  `FreeText` (Plain/Callout/Typewriter intents), `Stamp` (14 predefined visuals or a custom
  image), `Polygon`/`Polyline`, `Caret`, `FileAttachment`, `Redact`, and the printer's marks (`TrimMark`, `BleedMark`,
  `RegistrationMark`, `ColorBar`, and `PageInformation` annotations). Existing form widgets
  surface as read-only `WidgetAnnotation`; mutate them through the `Form` API instead.
- `FileAttachmentAnnotation` shows one of four icons (`Paperclip` default, `Graph`, `PushPin`,
  `Tag`); the embedded file's MIME type is auto-detected from its extension.
- Border styles (`Solid`/`Dashed`/`Beveled`/`Inset`/`Underline`) and 10 line-ending shapes are
  available on the drawing types; the drawing and markup types regenerate their `/AP/N` appearance
  stream on every property change, so no `/NeedAppearances` flag is needed. `Text` (sticky note) and
  `FileAttachment` annotations have no appearance of their own, so a viewer draws their icon until
  `ConvertToPDFA` (PDF/A-2 and later) gives them a plain one.
- `Document.ApplyRedactions()` removes text glyphs, images, paths, and shadings inside a
  `Redact` annotation's `/QuadPoints` (its `/Rect` when it has none); `ValidateRedactions()` is a recommended pre-flight check.
  An image covered only in part, as a scanned page is, keeps its place and loses the pixels under
  the redaction, in its masks too; elsewhere it is kept as it was where it can be (Flate, LZW, CCITT and
  JBIG2 images come out as lossless Flate; a JPEG stays a JPEG with the same size, sampling and
  quantization, so pixels outside the blocks the redaction's edge runs through are what they were
  to within a rounding, except that one with a colour-key mask or an Indexed colour space becomes
  Flate (unless its `/ColorTransform` is 0); a grey or RGB JPEG 2000 image becomes Flate if it was coded without loss and the result is
  not much larger than the file, and a high-quality JPEG otherwise, while CMYK, Indexed and
  colour-key-masked JPEG 2000 images become Flate). An image that cannot be decoded is an error then, which
  `ValidateRedactions()` reports; a redaction over all of it removes it. What the cell of a tiling
  pattern or the group of a soft mask shows under the redaction, and nowhere outside it, is taken
  out of them as well. A path that crosses the redaction is cut at its edge, so that what it
  drew under the redaction (a word set as outlines, a drawn signature) is not kept in the file
  behind a clip. An annotation lying wholly under the redaction is deleted with its pop-up
  and replies, and a form field all of whose widgets are under it loses its value; one covered
  only in part keeps its data (what it draws under the redaction is removed). The text a document
  carries for redacted content goes with it: a structure element of a tagged document whose
  content was redacted, and every element above it, loses `/ActualText`, `/Alt`, `/E` and `/T`,
  and marked content loses the first three from its property list; an element that names a page
  but no content on it, or content that draws nothing, loses them when its page lost anything.
  What was redacted is also taken out of resources other pages share, unless they draw it.
  `NewJavaScriptAction` carries a documented security warning — embedded
  JavaScript executes in the recipient's viewer.

### Stamps

- `TextStamp`, `ImageStamp`, `PageNumberStamp`, `PdfPageStamp` (which stamps in a page from
  another PDF), and `FormStamp` (a form of the document, from `CreateForm`, `ImportForm`,
  `ImportPage` or `Page.Forms`) overlay or underlay content via `(*Page/*Document).AddStamp`, with
  `Opacity` (of a page or form as a whole), centre-pivot `RotateAngle`, alignment, and a
  `Background` behind-content flag; a NaN or infinite value in them is an error.
  `PageNumberStamp.Format` uses `{0}`/`{1}` placeholders for the page number and total (e.g.
  `"Page {0} of {1}"`).

### Validation: Structural, PDF/A, and PDF/UA

- `Validate` is a structural-integrity check only (`INVALID_HEADER`/`XREF_ERROR`/`OBJECT_ERROR`/
  `PAGE_TREE_ERROR`/`STREAM_ERROR`/`ENCRYPTED` issue codes) — not a PDF/A or PDF/UA conformance
  check.
- `ValidatePDFA(PDFA1B/2B/3B/1A/2A/3A/2U/3U/4/4E/4F)` inspects the XMP `pdfaid` identifier and undeclared XMP
  properties, font embedding and `/CIDSet`, encryption, forbidden actions, the ICC OutputIntent
  against device colour, transparency and layers (PDF/A-1), image interpolation, XFA, annotation
  flags and appearances, and metadata compression, and reads the embedded font programs for widths
  that disagree with the font dictionary, glyphs they do not define, and `.notdef`; the "a" levels
  additionally require a Tagged PDF (structure tree + `/Lang`). It checks the limits the parts set:
  the range of integers and reals, the length of strings and of names (`NAME_TOO_LONG`, 127
  bytes), the nesting of `q` in a content stream (`GRAPHICS_STATE_NESTING_TOO_DEEP`, 28), the
  colourants of a DeviceN space (`DEVICEN_TOO_MANY_COLORANTS`: 8 in PDF/A-1, 32 in PDF/A-2 and
  PDF/A-3), the CIDs of an embedded CMap (`CID_OUT_OF_RANGE`, 65,535), the number of indirect
  objects (`TOO_MANY_OBJECTS`, 8,388,607), for PDF/A-1 arrays of more than 8,191 elements and
  dictionaries of more than 4,095 entries (`ARRAY_TOO_LONG`, `DICTIONARY_TOO_LARGE`; a PDF/A-1
  document of more than 8,191 pages is reported, as its page tree is written as one array), and
  for PDF/A-2 and PDF/A-3 page boundaries of 3 to 14,400 units in each direction
  (`PAGE_SIZE_OUT_OF_RANGE`). PDF/A-4 sets none of these limits. From PDF/A-2 on, a DeviceN
  colour space in use needs a `/Colorants` entry for each of its spot colourants
  (`DEVICEN_COLORANT_MISSING`), and Separation spaces of one name must share their alternate space
  and tint transform (`SEPARATION_INCONSISTENT`). An operator PDF does not define, in anything the
  pages draw, is reported in every part (`UNDEFINED_OPERATOR`), between `BX` and `EX` too. A stream past the
  decoding limits (1 GiB for a stream; for a call 1 GiB and 2,048 bytes for each byte of the file)
  is not read, and the report then carries `STREAM_NOT_DECODED` and is not conformant, as nothing
  in that stream was checked; `ValidatePDFUA` does the same with `UA_STREAM_NOT_DECODED`.
- `ConvertToPDFA` strips encryption and forbidden actions, removes embedded files and flattens
  transparency for PDF/A-1, sets annotation print flags and draws the appearances annotations are
  missing, turns off image interpolation, removes XFA and transfer functions, embeds the fonts the
  document actually draws with — Standard-14 and other simple fonts through bundled
  metric-compatible clones, composite (CJK) fonts as a subset of the matching installed face, and
  Symbol or ZapfDingbats from a face registered through `AddFontFile`/`AddFontFolder` or installed on the system — adds a
  pure-Go sRGB ICC OutputIntent, adds the `/Colorants` entries a DeviceN space is missing (PDF/A-2
  and later), and writes a `pdfaid` XMP packet that agrees with `/Info`, then
  returns a report of whatever still fails. DeviceCMYK content is not converted and is reported;
  `ConvertDeviceCMYKToRGB`, called first, recolours it the way the renderer shows it, at the cost of
  the CMYK values, and leaves ICCBased CMYK alone.
  The report covers the rules this library knows about, not every rule of the standard, so
  confirm conformance with veraPDF when it matters.
- PDF/A-4 (`PDFA4`, `PDFA4E`, `PDFA4F`) is written as a PDF 2.0 file. `/Info` is forbidden there, so
  `ConvertToPDFA` moves its contents to XMP and `Info()` comes back empty. JavaScript and field
  actions stay, as this part allows them. `PDFA4` requires any attachment to be PDF/A-1, 2 or 4 itself;
  `PDFA4F` takes any file and requires at least one; only `PDFA4F` allows file-attachment annotations.
- `ValidatePDFUA` checks the PDF/UA-1 (ISO 14289-1) requirements a program can decide: a Tagged PDF
  with `/StructTreeRoot` + `/ParentTree`, a declared `/Lang`, the `pdfuaid` identifier, a displayed
  XMP title, embedded fonts, alternate text on every figure/formula, `/Scope` on every `/TH`,
  headings in order, and accessibility not blocked by encryption. `ConvertToPDFUA` repairs what can
  be repaired without knowing the content; a file may be both PDF/A and PDF/UA. The check covers a
  subset of PDF/UA-1 and does not verify reading order or that every content item is tagged, so use
  a validator such as PAC or veraPDF for sign-off.

### Tagged PDF Authoring

- `AddTaggedTable` renders a `Table` and builds its `/Table → /TR → /TH`/`/TD` structure in one
  call (repeating header rows become `/TH`); `AddTaggedList` does the same for bulleted/numbered
  lists (items that fall below the rectangle are dropped; there is no pagination). Table cell
  backgrounds and borders and floating-box decoration are marked as artifacts automatically;
  headers, footers and page numbers stay out of the structure tree when drawn inside
  `Page.TagArtifact`.
- `StructElement.AddObjectReference` associates a structure element directly with an annotation via
  an `/OBJR` (ISO 32000-1 §14.7.4.4) instead of marked content — the way a `/Link` element points at
  its `LinkAnnotation` — and composes with `AddChild`/`TagContent` rather than replacing them.
- `Document.AutoTag(AutoTaggingSettings)` tags a document that has no structure tree: text is
  grouped into headings, paragraphs, lists and tables (with header rows and cell spans) in reading
  order, images become figures, and repeating headers/footers, watermarks and drawn graphics are
  marked as artifacts. Headings come from the bookmarks or from font sizes
  (`HeadingRecognitionStrategy`, as in Aspose.PDF for .NET). The result is best-effort: complex layouts may be grouped imperfectly. Only marked-content
  operators are inserted, so pages render and extract exactly as before. Figures carry no alternate text —
  `ImageDescriptionCopilot.FillAltTexts` writes it. Links, form fields and other annotations join
  the tree too. Rewriting page content invalidates
  existing digital signatures. Follow with `ConvertToPDFUA()` for PDF/UA-1, `ConvertToPDFA(PDFA2A)` for an
  accessible archive, or both.

### Rendering to Images

- The renderer draws vector graphics (paths, Gray/RGB/CMYK/Separation/DeviceN colour, shadings,
  tiling patterns, clipping, alpha, soft masks, blend modes), images (Image XObjects, stencil
  masks, CCITT Group 3/4 fax, JBIG2 bilevel scans, JPEG2000 colour scans including MRC
  stencil-masked layers), and text (embedded TrueType/CFF/Type3, non-embedded fonts via bundled
  metric-compatible substitutes, non-embedded CJK via predefined Adobe CMaps rendered from
  installed system fonts), and annotation appearances (AcroForm field widgets, stamps,
  highlights, free text, …) to PNG/JPEG/GIF/BMP/TIFF at a default 150 DPI over the CropBox.
  Transparency groups drawn with a group alpha, blend mode or soft mask composite off-screen as one
  object, with knockout semantics for fills, strokes and glyphs (an image inside a knockout group
  composites normally). Unsupported elements (mesh and function-based shadings, non-embedded
  Symbol and ZapfDingbats with no registered covering face) are skipped rather than failing the render (a page whose canvas would exceed 2^28 pixels at the chosen DPI is refused with an error). Embedded fonts render via `/FontFile3` (CFF/
  Type1C and CID-keyed) and TrueType tables; non-embedded fonts resolve through fonts registered
  with `AddFontFolder`/`AddFontFile`/`AddSystemFonts`, covering exact/installed fonts including
  `.ttc` collections and `.otf`/CFF; JPEG2000 colour
  scans (`/JPXDecode`) are decoded including MRC high-resolution stencil-masked foreground layers.

### HTML, SVG, and Markdown Conversion

- `SaveHTML`/`WriteHTML` export one single-file HTML document with no JavaScript and, by default, no external
  assets (`ResourceWriter`/`ResourceDir` write the heavy binary parts out instead); text is selectable and Ctrl+F-searchable in every mode, link annotations become
  clickable `<a>` overlays in the positioned modes (not the reflowable one), and the opt-in
  `InteractiveForms` turns text (number and date fields become typed inputs), checkbox, radio,
  combo, and list fields into real browser controls, and a push button with a submit-form or
  reset-form action into a submit/reset button, in the text and native modes only; other push
  buttons and signatures keep their static look.
- `SaveSVG`/`WriteSVG` export standalone true-vector SVG with real Bézier paths, native strokes,
  and glyph-outline text (no font dependencies, so the text is not selectable); `SVGSaveOptions.DPI` (default 150) sets the
  viewBox scale and the resolution of the small raster patches used only where shadings/patterns/soft masks can't be
  expressed in SVG.
- `MarkdownToDocument`/`FromStream` render headings, styled bold/italic/code/link runs, task
  checkboxes, block quotes, code cards, and GFM tables into a paginated PDF; `MarkdownOptions.
  FontFamily`/`CodeFontFamily` (or explicit `LoadFont` faces) cover non-Latin text. `SaveMarkdown`/
  `WriteMarkdown` reverse the process, inferring headings from font size and recovering
  bold/italic/code runs, links, and lists (nesting is capped at one level); the tables `TableAbsorber` detects come back as
  GFM pipe tables (the first row is the header, and merged cells flatten).

### AI Copilots

- `ai.NewSummaryCopilot` produces plain-text or, with `ai.SummaryOptions.Markdown` set,
  Markdown-rendered document summaries — the model is asked to format the summary as Markdown,
  which is then rendered through the same `MarkdownToDocument` pipeline used elsewhere;
  `ai.NewOcrCopilot` recognizes scanned pages (auto-detected by almost no extractable text plus
  an image covering most of the page) and its `MakeSearchable` method writes the recognized text back as an
  invisible, selectable layer; `ai.NewChatCopilot` answers questions about a document with
  conversation history; `ai.NewImageDescriptionCopilot` and its `FillAltTexts` method fill missing
  `/Alt` text on a tagged document's figures. The copilots reach a model through the `ai.AIClient` interface; the bundled `OpenAIClient`
  and `LLMOCREngine` work over any OpenAI-compatible endpoint (OpenAI, LiteLLM, Ollama, …), and
  `ai.NewOcrCopilot` accepts any `ai.OCREngine`. The `ai` package is implemented with the standard
  library only.

### Text Extraction, Search, and Images

- `SearchText` (literal, case-insensitive, or RE2 regex, with an optional region) returns
  per-match bounding boxes built from per-glyph positions; `ReplaceText` redraws the replacement
  at the same baseline/size/colour in a metric-compatible Standard-14 face (or, for text that face
  cannot show, in `ReplaceOptions.Font` or the original's family found by name), and with
  `ReplaceAdjustmentShiftRestOfLine` moves the rest of the line by the change in width so a
  longer replacement does not overlap what follows. `ReplaceOptions.Rectangle` lays the
  replacement out as a paragraph instead — wrapped at whole words, optionally justified
  (`ReplaceAdjustmentAdjustSpaceWidth`), shrunk or scaled to fit (`FontSizeAdjustment`), its
  edges moved with `LeftAdjustment`/`RightAdjustment`. A literal query matches within a line; a
  regular expression also matches across line breaks (and, on a document, across pages), each
  match carrying one segment per line; `SearchForTextRelatedGraphics` also reports the
  colour of the highlight or cell shading each match is drawn over.
  `RemoveAllText` on a page or a document removes every text operator from the page content and
  from the Form XObjects it draws (annotation appearances, tiling-pattern cells and Type3 glyph
  procedures are left as they are), and keeps graphics and images. What a document carries for text goes with the text when it is
  removed or replaced, by these calls, `ApplyTextChanges`, `MarkupParagraph.SetText` and
  `TableAbsorber.Remove`, as in `ApplyRedactions`: marked content loses `/ActualText`, `/Alt` and
  `/E`, and in a tagged document the structure element of the text, with every element above it,
  loses those and `/T`; what still holds of them is yours to set again.
- `Document.ExtractImages()`/`Page.ExtractImages()` decode every image on all pages (or one page)
  as JPEG (DCTDecode passthrough) or PNG, across DeviceRGB/DeviceGray/DeviceCMYK/Indexed/ICCBased
  color spaces (and, on `main` but not yet in a tagged release, Separation/DeviceN/Lab/CalGray ones converted to RGB or grey), with soft masks
  applied as PNG alpha; `Document.ImageInfos()`/`Page.ImageInfos()`
  list the same images' position, size, and color space *without* decoding pixel data, for fast,
  selective extraction (call `.Extract()` on just the ones you need). `AddImage`/
  `AddImageFromStream` (a file path or an `io.Reader`, respectively; an Image XObject either way)
  is the recommended default for anything larger than a tiny icon, where `AddInlineImage` is more
  appropriate.
- `ImageToDocument(path, opts...)`/`ImageToDocumentFromStream(r, opts...)` build a brand-new
  single-page `*Document` from a standalone JPEG or PNG file, with `ImageToDocumentOptions`
  controlling an explicit `PageWidth`/`PageHeight` (applied only when both are above 0, with the
  image fitted inside the margins; otherwise the page is the image's size at its own DPI plus the
  margins). An already-placed page image can be swapped in place with `ImageInfo.Replace(path)`/
  `.ReplaceFromStream(r)` (format auto-detected from magic bytes; position and size on the page
  stay unchanged even if the new image's own dimensions differ) or removed entirely with
  `ImageInfo.Remove()` (deletes the XObject reference and its drawing operators from the page;
  other pages that draw the image keep it, and it is not saved once nothing does; in a tagged
  document its description goes from the structure too. An inline image
  and one nested inside a Form XObject cannot be removed: that returns an error). `Replace` changes
  the image wherever the document draws it.

</details>

## Documentation & Resources

- **[Getting started guide](https://docs.aspose.org/pdf/go/)** — installation, walkthroughs, and feature guides for this library.
- **[How-to guides & FAQ](https://kb.aspose.org/pdf/go/)** — task-focused answers for common PDF-processing questions.
- **[Full API reference](https://reference.aspose.org/pdf/go/)** — the complete, browsable reference for the public API surface (the [API reference](#api-reference) section above covers the essentials).
- **[Contributing guide](CONTRIBUTING.md)** — development setup and how to submit changes.
- **[Security policy](SECURITY.md)** — how to report a vulnerability privately.
- **[Changelog](CHANGELOG.md)** — release history and notable changes.
- Found a bug or have a feature request? [Open an issue](https://github.com/aspose-pdf-foss/aspose-pdf-foss-for-go/issues) on GitHub.

## Scope and Limitations

- Viewer permissions (`Permissions`/`SetPermissions`) are enforced by PDF viewers, not by this
  library — the encryption bitfield is written into the file, but the library itself is not a
  DRM mechanism.
- Linearization (`SaveLinearized`/`WriteToLinearized`) cannot be combined with encryption or
  digital signing in the same document.
- Certificate-based encryption accepts RSA recipients only (PKCS#1 v1.5 key transport); elliptic
  curve recipients (key agreement) and the legacy RC4 sub-filters are not written.
- OpenType shaping covers Arabic-family, Hebrew, and simple (Latin, Cyrillic, Greek) scripts; the
  Indic, Khmer, Myanmar, and Hangul reordering shapers and vertical text are not implemented.
- `ConvertToPDFA` embeds a font only when a face is available to it: Symbol and ZapfDingbats need
  one registered through `AddFontFile`/`AddFontFolder` or installed (no metric-compatible clone is
  bundled),
  and a composite font needs the matching face installed. A font whose licensing bits forbid
  embedding is left alone. Confirm full conformance with a dedicated validator such as veraPDF.
- `ConvertDeviceCMYKToRGB` leaves what it cannot convert in place, and `ValidatePDFA` keeps reporting
  it: mesh shadings holding colours in their data, DeviceN spaces of more than 8 colorants, JPEG
  images with a colour-key mask, and images or functions that cannot be decoded.
- `FlattenTransparency` only looks at a page's content stream and `/Resources` graph; an
  annotation's own opacity or the transparency inside its `/AP` appearance stream is untouched —
  flatten annotations into page content first (`Annotation.Flatten()`/
  `AnnotationCollection.Flatten()`) if that also needs to go. It also only rasterizes whole pages,
  not just the transparent region within one; a flattened page keeps its text as an invisible,
  searchable layer unless `FlattenTransparencyOptions.NoTextLayer` is set.
- The built-in renderer does not support mesh shadings (PDF shading types 4-7) or function-based
  shadings (type 1); axial and radial shadings, patterns, and blend modes render normally.
- `ConvertToGrayscale` maps device colours, images, and shadings/patterns to their luminance grey
  in place, but Separation/DeviceN, Indexed, and PostScript/sampled shading functions are
  best-effort only.
- `MarkdownToDocument` has no syntax highlighting yet; `SaveMarkdown` writes a table only where
  `TableAbsorber` detects one (merged cells flatten, as GFM has no spans) and caps inferred heading
  levels at 3.
- A literal `SearchText`/`ReplaceText` query matches within a single text line; use a regular
  expression (`\s+` between words) for one that may straddle a line break. A replacement across
  lines goes on the first line, and the matched text on later lines is removed.
- Scanned pages are auto-detected (fewer than three bytes of extractable text plus an image covering
  at least 70% of the page); `OcrOptions.Pages` limits recognition to the listed pages that still
  look scanned, and `OcrOptions.All` forces recognition of every page (or every listed page) even
  when it already carries extractable text. The
  bundled `LLMOCREngine` returns line-level OCR text with no coordinates, so
  `MakeSearchable` positions the hidden searchable text on an even grid rather than exact
  per-word boxes; implement the one-method `ai.OCREngine` interface over an engine that reports
  word boxes (e.g. Tesseract or a cloud OCR service) for exact alignment on unrotated pages (a
  page with a non-zero `/Rotate` always uses the grid layout). For non-Latin text,
  pass a Unicode font via `OcrOptions.Font` (see `Document.LoadFont`).
- The AI copilots (summarization, OCR, chat, alt-text) send extracted document text and/or
  rendered page images to the configured endpoint. For sensitive documents, point the client at a
  local endpoint (e.g. Ollama) — the same client code works unchanged.
- `Table` does not yet support content-driven auto-fit column widths, per-side border dash
  patterns, or a `RowSpan` group splitting across a page break.

For commercial support, see
[Aspose.PDF for Go — Enterprise Edition](https://products.aspose.com/pdf/go-cpp/).

## Development and Testing

```bash
go build ./...
go test ./...
```

Standalone runnable example programs live in `_examples/<name>/main.go` (excluded from
`go build ./...`/`go test ./...` by their leading underscore); run one directly with
`go run ./_examples/<name>`. Short, focused API examples live as `ExampleXxx` functions in
`examples_test.go`, validated by `go test` via their `// Output:` comments and surfaced on
pkg.go.dev next to each documented function. Test PDF fixtures live under `testdata/`.

## Third-Party Notices

The compiled library links against nothing but the Go standard library, and its PDF primitives
— the parser, writer, raster renderer, SVG and Markdown engines, and the PKCS#7/CMS signing code
— are implemented in Go within the module. It bundles Latin-subset copies of four
metric-compatible open fonts (Arimo, Tinos, Cousine, and Carlito), used to render the PDF
Standard-14 fonts and Calibri when no embedded or system font is available, licensed under the
SIL Open Font License 1.1 — see [fonts/LICENSE.txt](fonts/LICENSE.txt). It also embeds Adobe's
predefined CJK CMaps and CID-to-Unicode tables (the `cjk_cmaps/` directory, generated from Adobe's
cmap-resources), which back non-embedded CJK fonts, under the BSD 3-Clause License — see
[`cjk_cmaps/SOURCE.md`](cjk_cmaps/SOURCE.md). The PDF417 codeword-to-bar
table (defined by ISO/IEC 15438 Annex A) was extracted from ZXing (Apache License 2.0) and verified
against zint — see [`third_party/PDF417-TABLE-NOTICE.txt`](third_party/PDF417-TABLE-NOTICE.txt).

## License

This project is licensed under the [MIT License](LICENSE). The MIT License permits use, copying,
modification, distribution, sublicensing, and commercial use, provided its copyright and
permission notice are retained. The software is provided without warranty.

The library also bundles the Arimo, Tinos, Cousine, and Carlito font families under the SIL Open
Font License 1.1, used to render the PDF Standard-14 fonts (and Calibri) when no embedded or
system font is available — see [fonts/LICENSE.txt](fonts/LICENSE.txt). It further embeds Adobe's
predefined CJK CMaps under the BSD 3-Clause License ([`cjk_cmaps/SOURCE.md`](cjk_cmaps/SOURCE.md))
and a PDF417 codeword table derived from ZXing under the Apache License 2.0
([`third_party/APACHE-2.0.txt`](third_party/APACHE-2.0.txt)) (SPDX: `MIT AND OFL-1.1 AND
BSD-3-Clause AND Apache-2.0` for the distribution as a whole). The MIT license above covers the
library's own code.
