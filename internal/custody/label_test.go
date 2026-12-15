package custody

import (
	"fmt"
	"strings"
	"testing"
)

func TestTheBarcodeAndThePrintedTextResolveToTheSameTube(t *testing.T) {
	// If this were ever false, this tool would itself be the cause of a
	// mix-up: the label would scan as one tube and read as another.
	r := newTestRegister(t)
	tubes := intake(t, r, "Lakshmi Narayanan", 0, "serum", "edta", "citrate").Tubes
	for _, tube := range tubes {
		payload, err := BarcodePayload(tube.Accession)
		if err != nil {
			t.Fatalf("BarcodePayload(%s): %v", tube.Accession, err)
		}
		if strings.Contains(payload, "-") {
			t.Errorf("the payload %q should have no dashes in it", payload)
		}

		pattern, err := Code128Pattern(payload)
		if err != nil {
			t.Fatalf("Code128Pattern(%s): %v", payload, err)
		}
		decoded, err := Code128Decode(pattern)
		if err != nil {
			t.Fatalf("decoding the symbol for %s: %v", tube.Accession, err)
		}

		fromBarcode, err := r.Lookup(decoded)
		if err != nil {
			t.Fatalf("a scan of this tool's own barcode was refused: %v", err)
		}
		fromText, err := r.Lookup(tube.Accession)
		if err != nil {
			t.Fatalf("a scan of this tool's own printed text was refused: %v", err)
		}
		if fromBarcode.Accession != fromText.Accession || fromText.Accession != tube.Accession {
			t.Fatalf("barcode resolved to %s, printed text to %s, tube is %s",
				fromBarcode.Accession, fromText.Accession, tube.Accession)
		}
	}
}

func TestLabelSVGIsWellFormedAndCarriesWhatAHumanChecks(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	in, err := r.LabelFor(tube)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := LabelSVG(in)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"`,
		`mm" height="25.00mm"`,
		"Lakshmi Narayanan",
		tube.Accession,
		"Sri Venkateswara Diagnostics",
		"41 yr",
		"P-000001",
		"</svg>",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("the label is missing %q", want)
		}
	}
	if strings.Contains(svg, "<script") {
		t.Error("a label must carry no script")
	}

	// Count the bars: one rectangle per run of bar modules, plus the white
	// background.
	payload, err := BarcodePayload(tube.Accession)
	if err != nil {
		t.Fatal(err)
	}
	pattern, err := Code128Pattern(payload)
	if err != nil {
		t.Fatal(err)
	}
	wantBars := 0
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '1' && (i == 0 || pattern[i-1] == '0') {
			wantBars++
		}
	}
	gotRects := strings.Count(svg, "<rect")
	if gotRects != wantBars+1 {
		t.Errorf("the label draws %d rectangles, want %d bars plus one background", gotRects, wantBars+1)
	}

	// The drawing has to stay inside the label.
	if strings.Contains(svg, `x="-`) || strings.Contains(svg, `y="-`) {
		t.Error("something on the label is drawn off the left or top edge")
	}
}

func TestLabelWidthFollowsTheBarcode(t *testing.T) {
	// 10 quiet modules each side, plus (characters + 2) × 11 + 13 for the
	// symbol, at a quarter of a millimetre a module, plus the margins.
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]
	in, err := r.LabelFor(tube)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := LabelSVG(in)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := BarcodePayload(tube.Accession)
	if err != nil {
		t.Fatal(err)
	}
	modules := (len(payload)+2)*11 + 13 + 2*Code128QuietModules
	want := 2*LabelMarginMM + float64(modules)*LabelModuleMM
	if !strings.Contains(svg, fmt.Sprintf(`width="%.2fmm"`, want)) {
		t.Errorf("the label should be %.2fmm wide for a %d-character payload; svg starts %s",
			want, len(payload), svg[:160])
	}
	// Which, for this tool's own accession numbers, lands on ordinary 50mm
	// label stock.
	if want > 51 {
		t.Errorf("the label is %.2fmm wide and will not fit 50mm stock", want)
	}
}

func TestLabelRefusesWhatItCannotPrintHonestly(t *testing.T) {
	r := newTestRegister(t)
	tube := intake(t, r, "Lakshmi Narayanan", 0, "serum").Tubes[0]

	// A tube whose patient is gone: printing a label with no name on it is
	// how an unidentified tube is created.
	r.Patients = []Patient{}
	if _, err := r.LabelFor(tube); err == nil {
		t.Fatal("a label for a tube with no patient record must be refused")
	}

	// A bad accession number never becomes a barcode.
	for _, bad := range []string{"", "NOT-A-NUMBER", "SVL-26-000137-Z"} {
		if _, err := BarcodePayload(bad); err == nil {
			t.Errorf("BarcodePayload(%q) should be refused", bad)
		}
		if _, err := LabelSVG(LabelInput{Accession: bad, Patient: "Somebody"}); err == nil {
			t.Errorf("LabelSVG for %q should be refused", bad)
		}
	}
}

func TestLabelEscapesWhatSomebodyTyped(t *testing.T) {
	// A patient name is typed by a human and goes straight into an XML
	// document. It has to be escaped or the label stops being a label.
	r := newTestRegister(t)
	got, err := r.Intake(IntakeRequest{
		Name:  `Ram & "Co" <lab>`,
		Tubes: []TubeRequest{{TubeType: "serum"}},
	}, at(0))
	if err != nil {
		t.Fatal(err)
	}
	in, err := r.LabelFor(got.Tubes[0])
	if err != nil {
		t.Fatal(err)
	}
	svg, err := LabelSVG(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(svg, "<lab>") || strings.Contains(svg, `& "Co"`) {
		t.Errorf("the name was not escaped:\n%s", svg)
	}
	if !strings.Contains(svg, "&amp;") {
		t.Error("the ampersand should have been escaped")
	}
}

func TestClipKeepsLongLinesOnTheLabel(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"short", 10, "short"},
		{"exactly-ten", 11, "exactly-ten"},
		{"far too long to fit", 10, "far too l…"},
		{"", 5, ""},
		{"abc", 1, "…"},
		// Counted in runes, so a Devanagari name is clipped between code
		// points rather than between clusters. It is a cosmetic limit on a
		// name too long for the label either way, and the accession number —
		// the thing that identifies the sample — is never clipped.
		{"नमस्ते दुनिया", 4, "नमस…"},
	}
	for _, c := range cases {
		if got := clip(c.in, c.max); got != c.want {
			t.Errorf("clip(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}
