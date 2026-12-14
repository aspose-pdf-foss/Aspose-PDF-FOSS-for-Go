// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

// The spot colourants of PDF/A-2 and later (ISO 19005-2 §6.2.4.4, kept by
// parts 3 and 4): every spot colourant of a DeviceN or NChannel space needs an
// entry in the /Colorants dictionary of the space's attributes, and all
// Separation spaces of one name, those entries among them, must have the same
// alternate space and tint transform. Each rule is read as veraPDF 1.30
// applies it (6.2.4.4-1 and 6.2.4.4-2), compared on the files of
// colorantCases. Part 1 has neither rule.

// processColorants are the colourant names that need no entry, being the
// process colourants of a CMYK device.
var processColorants = map[string]bool{"/Cyan": true, "/Magenta": true, "/Yellow": true, "/Black": true}

// spotSpaces are the DeviceN and Separation spaces a document uses: selected
// by content, the space of an image or a shading, or the base of an Indexed
// space that is. A space only a Pattern space rests on does not count, nor
// one a resource dictionary lists and nothing selects, as veraPDF passes
// both. The Separation spaces in the /Colorants of a DeviceN space in use
// are in use too.
type spotSpaces struct {
	d           *Document
	deviceN     []pdfArray
	separations []pdfArray
	seen        map[*pdfValue]bool // by an array's first element: one array, however often it is reached
	sigs        map[int]string     // signature by object number
}

// hasSpotSpaces reports whether any object holds a DeviceN or Separation
// space at all, so that a document without one costs a walk of its objects
// and no reading of its content.
func (d *Document) hasSpotSpaces() bool {
	var has func(v pdfValue) bool
	has = func(v pdfValue) bool {
		switch x := v.(type) {
		case pdfDict:
			for _, e := range x {
				if has(e) {
					return true
				}
			}
		case pdfArray:
			if len(x) >= 4 {
				if n := operandName(x[0]); n == "/DeviceN" || n == "/Separation" {
					return true
				}
			}
			for _, e := range x {
				if has(e) {
					return true
				}
			}
		case *pdfStream:
			return has(x.Dict)
		}
		return false
	}
	for _, obj := range d.objects {
		if has(obj.Value) {
			return true
		}
	}
	return has(d.catalog)
}

// inlineImageSpace is the colour space an inline image names among the
// resources of its content stream (ISO 32000-1 §8.9.7; the parser has made
// its /CS a /ColorSpace). A space written out in the image is not this: it is
// a device space, or an Indexed space that is to rest on one, and a name under
// it is not looked up, as veraPDF does not look it up.
func inlineImageSpace(op contentOp) (pdfName, bool) {
	dict, _ := at(op, 0).(pdfDict)
	name, ok := dict["/ColorSpace"].(pdfName)
	return name, ok
}

// spotSpacesInUse finds the spaces: the dictionaries with a /ColorSpace that
// is an array (an image, a shading), the cs and CS operators of every
// content stream, and the spaces its inline images name.
func (d *Document) spotSpacesInUse() *spotSpaces {
	s := &spotSpaces{d: d, seen: map[*pdfValue]bool{}, sigs: map[int]string{}}
	d.pdfaWalkDicts(func(dict pdfDict) {
		if space, ok := resolveRef(d.objects, dict["/ColorSpace"]).(pdfArray); ok {
			s.use(space, nil, 0)
		}
	})
	d.forEachContentStream(func(data []byte, res pdfDict) {
		if !bytes.Contains(data, []byte("cs")) && !bytes.Contains(data, []byte("CS")) && !bytes.Contains(data, []byte("BI")) {
			return
		}
		ops, err := parseContentStream(data)
		if err != nil {
			return
		}
		for _, op := range ops {
			switch op.Operator {
			case "cs", "CS":
				s.use(at(op, 0), res, 0)
			case "BI":
				if space, ok := inlineImageSpace(op); ok {
					s.use(space, res, 0)
				}
			}
		}
	})
	return s
}

// use records the DeviceN or Separation space v is, or an Indexed space rests
// on. A name is looked up among the colour spaces of res.
func (s *spotSpaces) use(v pdfValue, res pdfDict, depth int) {
	if depth > maxColorSpaceDepth {
		return
	}
	objects := s.d.objects
	switch t := resolveRef(objects, v).(type) {
	case pdfName:
		if csd, ok := resolveRefToDict(objects, res["/ColorSpace"]); ok && csd[string(t)] != nil {
			s.use(csd[string(t)], nil, depth+1)
		}
	case pdfArray:
		if len(t) < 2 {
			return
		}
		switch operandName(t[0]) {
		case "/Indexed", "/I":
			s.use(t[1], res, depth+1)
		case "/Separation":
			if len(t) >= 4 && !s.seen[&t[0]] {
				s.seen[&t[0]] = true
				s.separations = append(s.separations, t)
			}
		case "/DeviceN":
			if len(t) < 4 || s.seen[&t[0]] {
				return
			}
			s.seen[&t[0]] = true
			s.deviceN = append(s.deviceN, t)
			colorants, _ := s.d.deviceNColorantDict(t)
			for _, k := range slices.Sorted(maps.Keys(colorants)) {
				if sep, ok := resolveRef(objects, colorants[k]).(pdfArray); ok && len(sep) > 0 && operandName(sep[0]) == "/Separation" {
					s.use(sep, nil, depth+1)
				}
			}
		}
	}
}

// deviceNColorantDict is the /Colorants dictionary of a DeviceN space and the
// attributes dictionary it is in; nil where the space has none.
func (d *Document) deviceNColorantDict(space pdfArray) (colorants, attrs pdfDict) {
	if len(space) < 5 {
		return nil, nil
	}
	attrs, _ = resolveRefToDict(d.objects, space[4])
	colorants, _ = resolveRefToDict(d.objects, attrs["/Colorants"])
	return colorants, attrs
}

// missingColorants are the colourant names of a DeviceN space with no entry:
// not None, not a process colourant of CMYK, not a key of /Colorants with a
// value, and not one of the /Components of the attributes' /Process
// dictionary. In the order of the space, each once.
func (d *Document) missingColorants(space pdfArray) []string {
	names, _ := resolveRefToArray(d.objects, space[1])
	colorants, attrs := d.deviceNColorantDict(space)
	have := map[string]bool{}
	for k, v := range colorants {
		if _, null := resolveRef(d.objects, v).(pdfNull); !null && v != nil {
			have[k] = true
		}
	}
	if process, ok := resolveRefToDict(d.objects, attrs["/Process"]); ok {
		components, _ := resolveRefToArray(d.objects, process["/Components"])
		for _, c := range components {
			if n, ok := resolveRef(d.objects, c).(pdfName); ok {
				have[string(n)] = true
			}
		}
	}
	var missing []string
	for _, e := range names {
		n, ok := resolveRef(d.objects, e).(pdfName)
		if !ok || n == "/None" || processColorants[string(n)] || have[string(n)] {
			continue
		}
		have[string(n)] = true
		missing = append(missing, string(n))
	}
	return missing
}

// signature is a value written out with its references followed, so that two
// objects with the same content have the same one whichever is direct. A
// stream is its dictionary and its decoded data; how it is compressed is left
// out, as §6.2.4.4 asks and veraPDF 1.31 does (1.30 compares the filters too,
// and fails two equal transforms of which one is compressed).
func (s *spotSpaces) signature(v pdfValue, depth int) string {
	if depth > 4*maxColorSpaceDepth {
		return "?"
	}
	if r, ok := v.(pdfRef); ok {
		if sig, ok := s.sigs[r.Num]; ok {
			return sig
		}
		s.sigs[r.Num] = "?" // while it is made: an object naming itself
		sig := s.signature(resolveRef(s.d.objects, v), depth+1)
		s.sigs[r.Num] = sig
		return sig
	}
	var b strings.Builder
	dict := func(x pdfDict) {
		b.WriteByte('<')
		for _, k := range slices.Sorted(maps.Keys(x)) {
			switch k {
			case "/Length", "/Filter", "/DecodeParms":
				continue
			}
			if _, null := x[k].(pdfNull); null {
				continue // an entry that is null is no entry
			}
			b.WriteString(k + " " + s.signature(x[k], depth+1) + ";")
		}
		b.WriteByte('>')
	}
	switch x := v.(type) {
	case pdfDict:
		dict(x)
	case pdfArray:
		b.WriteByte('[')
		for _, e := range x {
			b.WriteString(s.signature(e, depth+1) + ",")
		}
		b.WriteByte(']')
	case *pdfStream:
		dict(x.Dict)
		fmt.Fprintf(&b, "S%x", sha256.Sum256(decodedStreamData(x)))
	case pdfName:
		b.WriteString(string(x))
	case string:
		fmt.Fprintf(&b, "(%q)", x)
	default:
		fmt.Fprintf(&b, "%v", x) // a number: 1 and 1.0 alike
	}
	return b.String()
}

// separationSignature is what Separation spaces of one name have to share:
// the alternate space and the tint transform.
func (s *spotSpaces) separationSignature(sep pdfArray) string {
	return s.signature(sep[2], 0) + "\x00" + s.signature(sep[3], 0)
}

// inconsistent are the names that several Separation spaces in use have with
// different alternate spaces or tint transforms, sorted.
func (s *spotSpaces) inconsistent() []string {
	first, bad := map[string]string{}, map[string]bool{}
	for _, sep := range s.separations {
		name := operandName(resolveRef(s.d.objects, sep[1]))
		sig := s.separationSignature(sep)
		if prev, ok := first[name]; !ok {
			first[name] = sig
		} else if prev != sig {
			bad[name] = true
		}
	}
	return slices.Sorted(maps.Keys(bad))
}

// colorantList names up to three colourants, without the solidus, and says
// how many more there are.
func colorantList(names []string) string {
	shown := make([]string, 0, 3)
	for _, n := range names[:min(len(names), 3)] {
		shown = append(shown, strings.TrimPrefix(n, "/"))
	}
	list := strings.Join(shown, ", ")
	if more := len(names) - len(shown); more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return list
}

// pdfaCheckColorants reports a DeviceN space in use with a spot colourant
// that has no /Colorants entry, which a conversion adds where it can read the
// tint transform, and Separation spaces of one name that differ, which it
// cannot choose between.
func (d *Document) pdfaCheckColorants(format PDFAFormat, r *PDFAValidationReport) {
	if format.part() == 1 || !d.hasSpotSpaces() {
		return
	}
	s := d.spotSpacesInUse()
	missing := map[string]bool{}
	for _, space := range s.deviceN {
		for _, n := range d.missingColorants(space) {
			missing[n] = true
		}
	}
	if len(missing) > 0 {
		r.add("DEVICEN_COLORANT_MISSING", fmt.Sprintf("a DeviceN colour space has no /Colorants entry for the spot colourant %s; %s asks for one for each",
			colorantList(slices.Sorted(maps.Keys(missing))), format))
	}
	if bad := s.inconsistent(); len(bad) > 0 {
		r.add("SEPARATION_INCONSISTENT", fmt.Sprintf("the Separation colour spaces named %s differ in their alternate space or tint transform; %s asks spaces of one name to have the same",
			colorantList(bad), format))
	}
}

// fixDeviceNColorants gives the spot colourants of every DeviceN space in use
// the /Colorants entry PDF/A-2 and later ask for. The entry is a Separation
// space of the colourant's name: one the document already uses, so that
// spaces of one name stay the same, or else one made of the DeviceN space,
// with its alternate space and a tint transform that is the DeviceN one for
// that colourant alone, the others at none. Nothing drawn changes: a reader
// paints with the DeviceN space as before, and takes the entry for what the
// colourant looks like by itself. A space whose tint transform cannot be
// evaluated is left, and reported.
func (d *Document) fixDeviceNColorants() {
	if !d.hasSpotSpaces() {
		return
	}
	s := d.spotSpacesInUse()
	lacking := map[*pdfValue]bool{}
	for _, space := range s.deviceN {
		if len(d.missingColorants(space)) > 0 {
			lacking[&space[0]] = true
		}
	}
	if len(lacking) == 0 {
		return
	}
	// The Separation space to use for a name: of those in use, the one with
	// the least signature, so that the choice is the same every run.
	known, knownSig := map[string]pdfValue{}, map[string]string{}
	for _, sep := range s.separations {
		name := operandName(resolveRef(d.objects, sep[1]))
		if sig := s.separationSignature(sep); known[name] == nil || sig < knownSig[name] {
			known[name], knownSig[name] = sep, sig
		}
	}
	cv := &cmykConverter{d: d}
	d.replaceArrays(func(space pdfArray) (pdfArray, bool) {
		if len(space) == 0 || !lacking[&space[0]] {
			return space, false
		}
		names, _ := resolveRefToArray(d.objects, space[1])
		colorants, attrs := d.deviceNColorantDict(space)
		added := pdfDict{}
		for _, name := range d.missingColorants(space) {
			if known[name] == nil {
				sep, ok := d.separationOfDeviceN(cv, space, names, name)
				if !ok {
					continue
				}
				known[name] = pdfRef{Num: d.addObject(sep)}
			}
			added[name] = known[name]
		}
		if len(added) == 0 {
			return space, false
		}
		// The dictionaries are the space's own where it has them, so that
		// what else they hold stays; a space sharing them gains entries for
		// colourants it may not have, which does no harm.
		if attrs == nil {
			attrs = pdfDict{}
			out := append(slices.Clone(space[:4]), attrs)
			space = out
		}
		if colorants == nil {
			colorants = pdfDict{}
			attrs["/Colorants"] = colorants
		}
		maps.Copy(colorants, added)
		return space, true
	})
}

// separationOfDeviceN is the Separation space of one colourant of a DeviceN
// space: the space's alternate, and its tint transform with every other
// colourant at none. For a space of one colourant that is the transform
// itself; otherwise a sampled function of 256 values of 16 bits.
func (d *Document) separationOfDeviceN(cv *cmykConverter, space, names pdfArray, name string) (pdfArray, bool) {
	index := slices.IndexFunc(names, func(e pdfValue) bool { return operandName(resolveRef(d.objects, e)) == name })
	if index < 0 {
		return nil, false
	}
	sep := pdfArray{pdfName("/Separation"), pdfName(name), space[2], space[3]}
	if len(names) == 1 {
		return sep, true
	}
	const samples = 256
	domain := cv.functionDomain(space[3])
	if len(domain) != 2*len(names) || !cv.functionKnown(space[3], 0) {
		return nil, false
	}
	fn := parseFunction(d.objects, space[3])
	in := make([]float64, len(names))
	for i := range in {
		in[i] = min(max(0, domain[2*i]), domain[2*i+1]) // none of the colourant
	}
	lo, hi := domain[2*index], domain[2*index+1]
	outputs := len(fn.eval(in))
	if outputs == 0 || outputs > 32 || !(hi > lo) {
		return nil, false
	}
	// The range of the transform's results, which a sampled function has to
	// state: the transform's own where it states one, else 0 to 1.
	fnDict, _ := asDictStream(resolveRef(d.objects, space[3]))
	ranges := shFloats(d.objects, fnDict["/Range"])
	if len(ranges) != 2*outputs {
		ranges = make([]float64, 2*outputs)
		for i := range outputs {
			ranges[2*i+1] = 1
		}
	}
	rangeOut := make(pdfArray, len(ranges))
	for i, v := range ranges {
		if nonFinite(v) {
			return nil, false
		}
		rangeOut[i] = v
	}
	data := make([]byte, 0, samples*outputs*2)
	for n := range samples {
		in[index] = lo + float64(n)/(samples-1)*(hi-lo)
		out := fn.eval(in)
		if len(out) != outputs {
			return nil, false
		}
		for i, v := range out {
			rlo, rhi := ranges[2*i], ranges[2*i+1]
			unit := 0.0
			if rhi > rlo && !math.IsNaN(v) {
				unit = clamp01((v - rlo) / (rhi - rlo))
			}
			word := uint16(math.Round(unit * math.MaxUint16))
			data = append(data, byte(word>>8), byte(word))
		}
	}
	sep[3] = pdfRef{Num: d.addObject(&pdfStream{Dict: pdfDict{
		"/FunctionType":  0,
		"/Domain":        pdfArray{lo, hi},
		"/Range":         rangeOut,
		"/Size":          pdfArray{samples},
		"/BitsPerSample": 16,
	}, Data: data, Decoded: true})}
	return sep, true
}

// replaceArrays calls fn on every array in the objects and the catalog, a
// direct one nested in another value too, and puts what it returns in the
// array's place when it says so. The objects are gone through in the order of
// their numbers and a dictionary in that of its keys, and an array put in
// place is not gone into.
func (d *Document) replaceArrays(fn func(pdfArray) (pdfArray, bool)) {
	var walk func(v pdfValue) pdfValue
	walk = func(v pdfValue) pdfValue {
		switch x := v.(type) {
		case pdfDict:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				x[k] = walk(x[k])
			}
		case pdfArray:
			if nx, replaced := fn(x); replaced {
				return nx
			}
			for i, e := range x {
				x[i] = walk(e)
			}
		case *pdfStream:
			walk(x.Dict)
		}
		return v
	}
	for _, id := range slices.Sorted(maps.Keys(d.objects)) {
		obj := d.objects[id]
		obj.Value = walk(obj.Value)
	}
	if d.catalog != nil {
		walk(d.catalog)
	}
}
