// SPDX-License-Identifier: MIT

package asposepdf

import "reflect"

// Separation and DeviceN colour spaces (ISO 32000-1 §8.6.6.4) name one or more
// colorants whose tint values are mapped, through a tint-transform function,
// into an alternate device space. The renderer resolves the space set by cs/CS
// and, on sc/scn, runs the tint operands through the transform to an RGB colour.

// tintFunc converts a set of tint values to an 8-bit RGB colour.
type tintFunc func(tints []float64) (uint8, uint8, uint8)

// namedColorSpace resolves a colour-space operand: a device space name is
// returned as-is; any other name is looked up in /Resources/ColorSpace.
func (rd *renderer) namedColorSpace(name string) pdfValue {
	switch name {
	case "/DeviceRGB", "/DeviceGray", "/DeviceCMYK", "/Pattern", "/G", "/RGB", "/CMYK":
		return pdfName(name)
	}
	if csd, ok := resolveRefToDict(rd.page.doc.objects, rd.res["/ColorSpace"]); ok {
		return csd[name]
	}
	return nil
}

// spaceUnderPattern gives, for a Pattern space with a space under it
// ([/Pattern base], the space of an uncoloured tiling pattern's colour), the
// space under; any other space is returned as it is.
func (rd *renderer) spaceUnderPattern(csVal pdfValue) pdfValue {
	if arr, ok := resolveRefToArray(rd.page.doc.objects, csVal); ok && len(arr) >= 2 && operandName(arr[0]) == "/Pattern" {
		return arr[1]
	}
	return csVal
}

// tintConverter builds a tintFunc for a /Separation or /DeviceN colour space, or
// nil for any other space (the caller then uses device colour by operand count).
func (rd *renderer) tintConverter(csVal pdfValue) tintFunc {
	return rd.tints.get(rd.page.doc.objects, csVal)
}

// tintCache keeps the tintFunc built for each colour space during one walk
// of a page. Building one decodes and parses the space's function or ICC
// profile, and a content stream may select the space before every colour:
// with a profile left encoded at open (larger than maxEagerDecode) each
// selection decoded it again (GHSA-rjcr-8c3j-4jpm point 5).
type tintCache map[any]tintFunc

// get is csTintConverter, built once per colour space value.
func (c *tintCache) get(objects map[int]*pdfObject, csVal pdfValue) tintFunc {
	var key any
	switch v := csVal.(type) {
	case pdfName:
		key = v
	case pdfRef:
		key = v.Num
	case pdfArray:
		if len(v) > 0 {
			key = reflect.ValueOf(v).Pointer()
		}
	}
	if key == nil {
		return csTintConverter(objects, csVal)
	}
	if f, ok := (*c)[key]; ok {
		return f
	}
	if *c == nil {
		*c = tintCache{}
	}
	f := csTintConverter(objects, csVal)
	(*c)[key] = f
	return f
}

// csTintConverter builds the tintFunc for an array-defined /Separation or
// /DeviceN colour space (the only forms that carry a tint transform), or nil for
// any other space. Standalone (no /Resources lookup) so non-renderer callers —
// e.g. shadings — can resolve a DeviceN colour model too.
func csTintConverter(objects map[int]*pdfObject, csVal pdfValue) tintFunc {
	arr, ok := resolveRefToArray(objects, csVal)
	if !ok || len(arr) < 2 {
		return nil
	}
	// A non-sRGB ICCBased space converts sc/scn operands through the
	// profile (epic pdf-go-16u); sRGB-like profiles keep the fast
	// count-based path (iccProfileFromCS returns nil for them).
	if operandName(arr[0]) == "/ICCBased" {
		prof := iccProfileFromCS(objects, csVal)
		if prof == nil {
			return nil
		}
		return func(vals []float64) (uint8, uint8, uint8) {
			if len(vals) != prof.nComp {
				return compsToRGB(vals)
			}
			r, g, b := prof.toSRGB(vals)
			return uint8(r*255 + 0.5), uint8(g*255 + 0.5), uint8(b*255 + 0.5)
		}
	}
	switch operandName(arr[0]) {
	case "/Separation", "/DeviceN", "/Lab":
	default:
		return nil
	}
	// The tints go through the tint transform into the alternate, read as
	// the space it is: a Lab alternate was read as RGB values, so a grey
	// spot colour was drawn red (pdf-go-mvs0).
	cs, ok := spaceOf(objects, csVal, 0)
	if !ok {
		return nil
	}
	return func(tints []float64) (uint8, uint8, uint8) {
		if len(tints) != cs.n {
			tints = append(make([]float64, 0, cs.n), tints[:min(len(tints), cs.n)]...)
			for len(tints) < cs.n {
				tints = append(tints, 0)
			}
		}
		return cs.toRGB(tints)
	}
}

// compsToRGB converts alternate-space components to RGB by their count
// (1=gray, 3=RGB, 4=CMYK), mirroring the shading colour model inference.
func compsToRGB(c []float64) (uint8, uint8, uint8) {
	switch len(c) {
	case 1:
		return gray8(c[0])
	case 4:
		return cmykToRGB8(c[0], c[1], c[2], c[3])
	default:
		if len(c) >= 3 {
			return clamp8(c[0]), clamp8(c[1]), clamp8(c[2])
		}
		return 0, 0, 0
	}
}
