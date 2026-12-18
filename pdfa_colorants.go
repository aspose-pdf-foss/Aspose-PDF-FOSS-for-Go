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
		// A space of more colourants than PDF/A-2 allows cannot conform.
		if names, _ := resolveRefToArray(d.objects, space[1]); len(names) > pdfaMaxDeviceN {
			continue
		}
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
	f := &colorantFixer{d: d, cv: &cmykConverter{d: d}, parsed: map[int]pdfFunc{}, costs: map[pdfFunc]int{}, work: fixColorantsWork}
	d.replaceArrays(func(space pdfArray) (pdfArray, bool) {
		if len(space) == 0 || !lacking[&space[0]] {
			return space, false
		}
		colorants, attrs := d.deviceNColorantDict(space)
		added := pdfDict{}
		var tint *tintSampler
		for _, name := range d.missingColorants(space) {
			if known[name] == nil {
				if tint == nil {
					tint = f.sampler(space)
				}
				sep, ok := tint.separation(name)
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

// fixColorantsWork bounds the steps of the tint transforms a conversion
// evaluates to fill in /Colorants: some hundreds of spaces of ordinary
// transforms. What is past it is left, and reported.
const fixColorantsWork = 1 << 26

// tintSamples is the number of values of a colourant's tint a made Separation
// space's sampled function has.
const tintSamples = 256

// colorantFixer is what fixDeviceNColorants keeps from one DeviceN space to
// the next: the transforms parsed, by object, and what is left of the work.
type colorantFixer struct {
	d      *Document
	cv     *cmykConverter
	parsed map[int]pdfFunc
	costs  map[pdfFunc]int
	work   int
}

// tintSampler makes the Separation spaces of the colourants of one DeviceN
// space, its colourants indexed and its tint transform parsed once.
type tintSampler struct {
	f      *colorantFixer
	space  pdfArray
	index  map[string]int
	single bool    // a space of one colourant: the transform serves as it is
	fn     pdfFunc // nil where the transform cannot be sampled
	domain []float64
	ranges []float64 // of the transform's results, two numbers each
	none   []float64 // the inputs with every colourant at none
	cost   int       // of one evaluation, sampling a colourant takes tintSamples+1
}

func (f *colorantFixer) sampler(space pdfArray) *tintSampler {
	d := f.d
	names, _ := resolveRefToArray(d.objects, space[1])
	t := &tintSampler{f: f, space: space, index: map[string]int{}, single: len(names) == 1}
	for i, e := range names {
		if name := operandName(resolveRef(d.objects, e)); name != "" {
			if _, ok := t.index[name]; !ok {
				t.index[name] = i
			}
		}
	}
	if t.single {
		return t
	}
	domain := f.cv.functionDomain(space[3])
	if len(domain) != 2*len(names) || !f.cv.functionKnown(space[3], 0) {
		return t
	}
	fn := f.function(space[3])
	t.cost = f.cost(fn)
	if !f.spend(1, t.cost) {
		return t
	}
	t.none = make([]float64, len(names))
	for i := range t.none {
		t.none[i] = min(max(0, domain[2*i]), domain[2*i+1])
	}
	outputs := len(fn.eval(t.none))
	if outputs == 0 || outputs > 32 {
		return t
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
	if slices.ContainsFunc(ranges, nonFinite) {
		return t
	}
	t.fn, t.domain, t.ranges = fn, domain, ranges
	return t
}

// function is the tint transform v, parsed once where it is an object.
func (f *colorantFixer) function(v pdfValue) pdfFunc {
	ref, ok := v.(pdfRef)
	if !ok {
		return parseFunction(f.d.objects, v)
	}
	if fn, ok := f.parsed[ref.Num]; ok {
		return fn
	}
	fn := parseFunction(f.d.objects, v)
	f.parsed[ref.Num] = fn
	return fn
}

// spend takes the steps of evals evaluations of a cost each from the work
// left, and reports whether there were as many.
func (f *colorantFixer) spend(evals, cost int) bool {
	if evals > f.work/max(cost, 1) {
		f.work = 0
		return false
	}
	f.work -= evals * cost
	return true
}

// cost is about the steps one evaluation of fn takes, at most past the work
// there is. A stitching function evaluates one of its functions, a sampled
// one weighs 2^m corners.
func (f *colorantFixer) cost(fn pdfFunc) int {
	if c, ok := f.costs[fn]; ok {
		return c
	}
	f.costs[fn] = 1 // while it is weighed
	c := 1
	switch t := fn.(type) {
	case *fnPostScript:
		c = max(t.items, 1)
	case *fnStitching:
		for _, sub := range t.funcs {
			c = max(c, f.cost(sub)+1)
		}
	case *fnArray:
		for _, sub := range t.fns {
			c = min(c+f.cost(sub), fixColorantsWork+1)
		}
	case *fnSampled:
		c = (1 << len(t.size)) * min(max(t.nout, 1), fixColorantsWork>>maxSampledInputs)
	}
	c = min(c, fixColorantsWork+1)
	f.costs[fn] = c
	return c
}

// separation is the Separation space of one colourant of the DeviceN space:
// the space's alternate, and its tint transform with every other colourant at
// none. For a space of one colourant that is the transform itself; otherwise
// a sampled function of 256 values of 16 bits.
func (t *tintSampler) separation(name string) (pdfArray, bool) {
	index, ok := t.index[name]
	if !ok {
		return nil, false
	}
	space := t.space
	sep := pdfArray{pdfName("/Separation"), pdfName(name), space[2], space[3]}
	if t.single {
		return sep, true
	}
	if t.fn == nil {
		return nil, false
	}
	lo, hi := t.domain[2*index], t.domain[2*index+1]
	if !(hi > lo) || !t.f.spend(tintSamples, t.cost) {
		return nil, false
	}
	fn, ranges := t.fn, t.ranges
	outputs := len(ranges) / 2
	in := slices.Clone(t.none)
	data := make([]byte, 0, tintSamples*outputs*2)
	for n := range tintSamples {
		in[index] = lo + float64(n)/(tintSamples-1)*(hi-lo)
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
	rangeOut := make(pdfArray, len(ranges))
	for i, v := range ranges {
		rangeOut[i] = v
	}
	sep[3] = pdfRef{Num: t.f.d.addObject(&pdfStream{Dict: pdfDict{
		"/FunctionType":  0,
		"/Domain":        pdfArray{lo, hi},
		"/Range":         rangeOut,
		"/Size":          pdfArray{tintSamples},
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
