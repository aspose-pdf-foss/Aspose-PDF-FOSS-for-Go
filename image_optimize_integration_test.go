// SPDX-License-Identifier: MIT

package asposepdf_test

import (
	"os"
	"path/filepath"
	"testing"

	asposepdf "github.com/aspose-pdf-foss/aspose-pdf-foss-for-go"
)

func TestOptimizeImagesRoundTrip(t *testing.T) {
	doc, err := asposepdf.Open("testdata/PdfWithImages.pdf")
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	count, err := doc.OptimizeImages(asposepdf.OptimizeImageOptions{
		MaxDPI:           150,
		JPEGQuality:      75,
		ConvertPNGToJPEG: true,
	})
	if err != nil {
		t.Fatalf("OptimizeImages: %v", err)
	}
	t.Logf("optimized %d images", count)
	if count == 0 {
		t.Error("expected at least 1 image optimized")
	}

	outDir := filepath.Join("result_files", "TestOptimizeImagesRoundTrip")
	os.MkdirAll(outDir, 0o755)
	outPath := filepath.Join(outDir, "output.pdf")
	if err := doc.Save(outPath); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Validate the output.
	report, err := asposepdf.Validate(outPath)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !report.Valid {
		for _, issue := range report.Issues {
			t.Errorf("validation issue: [%s] %s", issue.Code, issue.Message)
		}
	}

	// Verify file size decreased, against the same document saved without
	// optimizing: the source file packs its structure tree into object streams
	// this save does not use, so its own size is no measure. (Comparing with it
	// passed only while the structure tree was lost on open, pdf-go-47d9.)
	plain, err := asposepdf.Open("testdata/PdfWithImages.pdf")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	plainPath := filepath.Join(outDir, "plain.pdf")
	if err := plain.Save(plainPath); err != nil {
		t.Fatalf("save: %v", err)
	}
	plainInfo, _ := os.Stat(plainPath)
	outInfo, _ := os.Stat(outPath)
	t.Logf("saved as is: %d bytes, optimized: %d bytes", plainInfo.Size(), outInfo.Size())
	if outInfo.Size() >= plainInfo.Size() {
		t.Error("expected smaller file size after optimization")
	}
}
