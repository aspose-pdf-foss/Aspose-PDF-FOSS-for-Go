// SPDX-License-Identifier: MIT

// content_sweep runs operations that should not change what a page says or shows
// over a folder of PDFs, and compares the text and the pixels before and after.
// Validators judge conformance, not preservation: a document can conform with its
// text gone, so this is what finds that. Run it before a release, and after any
// change to a conversion:
//
//	go run ./_examples/content_sweep -corpus path/to/pdfs -every 3
//	go run ./_examples/content_sweep -corpus path/to/pdfs -ops flatten,pdfa2b
//
// "pixels" lines list the pages that differ most: look at them, since a substitute
// font's letterforms differ too. "text" lines list words that went missing; a space
// more or less between words is not counted. pdfa1b rasterizes pages with real
// transparency by design, so thin lines there look paler (see RasterizedPages).
//
// Every document runs in a process of its own (the program runs itself with -one):
// one that hangs is killed at -timeout, one whose heap passes -memlimit is stopped,
// and neither takes the sweep down or leaves memory behind. -jobs documents run at
// once. A document whose process crashes or is stopped is listed under "failed";
// -v logs each document as it starts.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	asposepdf "github.com/aspose-pdf-foss/aspose-pdf-foss-for-go"
)

// pagesCompared caps the work per document; damage shows on the first pages.
const pagesCompared = 4

// darkChange is how far a pixel's brightness must move, out of 255, to count: it
// leaves antialiasing out and keeps glyphs that went missing or moved.
const darkChange = 90

type operation func(d *asposepdf.Document) error

var operations = map[string]operation{
	"resave": func(*asposepdf.Document) error { return nil },
	"optimize": func(d *asposepdf.Document) error {
		_, err := d.Optimize(asposepdf.DefaultOptimizationOptions())
		return err
	},
	"pdfa1b": func(d *asposepdf.Document) error {
		_, err := d.ConvertToPDFA(asposepdf.PDFA1B)
		return err
	},
	"pdfa4": func(d *asposepdf.Document) error {
		_, err := d.ConvertToPDFA(asposepdf.PDFA4)
		return err
	},
	"pdf20": func(d *asposepdf.Document) error { return d.ConvertToPDF20() },
	"pdfa2b": func(d *asposepdf.Document) error {
		_, err := d.ConvertToPDFA(asposepdf.PDFA2B)
		return err
	},
	"pdfua": func(d *asposepdf.Document) error {
		_, err := d.ConvertToPDFUA()
		return err
	},
	"autotag": func(d *asposepdf.Document) error {
		_, err := d.AutoTag(asposepdf.DefaultAutoTaggingSettings())
		return err
	},
	"flatten": func(d *asposepdf.Document) error { return d.Flatten() },
}

type result struct {
	file   string
	page   int
	diff   float64 // the worst page's share of pixels that changed
	lost   int     // words missing afterwards
	sample string
	failed string // why the document's process did not finish
}

// childResult is what a document's process prints on stdout.
type childResult struct {
	Skip   bool    `json:"skip,omitempty"`
	Page   int     `json:"page,omitempty"`
	Diff   float64 `json:"diff,omitempty"`
	Lost   int     `json:"lost,omitempty"`
	Sample string  `json:"sample,omitempty"`
}

func main() {
	corpus := flag.String("corpus", "", "folder of PDFs, walked recursively (required)")
	ops := flag.String("ops", "resave,optimize,pdfa1b,pdfa2b,pdfa4,pdf20,pdfua,autotag,flatten", "operations to compare")
	every := flag.Int("every", 1, "take every Nth file")
	maxSize := flag.Int64("maxsize", 8<<20, "skip larger files, in bytes")
	timeout := flag.Duration("timeout", 45*time.Second, "kill a document's process after this long")
	jobs := flag.Int("jobs", 2, "documents processed at once, one process each")
	memLimit := flag.Int64("memlimit", 4096, "stop a document's process when its heap passes this many MiB")
	verbose := flag.Bool("v", false, "log each document as it starts")
	one := flag.String("one", "", "internal: compare this document alone and print the result")
	opName := flag.String("op", "", "internal: the operation for -one")
	flag.Parse()
	if *one != "" {
		runChild(*one, *opName, *memLimit)
		return
	}
	if *corpus == "" {
		flag.Usage()
		os.Exit(2)
	}
	var files []string
	err := filepath.WalkDir(*corpus, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() && strings.EqualFold(filepath.Ext(p), ".pdf") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
	var picked []string
	for i, f := range files {
		if i%*every != 0 {
			continue
		}
		if st, err := os.Stat(f); err != nil || st.Size() > *maxSize {
			continue
		}
		picked = append(picked, f)
	}
	self, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	for _, name := range strings.Split(*ops, ",") {
		if _, ok := operations[name]; !ok {
			log.Fatalf("unknown operation %q", name)
		}
		s := sweeper{self: self, op: name, timeout: *timeout, memLimit: *memLimit, verbose: *verbose}
		report(name, s.run(picked, max(1, *jobs)))
	}
}

type sweeper struct {
	self     string
	op       string
	timeout  time.Duration
	memLimit int64
	verbose  bool
}

// run compares the files, jobs at a time, and returns the results in the files'
// order.
func (s sweeper) run(files []string, jobs int) []result {
	out := make([]*result, len(files))
	next := make(chan int)
	var wg sync.WaitGroup
	for range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				out[i] = s.one(files[i])
			}
		}()
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	var all []result
	for _, r := range out {
		if r != nil {
			all = append(all, *r)
		}
	}
	return all
}

// one compares path in a process of its own; nil when the document does not apply.
func (s sweeper) one(path string) *result {
	if s.verbose {
		log.Printf("start %s: %s", s.op, path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.self, "-one", path, "-op", s.op, "-memlimit", fmt.Sprint(s.memLimit))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	base := filepath.Base(path)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &result{file: base, failed: "timeout after " + s.timeout.String()}
	case err != nil:
		return &result{file: base, failed: childFailure(err, stderr.String())}
	}
	var c childResult
	if err := json.Unmarshal(stdout.Bytes(), &c); err != nil {
		return &result{file: base, failed: "unreadable result: " + strings.TrimSpace(stdout.String())}
	}
	if c.Skip {
		return nil
	}
	return &result{file: base, page: c.Page, diff: c.Diff, lost: c.Lost, sample: c.Sample}
}

// childFailure names why a document's process failed: its memory line, the first
// line of a panic or runtime error, else the exit status.
func childFailure(err error, stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		for _, prefix := range []string{"memory:", "panic:", "fatal error:", "runtime:"} {
			if strings.HasPrefix(line, prefix) {
				return line
			}
		}
	}
	return err.Error()
}

// runChild compares one document and prints a childResult. Once the heap passes
// memLimit MiB it exits with a "memory:" line instead of taking the machine down.
func runChild(path, opName string, memLimit int64) {
	op, ok := operations[opName]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown operation %q\n", opName)
		os.Exit(2)
	}
	limit := uint64(memLimit) << 20
	debug.SetMemoryLimit(int64(limit))
	go func() {
		var ms runtime.MemStats
		for range time.Tick(200 * time.Millisecond) {
			runtime.ReadMemStats(&ms)
			if ms.HeapAlloc > limit {
				fmt.Fprintf(os.Stderr, "memory: heap %d MiB past the %d MiB limit\n", ms.HeapAlloc>>20, memLimit)
				os.Exit(3)
			}
		}
	}()
	c := childResult{Skip: true}
	if r := compareOne(path, op); r != nil {
		c = childResult{Page: r.page, Diff: r.diff, Lost: r.lost, Sample: r.sample}
	}
	if err := json.NewEncoder(os.Stdout).Encode(c); err != nil {
		os.Exit(1)
	}
}

// compareOne returns nil when the document does not apply: it does not open, or the
// operation refuses it (AutoTag on a tagged file). A panic crashes the document's
// process, which the sweep reports.
func compareOne(path string, op operation) *result {
	d, err := asposepdf.Open(path)
	if err != nil {
		return nil
	}
	n := min(d.PageCount(), pagesCompared)
	text := make([]string, n)
	img := make([]image.Image, n)
	for i := range n {
		p, err := d.Page(i + 1)
		if err != nil {
			return nil
		}
		text[i], _ = p.ExtractText()
		img[i], _ = p.RenderImage(asposepdf.RenderOptions{DPI: 50})
	}
	if err := op(d); err != nil {
		return nil
	}
	r := &result{file: filepath.Base(path)}
	var buf bytes.Buffer
	if _, err := d.WriteTo(&buf); err != nil {
		r.lost, r.sample = 1, "cannot save: "+err.Error()
		return r
	}
	re, err := asposepdf.OpenStream(bytes.NewReader(buf.Bytes()))
	if err != nil {
		r.lost, r.sample = 1, "cannot reopen: "+err.Error()
		return r
	}
	if re.PageCount() < n {
		r.lost, r.sample = 1, fmt.Sprintf("only %d pages left", re.PageCount())
		return r
	}
	for i := range n {
		p, err := re.Page(i + 1)
		if err != nil {
			continue
		}
		after, _ := p.ExtractText()
		countLost(r, text[i], after)
		if rendered, _ := p.RenderImage(asposepdf.RenderOptions{DPI: 50}); rendered != nil && img[i] != nil {
			if d := pixelChange(img[i], rendered); d > r.diff {
				r.diff, r.page = d, i+1
			}
		}
	}
	return r
}

func countLost(r *result, before, after string) {
	squeeze := func(s string) string { return strings.Join(strings.Fields(s), "") }
	squeezedBefore, squeezedAfter := squeeze(before), squeeze(after)
	if squeezedBefore == squeezedAfter {
		return // only the spacing moved
	}
	have := map[string]int{}
	for _, w := range strings.Fields(after) {
		have[w]++
	}
	for _, w := range strings.Fields(before) {
		if have[w] > 0 {
			have[w]--
			continue
		}
		// Text that now overlaps it can join a word to its neighbour on extraction
		// ("CN=SafeScryptAdobe®"), as when Flatten bakes a signature drawn over a
		// paragraph. Every occurrence still being there is not a loss.
		if strings.Count(squeezedAfter, w) >= strings.Count(squeezedBefore, w) {
			continue
		}
		r.lost++
		if r.sample == "" {
			r.sample = w
		}
	}
}

func pixelChange(a, b image.Image) float64 {
	bounds := a.Bounds()
	if bounds != b.Bounds() {
		return 1
	}
	changed := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			if d := int(ar+ag+ab)/3>>8 - int(br+bg+bb)/3>>8; d > darkChange || d < -darkChange {
				changed++
			}
		}
	}
	return float64(changed) / float64(bounds.Dx()*bounds.Dy())
}

func report(name string, all []result) {
	fmt.Printf("=== %s: %d documents\n", name, len(all))
	sort.Slice(all, func(i, j int) bool { return all[i].file < all[j].file })
	for _, r := range all {
		if r.failed != "" {
			fmt.Printf("  failed %-36s %s\n", r.file, r.failed)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].diff > all[j].diff })
	for _, r := range all[:min(10, len(all))] {
		if r.diff > 0.001 {
			fmt.Printf("  pixels %-36s page %d changed %.1f%%\n", r.file, r.page, r.diff*100)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].lost > all[j].lost })
	for _, r := range all[:min(10, len(all))] {
		if r.lost > 0 {
			fmt.Printf("  text   %-36s %d missing, such as %q\n", r.file, r.lost, r.sample)
		}
	}
}
