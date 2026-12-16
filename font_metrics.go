// SPDX-License-Identifier: MIT

package asposepdf

import (
	"math"
	"strings"
)

// Standard 14 font width tables.
// Values are in 1/1000 em units, indexed by WinAnsiEncoding character code.
// Data sourced from Adobe AFM (Adobe Font Metrics) files.

// helveticaWidths contains glyph widths for Helvetica indexed by WinAnsiEncoding.
var helveticaWidths = [256]float64{
	// 0-31: control characters
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47: space ! " # $ % & ' ( ) * + , - . /
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	// 48-63: 0-9 : ; < = > ?
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	// 64-79: @ A-O
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	// 80-95: P-Z [ \ ] ^ _
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	// 96-111: ` a-o
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	// 112-127: p-z { | } ~ DEL
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584, 0,
	// 128-143: Euro . quotesinglbase florin quotedblbase ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE . Zcaron .
	556, 0, 222, 556, 333, 1000, 556, 556, 333, 1000, 667, 333, 1000, 0, 611, 0,
	// 144-159: . quoteleft quoteright quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe . zcaron Ydieresis
	0, 222, 222, 333, 333, 350, 556, 1000, 333, 1000, 500, 333, 944, 0, 500, 667,
	// 160-175: nbspace exclamdown cent sterling currency yen brokenbar section dieresis copyright ordfeminine guillemotleft logicalnot softhyphen registered macron
	278, 333, 556, 556, 556, 556, 260, 556, 333, 737, 370, 556, 584, 333, 737, 333,
	// 176-191: degree plusminus twosuperior threesuperior acute mu paragraph periodcentered cedilla onesuperior ordmasculine guillemotright onequarter onehalf threequarters questiondown
	400, 584, 333, 333, 333, 556, 537, 278, 333, 333, 365, 556, 834, 834, 834, 611,
	// 192-207: Agrave Aacute Acircumflex Atilde Adieresis Aring AE Ccedilla Egrave Eacute Ecircumflex Edieresis Igrave Iacute Icircumflex Idieresis
	667, 667, 667, 667, 667, 667, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
	// 208-223: Eth Ntilde Ograve Oacute Ocircumflex Otilde Odieresis multiply Oslash Ugrave Uacute Ucircumflex Udieresis Yacute Thorn germandbls
	722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
	// 224-239: agrave aacute acircumflex atilde adieresis aring ae ccedilla egrave eacute ecircumflex edieresis igrave iacute icircumflex idieresis
	556, 556, 556, 556, 556, 556, 889, 500, 556, 556, 556, 556, 278, 278, 278, 278,
	// 240-255: eth ntilde ograve oacute ocircumflex otilde odieresis divide oslash ugrave uacute ucircumflex udieresis yacute thorn ydieresis
	556, 556, 556, 556, 556, 556, 556, 584, 611, 556, 556, 556, 556, 500, 556, 500,
}

// helveticaBoldWidths contains glyph widths for Helvetica-Bold indexed by WinAnsiEncoding.
var helveticaBoldWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	// 48-63
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	// 64-79
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	// 80-95
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	// 96-111
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	// 112-127
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584, 0,
	// 128-143: Euro . quotesinglbase florin quotedblbase ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE . Zcaron .
	556, 0, 278, 556, 500, 1000, 556, 556, 333, 1000, 667, 333, 1000, 0, 611, 0,
	// 144-159: . quoteleft quoteright quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe . zcaron Ydieresis
	0, 278, 278, 500, 500, 350, 556, 1000, 333, 1000, 556, 333, 944, 0, 500, 667,
	// 160-175
	278, 333, 556, 556, 556, 556, 280, 556, 333, 737, 370, 556, 584, 333, 737, 333,
	// 176-191
	400, 584, 333, 333, 333, 611, 556, 278, 333, 333, 365, 556, 834, 834, 834, 611,
	// 192-207
	722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
	// 208-223
	722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
	// 224-239
	556, 556, 556, 556, 556, 556, 889, 556, 556, 556, 556, 556, 278, 278, 278, 278,
	// 240-255
	611, 611, 611, 611, 611, 611, 611, 584, 611, 611, 611, 611, 611, 556, 611, 556,
}

// helveticaObliqueWidths has identical widths to Helvetica.
var helveticaObliqueWidths = helveticaWidths

// helveticaBoldObliqueWidths has identical widths to Helvetica-Bold.
var helveticaBoldObliqueWidths = helveticaBoldWidths

// timesRomanWidths contains glyph widths for Times-Roman indexed by WinAnsiEncoding.
var timesRomanWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47
	250, 333, 408, 500, 500, 833, 778, 180, 333, 333, 500, 564, 250, 333, 250, 278,
	// 48-63
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 278, 278, 564, 564, 564, 444,
	// 64-79
	921, 722, 667, 667, 722, 611, 556, 722, 722, 333, 389, 722, 611, 889, 722, 722,
	// 80-95
	556, 722, 667, 556, 611, 722, 722, 944, 722, 722, 611, 333, 278, 333, 469, 500,
	// 96-111
	333, 444, 500, 444, 500, 444, 333, 500, 500, 278, 278, 500, 278, 778, 500, 500,
	// 112-127
	500, 500, 333, 389, 278, 500, 500, 722, 500, 500, 444, 480, 200, 480, 541, 0,
	// 128-143: Euro . quotesinglbase florin quotedblbase ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE . Zcaron .
	500, 0, 333, 500, 444, 1000, 500, 500, 333, 1000, 556, 333, 889, 0, 611, 0,
	// 144-159: . quoteleft quoteright quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe . zcaron Ydieresis
	0, 333, 333, 444, 444, 350, 500, 1000, 333, 980, 389, 333, 722, 0, 444, 722,
	// 160-175
	250, 333, 500, 500, 500, 500, 200, 500, 333, 760, 276, 500, 564, 333, 760, 333,
	// 176-191
	400, 564, 300, 300, 333, 500, 453, 250, 333, 300, 310, 500, 750, 750, 750, 444,
	// 192-207
	722, 722, 722, 722, 722, 722, 889, 667, 611, 611, 611, 611, 333, 333, 333, 333,
	// 208-223
	722, 722, 722, 722, 722, 722, 722, 564, 722, 722, 722, 722, 722, 722, 556, 500,
	// 224-239
	444, 444, 444, 444, 444, 444, 667, 444, 444, 444, 444, 444, 278, 278, 278, 278,
	// 240-255
	500, 500, 500, 500, 500, 500, 500, 564, 500, 500, 500, 500, 500, 500, 500, 500,
}

// timesBoldWidths contains glyph widths for Times-Bold indexed by WinAnsiEncoding.
var timesBoldWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47
	250, 333, 555, 500, 500, 1000, 833, 278, 333, 333, 500, 570, 250, 333, 250, 278,
	// 48-63
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500,
	// 64-79
	930, 722, 667, 722, 722, 667, 611, 778, 778, 389, 500, 778, 667, 944, 722, 778,
	// 80-95
	611, 778, 722, 556, 667, 722, 722, 1000, 722, 722, 667, 333, 278, 333, 581, 500,
	// 96-111
	333, 500, 556, 444, 556, 444, 333, 500, 556, 278, 333, 556, 278, 833, 556, 500,
	// 112-127
	556, 556, 444, 389, 333, 556, 500, 722, 500, 500, 444, 394, 220, 394, 520, 0,
	// 128-143: Euro . quotesinglbase florin quotedblbase ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE . Zcaron .
	500, 0, 333, 500, 500, 1000, 500, 500, 333, 1000, 556, 333, 1000, 0, 667, 0,
	// 144-159: . quoteleft quoteright quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe . zcaron Ydieresis
	0, 333, 333, 500, 500, 350, 500, 1000, 333, 1000, 389, 333, 722, 0, 444, 722,
	// 160-175
	250, 333, 500, 500, 500, 500, 220, 500, 333, 747, 300, 500, 570, 333, 747, 333,
	// 176-191
	400, 570, 300, 300, 333, 556, 540, 250, 333, 300, 330, 500, 750, 750, 750, 500,
	// 192-207
	722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 389, 389, 389, 389,
	// 208-223
	722, 722, 778, 778, 778, 778, 778, 570, 778, 722, 722, 722, 722, 722, 611, 556,
	// 224-239
	500, 500, 500, 500, 500, 500, 722, 444, 444, 444, 444, 444, 278, 278, 278, 278,
	// 240-255
	500, 556, 500, 500, 500, 500, 500, 570, 500, 556, 556, 556, 556, 500, 556, 500,
}

// timesItalicWidths contains glyph widths for Times-Italic indexed by WinAnsiEncoding.
var timesItalicWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47
	250, 333, 420, 500, 500, 833, 778, 214, 333, 333, 500, 675, 250, 333, 250, 278,
	// 48-63
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 675, 675, 675, 500,
	// 64-79
	920, 611, 611, 667, 722, 611, 611, 722, 722, 333, 444, 667, 556, 833, 667, 722,
	// 80-95
	611, 722, 611, 500, 556, 722, 611, 833, 611, 556, 556, 389, 278, 389, 422, 500,
	// 96-111
	333, 500, 500, 444, 500, 444, 278, 500, 500, 278, 278, 444, 278, 722, 500, 500,
	// 112-127
	500, 500, 389, 389, 278, 500, 444, 667, 444, 444, 389, 400, 275, 400, 541, 0,
	// 128-143: Euro . quotesinglbase florin quotedblbase ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE . Zcaron .
	500, 0, 333, 500, 556, 889, 500, 500, 333, 1000, 500, 333, 944, 0, 556, 0,
	// 144-159: . quoteleft quoteright quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe . zcaron Ydieresis
	0, 333, 333, 556, 556, 350, 500, 889, 333, 980, 389, 333, 667, 0, 389, 556,
	// 160-175
	250, 389, 500, 500, 500, 500, 275, 500, 333, 760, 276, 500, 675, 333, 760, 333,
	// 176-191
	400, 675, 300, 300, 333, 500, 523, 250, 333, 300, 310, 500, 750, 750, 750, 500,
	// 192-207
	611, 611, 611, 611, 611, 611, 889, 667, 611, 611, 611, 611, 333, 333, 333, 333,
	// 208-223
	722, 667, 722, 722, 722, 722, 722, 675, 722, 722, 722, 722, 722, 556, 611, 500,
	// 224-239
	500, 500, 500, 500, 500, 500, 667, 444, 444, 444, 444, 444, 278, 278, 278, 278,
	// 240-255
	500, 500, 500, 500, 500, 500, 500, 675, 500, 500, 500, 500, 500, 444, 500, 444,
}

// timesBoldItalicWidths contains glyph widths for Times-BoldItalic indexed by WinAnsiEncoding.
var timesBoldItalicWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47
	250, 389, 555, 500, 500, 833, 778, 278, 333, 333, 500, 570, 250, 333, 250, 278,
	// 48-63
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 333, 333, 570, 570, 570, 500,
	// 64-79
	832, 667, 667, 667, 722, 667, 667, 722, 778, 389, 500, 667, 611, 889, 722, 722,
	// 80-95
	611, 722, 667, 556, 611, 722, 667, 889, 667, 611, 611, 333, 278, 333, 570, 500,
	// 96-111
	333, 500, 500, 444, 500, 444, 333, 500, 556, 278, 278, 500, 278, 778, 556, 500,
	// 112-127
	500, 500, 389, 389, 278, 556, 444, 667, 500, 444, 389, 348, 220, 348, 570, 0,
	// 128-143: Euro . quotesinglbase florin quotedblbase ellipsis dagger daggerdbl circumflex perthousand Scaron guilsinglleft OE . Zcaron .
	500, 0, 333, 500, 500, 1000, 500, 500, 333, 1000, 556, 333, 944, 0, 611, 0,
	// 144-159: . quoteleft quoteright quotedblleft quotedblright bullet endash emdash tilde trademark scaron guilsinglright oe . zcaron Ydieresis
	0, 333, 333, 500, 500, 350, 500, 1000, 333, 999, 389, 333, 722, 0, 389, 611,
	// 160-175
	250, 389, 500, 500, 500, 500, 220, 500, 333, 747, 266, 500, 606, 333, 747, 333,
	// 176-191
	400, 570, 300, 300, 333, 576, 500, 250, 333, 300, 300, 500, 750, 750, 750, 500,
	// 192-207
	667, 667, 667, 667, 667, 667, 944, 667, 667, 667, 667, 667, 389, 389, 389, 389,
	// 208-223
	722, 722, 722, 722, 722, 722, 722, 570, 722, 722, 722, 722, 722, 611, 611, 500,
	// 224-239
	500, 500, 500, 500, 500, 500, 722, 444, 444, 444, 444, 444, 278, 278, 278, 278,
	// 240-255
	500, 556, 500, 500, 500, 500, 500, 570, 500, 556, 556, 556, 556, 444, 500, 444,
}

// courierWidths — all Courier variants have 600 for every printable character.
var courierWidths = func() [256]float64 {
	var w [256]float64
	for i := 32; i < 256; i++ {
		w[i] = 600
	}
	return w
}()

// symbolFontWidths contains glyph widths for the Symbol font.
// Indexed by Symbol encoding positions from Symbol.afm.
var symbolFontWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47: space ! forall # exist % & suchthat ( ) * + , - . /
	250, 333, 713, 500, 549, 833, 778, 439, 333, 333, 500, 549, 250, 549, 250, 278,
	// 48-63: 0-9 : ; < = > ?
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 278, 278, 549, 549, 549, 444,
	// 64-79: congruent Alpha Beta Chi Delta Epsilon Phi Gamma Eta Iota theta1 Kappa Lambda Mu Nu Omicron
	549, 722, 667, 722, 612, 611, 763, 603, 722, 333, 631, 722, 686, 889, 722, 722,
	// 80-95: Pi Theta Rho Sigma Tau Upsilon sigma1 Omega Xi Psi Zeta [ therefore ] perpendicular _
	768, 741, 556, 592, 611, 690, 439, 768, 645, 795, 611, 333, 863, 333, 658, 500,
	// 96-111: radicalex alpha beta chi delta epsilon phi gamma eta iota phi1 kappa lambda mu nu omicron
	500, 631, 549, 549, 494, 439, 521, 411, 603, 329, 603, 549, 549, 576, 521, 549,
	// 112-127: pi theta rho sigma tau upsilon omega1 omega xi psi zeta { | } ~ 127
	549, 521, 549, 603, 439, 576, 713, 686, 493, 686, 494, 480, 200, 480, 549, 0,
	// 128-159
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 160-175: Euro Upsilon1 minute lessequal fraction infinity florin club diamond heart spade arrowboth arrowleft arrowup arrowright arrowdown
	750, 620, 247, 549, 167, 713, 500, 753, 753, 753, 753, 1042, 987, 603, 987, 603,
	// 176-191: degree plusminus second greaterequal multiply proportional partialdiff bullet divide notequal equivalence approxequal ellipsis arrowvertex arrowhorizex carriagereturn
	400, 549, 411, 549, 549, 713, 494, 460, 549, 549, 549, 549, 1000, 603, 1000, 658,
	// 192-207: aleph Ifraktur Rfraktur weierstrass circlemultiply circleplus emptyset intersection union propersuperset reflexsuperset notsubset propersubset reflexsubset element notelement
	823, 686, 795, 987, 768, 768, 823, 768, 768, 713, 713, 713, 713, 713, 713, 713,
	// 208-223: angle gradient registerserif copyrightserif trademarkserif product radical dotmath logicalnot logicaland logicalor arrowdblboth arrowdblleft arrowdblup arrowdblright arrowdbldown
	768, 713, 790, 790, 890, 823, 549, 250, 713, 603, 603, 1042, 987, 603, 987, 603,
	// 224-239: lozenge angleleft registersans copyrightsans trademarksans summation parenlefttp parenleftex parenleftbt bracketlefttp bracketleftex bracketleftbt bracelefttp braceleftmid braceleftbt braceex
	494, 329, 790, 790, 786, 713, 384, 384, 384, 384, 384, 384, 494, 494, 494, 494,
	// 240-255
	0, 329, 274, 686, 686, 686, 384, 384, 384, 384, 384, 384, 494, 494, 494, 0,
}

// zapfDingbatsFontWidths contains glyph widths for ZapfDingbats.
// Indexed by ZapfDingbats encoding positions from ZapfDingbats.afm.
var zapfDingbatsFontWidths = [256]float64{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 32-47
	278, 974, 961, 974, 980, 719, 789, 790, 791, 690, 960, 939, 549, 855, 911, 933,
	// 48-63
	911, 945, 974, 755, 846, 762, 761, 571, 677, 763, 760, 759, 754, 494, 552, 537,
	// 64-79
	577, 692, 786, 788, 788, 790, 793, 794, 816, 823, 789, 841, 823, 833, 816, 831,
	// 80-95
	923, 744, 723, 749, 790, 792, 695, 776, 768, 792, 759, 707, 708, 682, 701, 826,
	// 96-111
	815, 789, 789, 707, 687, 696, 689, 786, 787, 713, 791, 785, 791, 873, 761, 762,
	// 112-127
	762, 759, 759, 892, 892, 788, 784, 438, 138, 277, 415, 392, 392, 668, 668, 0,
	// 128-159
	390, 390, 317, 317, 276, 276, 509, 509, 410, 410, 234, 234, 334, 334, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	// 160-175
	0, 732, 544, 544, 910, 667, 760, 760, 776, 595, 694, 626, 788, 788, 788, 788,
	// 176-191
	788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788,
	// 192-207
	788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788, 788,
	// 208-223
	788, 788, 788, 788, 894, 838, 1016, 458, 748, 924, 748, 918, 927, 928, 928, 834,
	// 224-239
	873, 828, 924, 924, 917, 930, 931, 463, 883, 836, 836, 867, 867, 696, 696, 874,
	// 240-255
	0, 874, 760, 946, 771, 865, 771, 888, 967, 888, 831, 873, 927, 970, 918, 0,
}

// standard14Widths returns the glyph width table for a Standard 14 PDF font.
// The name should include the leading slash (e.g. "/Helvetica").
// Returns the width table and true if found, or a zero table and false if the font
// is not one of the Standard 14.
func standard14Widths(name string) ([256]float64, bool) {
	switch name {
	case "/Helvetica":
		return helveticaWidths, true
	case "/Helvetica-Bold":
		return helveticaBoldWidths, true
	case "/Helvetica-Oblique":
		return helveticaObliqueWidths, true
	case "/Helvetica-BoldOblique":
		return helveticaBoldObliqueWidths, true
	case "/Times-Roman":
		return timesRomanWidths, true
	case "/Times-Bold":
		return timesBoldWidths, true
	case "/Times-Italic":
		return timesItalicWidths, true
	case "/Times-BoldItalic":
		return timesBoldItalicWidths, true
	case "/Courier", "/Courier-Bold", "/Courier-Oblique", "/Courier-BoldOblique":
		return courierWidths, true
	case "/Symbol":
		return symbolFontWidths, true
	case "/ZapfDingbats":
		return zapfDingbatsFontWidths, true
	default:
		if canon, ok := standard14WidthAlias(name); ok {
			return standard14Widths(canon)
		}
		return [256]float64{}, false
	}
}

// standardGlyphWidths gives each code of a standard font with no /Widths the
// width of the glyph its encoding selects. std is the font's table
// (standard14Widths), which goes by WinAnsiEncoding or, for Symbol and
// ZapfDingbats, the built-in encoding: in a font that uses another one, the
// code's own entry is the width of some other character (0xAA is ordfeminine
// there, 370, and quotedblleft in StandardEncoding, 333). A character the
// table has no code for takes the width of the bundled face, which has the
// same metrics, and a code that stands for nothing that of .notdef. A font
// whose encoding is not known keeps the table as it is.
func standardGlyphWidths(std [256]float64, fi *fontInfo) [256]float64 {
	if !fi.known {
		return std
	}
	name := fi.name
	if canon, ok := standard14WidthAlias(name); ok {
		name = canon
	}
	codeOf := winAnsiEncodeRune
	switch name {
	case "/Symbol":
		codeOf = symbolEncodeRune
	case "/ZapfDingbats":
		codeOf = zapfDingbatsEncodeRune
	}
	out := std
	for c, r := range fi.encoding {
		if code, ok := codeOf(r); ok {
			out[c] = std[code]
			continue
		}
		if name == "/Symbol" || name == "/ZapfDingbats" {
			// No code, or a Latin name in a font that has no such glyph: some
			// glyphs ZapfDingbats has a code for stand for no character.
			if std[c] == 0 {
				out[c] = notdefWidth(name)
			}
			continue
		}
		out[c] = notdefWidth(name)
		if r == '\uFFFD' {
			continue
		}
		if f := fallbackFontFor(*fi); f != nil {
			if gid := f.glyphID(r); gid != 0 && int(gid) < len(f.glyphWidths) {
				out[c] = math.Round(float64(f.glyphWidths[gid]) * 1000 / float64(f.unitsPerEm))
			}
		}
	}
	return out
}

// notdefWidth is the width of .notdef in a standard font.
func notdefWidth(name string) float64 {
	switch {
	case strings.HasPrefix(name, "/Courier"):
		return 600
	case strings.HasPrefix(name, "/Times") || name == "/Symbol":
		return 250
	}
	return 278
}

// standard14WidthAlias maps a non-embedded font name to the metric-compatible
// Standard-14 face whose AFM widths apply: Arial → Helvetica, Times New Roman
// → Times, Courier New → Courier (the same families Acrobat substitutes). It
// strips a subset prefix ("ABCDEF+") and reads bold/italic from the name, so
// "ArialMT", "Arial-BoldMT", "TimesNewRomanPS-ItalicMT", etc. resolve. Without
// this a non-embedded Arial with no /Widths fell back to a monospaced 600,
// overlapping proportional text (39103.pdf form-field placeholders).
func standard14WidthAlias(name string) (string, bool) {
	n := strings.ToLower(name)
	if i := strings.IndexByte(n, '+'); i >= 0 {
		n = n[i+1:]
	}
	bold := strings.Contains(n, "bold")
	italic := strings.Contains(n, "italic") || strings.Contains(n, "oblique")
	switch {
	case strings.Contains(n, "arial") || strings.Contains(n, "helvetica"):
		switch {
		case bold && italic:
			return "/Helvetica-BoldOblique", true
		case bold:
			return "/Helvetica-Bold", true
		case italic:
			return "/Helvetica-Oblique", true
		default:
			return "/Helvetica", true
		}
	case strings.Contains(n, "times"):
		switch {
		case bold && italic:
			return "/Times-BoldItalic", true
		case bold:
			return "/Times-Bold", true
		case italic:
			return "/Times-Italic", true
		default:
			return "/Times-Roman", true
		}
	case strings.Contains(n, "courier"):
		return "/Courier", true // Courier widths are uniform regardless of style
	}
	return "", false
}

// standard14VerticalMetrics returns the ascender and descender (1/1000 em,
// descender negative) of a Standard-14 face, from its AFM. A non-embedded
// Standard-14 font has no /FontDescriptor, so without these the text box of
// its glyphs fell back to the whole em above the baseline. Symbol and
// ZapfDingbats have no Ascender/Descender in their AFMs; their font bounding
// box stands in. Metric-compatible aliases (Arial, Times New Roman, Courier
// New) resolve as they do for widths.
func standard14VerticalMetrics(name string) (ascent, descent float64, ok bool) {
	switch name {
	case "/Helvetica", "/Helvetica-Bold", "/Helvetica-Oblique", "/Helvetica-BoldOblique":
		return 718, -207, true
	case "/Times-Roman", "/Times-Bold", "/Times-Italic", "/Times-BoldItalic":
		return 683, -217, true
	case "/Courier", "/Courier-Bold", "/Courier-Oblique", "/Courier-BoldOblique":
		return 629, -157, true
	case "/Symbol":
		return 1010, -293, true
	case "/ZapfDingbats":
		return 820, -143, true
	}
	if canon, found := standard14WidthAlias(name); found {
		return standard14VerticalMetrics(canon)
	}
	return 0, 0, false
}
