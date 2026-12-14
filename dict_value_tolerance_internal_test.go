// SPDX-License-Identifier: MIT

package asposepdf

import (
	"bytes"
	"fmt"
	"math"
	"testing"
)

// valueOf reads one value from src.
func valueOf(t *testing.T, src string) pdfValue {
	t.Helper()
	v, err := parseValue(newLexer([]byte(src)))
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return v
}

// numbersOf reads src as an array of numbers.
func numbersOf(t *testing.T, src string) []float64 {
	t.Helper()
	arr, ok := valueOf(t, src).(pdfArray)
	if !ok {
		t.Fatalf("%s is not read as an array", src)
	}
	out := make([]float64, len(arr))
	for i, v := range arr {
		switch n := v.(type) {
		case int:
			out[i] = float64(n)
		case float64:
			out[i] = n
		default:
			t.Fatalf("%s: element %d is read as %T (%v), not a number", src, i, v, v)
		}
	}
	return out
}

func sameNumbers(t *testing.T, src string, want ...float64) {
	t.Helper()
	got := numbersOf(t, src)
	if len(got) != len(want) {
		t.Fatalf("%s reads %v, it says %v", src, got, want)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-12 {
			t.Errorf("%s: number %d reads %v, it says %v", src, i, got[i], want[i])
		}
	}
}

// A producer formatting numbers by the system's locale writes the decimal
// point as a comma. One such number failed the object it was in, and the page
// whose boxes were written so was not in the document at all.
func TestNumberWrittenWithADecimalComma(t *testing.T) {
	sameNumbers(t, "[0 0 595,276 841,89]", 0, 0, 595.276, 841.89)
	sameNumbers(t, "[0,25389 0 0 1,1498 0 0]", 0.25389, 0, 0, 1.1498, 0, 0)
	sameNumbers(t, "[-0,5 +0,5 7]", -0.5, 0.5, 7)
}

// Only a comma between the digits of an otherwise whole number is a decimal
// point.
func TestCommaThatIsNoDecimalPoint(t *testing.T) {
	for _, src := range []string{"1,2,3", "5,", "1,5.2", "1.5,2", "1,a", "-,5", "1,+5", "1,-5"} {
		arr, ok := valueOf(t, "[7 "+src+" 8]").(pdfArray)
		if !ok || len(arr) != 3 {
			t.Fatalf("%s: the array reads %v", src, arr)
		}
		if _, null := arr[1].(pdfNull); !null {
			t.Errorf("%s reads %v (%T), not null", src, arr[1], arr[1])
		}
		if arr[0] != 7 || arr[2] != 8 {
			t.Errorf("%s: the numbers around it read %v and %v", src, arr[0], arr[2])
		}
	}
}

// The token is not always one the lexer calls a number.
func TestMisspeltNumberOfAnyBytes(t *testing.T) {
	for _, raw := range []string{",5", "", ",", "5,", "-", "a"} {
		if v, null := misspeltNumber([]byte(raw), newLexer(nil)).(pdfNull); !null {
			t.Errorf("%q reads %v, not null", raw, v)
		}
	}
}

// A minus sign inside a number is passed over, as Acrobat and pdf.js do: a
// producer wrote a small negative coordinate as "0.00-25614825".
func TestNumberWithAMinusSignInside(t *testing.T) {
	sameNumbers(t, "[0.00-25614825 -15.198715 -26.825203 -15.198909]", 0.0025614825, -15.198715, -26.825203, -15.198909)
	sameNumbers(t, "[16.156944 0.000-56760124]", 16.156944, 0.00056760124)
	sameNumbers(t, "[-15.198-715 --5 12-3]", -15.198715, -5, 123)
	if v := valueOf(t, "12-3 "); v != 123 {
		t.Errorf("a whole number with a minus sign inside reads %v (%T), not the integer 123", v, v)
	}
}

// A minus sign inside a whole number does not hide the reference it begins.
func TestReferenceWithAMinusSignInside(t *testing.T) {
	if v := valueOf(t, "1-2 0 R "); v != (pdfRef{Num: 12}) {
		t.Errorf("reads %v (%T), not a reference to object 12", v, v)
	}
}

// Any other number that cannot be read is null, and the rest of the object is
// kept. "/Length 1<A0>000 0 R", a no-break space as thousands separator in the
// number of the object holding the length, failed 180 streams of one file.
func TestNumberThatCannotBeReadIsNull(t *testing.T) {
	for _, bad := range []string{"1\xa0000", "-", "+", ".", "1..2", "1.2.3", "+-", "1+2", "4abc", "0x10", "1.5e999"} {
		t.Run(bad, func(t *testing.T) {
			d, ok := valueOf(t, "<< /A "+bad+" /B 2 >>").(pdfDict)
			if !ok {
				t.Fatal("not read as a dictionary")
			}
			if v, null := d["/A"].(pdfNull); !null {
				t.Errorf("/A reads %v (%T), not null", v, d["/A"])
			}
			if d["/B"] != 2 || len(d) != 2 {
				t.Errorf("the dictionary reads %v", d)
			}
		})
	}
	d, _ := valueOf(t, "<< /A 1\xa0000 0 R /B 2 >>").(pdfDict)
	if _, null := d["/A"].(pdfNull); !null || d["/B"] != 2 || len(d) != 2 {
		t.Errorf("with the rest of a reference after it, the dictionary reads %v", d)
	}
}

// A key not a name is skipped with its value; a number that cannot be read
// is such a value.
func TestUnreadableNumberAfterAKeyThatIsNotAName(t *testing.T) {
	d, _ := valueOf(t, "<< /A 1 (stray) 1..2 /B 2 >>").(pdfDict)
	if d["/A"] != 1 || d["/B"] != 2 || len(d) != 2 {
		t.Errorf("the dictionary reads %v", d)
	}
	d, _ = valueOf(t, "<< /A 1 4..4 /B 2 >>").(pdfDict)
	if d["/A"] != 1 || d["/B"] != 2 || len(d) != 2 {
		t.Errorf("with the number as the key, the dictionary reads %v", d)
	}
}

// The stream of such a dictionary is found by its endstream, as with any
// length that cannot be used.
func TestStreamWithALengthThatCannotBeRead(t *testing.T) {
	for _, length := range []string{"1\xa0000 0 R", "1..2", "-"} {
		t.Run(length, func(t *testing.T) {
			f := newTableFile()
			f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
			f.obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
			f.obj(3, fmt.Sprintf(tablePage, "4 0 R"))
			f.obj(4, "<< /Length "+length+" >>\nstream\nBT /F1 12 Tf 20 100 Td (Sampled) Tj ET\nendstream")
			f.obj(9, tableFont)
			_, texts := openTexts(t, f.table(10, nil))
			pagesRead(t, texts, "Sampled")
		})
	}
}

// 32041.pdf of the corpus in small: every box of its first page is written
// with decimal commas. The page was left out, and the document had one page.
func TestPageWithBoxesWrittenWithDecimalCommas(t *testing.T) {
	f := newTableFile()
	f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	f.obj(2, "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>")
	f.obj(3, "<< /Type /Page /Contents 4 0 R /ArtBox [0 0 595,276 841,89] /Resources << /Font << /F1 9 0 R >> >>"+
		" /Parent 2 0 R /MediaBox [0 0 595,276 841,89] /CropBox [0 0 595,276 841,89] >>")
	f.text(4, "Commas")
	f.obj(5, fmt.Sprintf(tablePage, "6 0 R"))
	f.text(6, "Points")
	f.obj(9, tableFont)
	d, texts := openTexts(t, f.table(10, nil))
	pagesRead(t, texts, "Commas", "Points")
	size, err := d.Pages()[0].Size()
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(size.Width-595.276) > 1e-9 || math.Abs(size.Height-841.89) > 1e-9 {
		t.Errorf("the page is %v by %v, its boxes say 595.276 by 841.89", size.Width, size.Height)
	}
}

// A key with nothing after it but the end of the dictionary has no value, and
// the dictionary ends there: ">>" read as the value failed the object. The
// information dictionary of 33922.pdf ends "/Title /Subject /Keywords >>".
func TestKeyWithNoValueEndsTheDictionary(t *testing.T) {
	d, _ := valueOf(t, "<< /Producer (Haru) /Title /Subject /Keywords >>").(pdfDict)
	if d["/Producer"] != "Haru" || d["/Title"] != pdfName("/Subject") || len(d) != 2 {
		t.Errorf("the dictionary reads %v", d)
	}
	// It ends the dictionary it is in and no other.
	d, _ = valueOf(t, "<< /A << /B 1 /K >> /C 3 >>").(pdfDict)
	inner, _ := d["/A"].(pdfDict)
	if inner["/B"] != 1 || len(inner) != 1 || d["/C"] != 3 || len(d) != 2 {
		t.Errorf("nested, the dictionary reads %v", d)
	}
	// What follows the dictionary is read from its end.
	arr, _ := valueOf(t, "[<< /K >> 7]").(pdfArray)
	if len(arr) != 2 || arr[1] != 7 {
		t.Errorf("in an array, it reads %v", arr)
	}
}

func TestInformationDictionaryEndingInAKeyWithNoValue(t *testing.T) {
	f := newTableFile()
	f.obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	f.obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	f.obj(3, fmt.Sprintf(tablePage, "4 0 R"))
	f.text(4, "Scanned")
	f.obj(5, "<<\n/Producer (Haru Free PDF Library 2.0.8)\n/Author \n/Creator (Scanner)\n/Title \n/Subject \n/Keywords \n>>")
	f.obj(9, tableFont)
	data := bytes.Replace(f.table(10, nil), []byte("/Root 1 0 R >>"), []byte("/Root 1 0 R /Info 5 0 R >>"), 1)
	d, texts := openTexts(t, data)
	pagesRead(t, texts, "Scanned")
	info, err := d.Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.Producer != "Haru Free PDF Library 2.0.8" {
		t.Errorf("the producer reads %q", info.Producer)
	}
	// The name after a key with no value is the next key, not a text.
	if info.Author != "" || info.Title != "" || info.Subject != "" || info.Keywords != "" {
		t.Errorf("author %q, title %q, subject %q, keywords %q: the file gives none of them",
			info.Author, info.Title, info.Subject, info.Keywords)
	}
}
