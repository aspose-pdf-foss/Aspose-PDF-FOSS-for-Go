// SPDX-License-Identifier: MIT

package asposepdf

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
)

// Replace replaces the image data with a new image from a file.
// Format is detected by magic bytes (JPEG, PNG). Dimensions may change.
// Position and size on the page remain unchanged.
// The image is replaced wherever the document draws it: one that several pages
// share, a logo for example, changes on all of them.
// Nothing of the old image is applied to the new one, its masks included, and
// nothing of it is saved. In a tagged document the structure element that
// stands for the image keeps its alternate text.
func (info *ImageInfo) Replace(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("replace image: %w", err)
	}
	return info.replaceFromBytes(data)
}

// ReplaceFromStream replaces the image data with a new image from a reader.
func (info *ImageInfo) ReplaceFromStream(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("replace image: %w", err)
	}
	return info.replaceFromBytes(data)
}

// imagePlaceEntries are the entries of an image's dictionary that hold for
// whatever image is in its place: its name, the layer it is on, the structure
// element it belongs to, and how to bring it to the page.
var imagePlaceEntries = []string{"/Name", "/OC", "/StructParent", "/Interpolate", "/Intent"}

func (info *ImageInfo) replaceFromBytes(data []byte) error {
	if info.stream == nil || info.page == nil {
		return fmt.Errorf("image info: no image data")
	}
	if len(data) == 0 {
		return fmt.Errorf("replace image: empty data")
	}

	format, err := detectImageFormat(data)
	if err != nil {
		return err
	}

	newStream, newSmask, err := createImageXObject(data, format)
	if err != nil {
		return err
	}

	// The dictionary gets the entries of the new image. Those of the old one
	// go, except for what is said of its place in the document: a mask or a
	// decoding would be applied to the new samples, and a description, another
	// version or a mask held as an object would stay in the file.
	d, dict := info.page.doc, info.stream.Dict
	for key := range dict {
		if !slices.Contains(imagePlaceEntries, key) {
			d.takeOut(dict, key)
		}
	}
	maps.Copy(dict, newStream.Dict)
	if newSmask != nil {
		dict["/SMask"] = pdfRef{Num: d.nextID}
		d.objects[d.nextID] = &pdfObject{Num: d.nextID, Value: newSmask}
		d.nextID++
	}
	info.stream.Data = newStream.Data
	info.stream.Decoded = newStream.Decoded
	return nil
}
