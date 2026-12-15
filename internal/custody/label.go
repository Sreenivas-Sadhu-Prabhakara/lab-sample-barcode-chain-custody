package custody

import (
	"fmt"
	"html"
	"strings"
)

// Labels. One SVG per tube, in millimetres, so what comes out of the printer
// is the size it says it is.
//
// The barcode payload is the accession number with the dashes taken out —
// SVL260001375 rather than SVL-26-000137-5 — because four fewer characters is
// four fewer symbol characters, and at a quarter of a millimetre a module that
// is the difference between a label that fits a 50mm stock and one that does
// not. ParseAccession reads the dash-free form and returns the canonical one,
// so a scan of this barcode and a scan of the printed text resolve to exactly
// the same tube. There is a test for that, because if it were ever not true
// this tool would be the thing causing the mix-up.

const (
	// LabelModuleMM is the X-dimension: the width of one module. A quarter of
	// a millimetre is about the narrowest Code 128 that a desktop label
	// printer and an ordinary scanner handle reliably; print bigger if your
	// stock allows it.
	LabelModuleMM = 0.25
	// LabelHeightMM and LabelMarginMM size the label itself.
	LabelHeightMM = 25.0
	LabelMarginMM = 1.6
	// LabelBarsMM is the bar height. Code 128 has no fixed ratio to width;
	// this is enough for a hand scanner to find the symbol on a curved tube.
	LabelBarsMM = 8.0
)

// BarcodePayload is the string that goes into the barcode for an accession
// number: the canonical form with the dashes removed.
func BarcodePayload(accession string) (string, error) {
	acc, err := ParseAccession(accession)
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(acc.Text, "-", ""), nil
}

// A LabelInput is everything printed on one label.
type LabelInput struct {
	LabName   string
	Accession string
	Patient   string
	Detail    string
	TubeLabel string
	Cap       string
	Tests     string
	Collected string
}

// LabelFor builds the label content for a tube, refusing if the tube's patient
// is not on the register — printing a label with no name on it is how an
// unidentified tube is created.
func (r *Register) LabelFor(tube Tube) (LabelInput, error) {
	patient, err := r.PatientOf(tube)
	if err != nil {
		return LabelInput{}, err
	}
	detail := []string{}
	if patient.AgeYears > 0 {
		detail = append(detail, fmt.Sprintf("%d yr", patient.AgeYears))
	}
	if patient.Sex != "" {
		detail = append(detail, patient.Sex)
	}
	detail = append(detail, patient.ID)
	collected := ""
	if !tube.CollectedAt.IsZero() {
		collected = tube.CollectedAt.Format("2006-01-02 15:04")
	}
	return LabelInput{
		LabName:   r.Lab.Name,
		Accession: tube.Accession,
		Patient:   patient.Name,
		Detail:    strings.Join(detail, " · "),
		TubeLabel: tube.TubeLabel,
		Cap:       tube.Cap,
		Tests:     strings.Join(tube.Tests, ", "),
		Collected: collected,
	}, nil
}

// LabelSVG renders one tube label. The width follows from the barcode: the
// quiet zones and the symbol at LabelModuleMM a module, plus the margins.
func LabelSVG(in LabelInput) (string, error) {
	payload, err := BarcodePayload(in.Accession)
	if err != nil {
		return "", err
	}
	pattern, err := Code128Pattern(payload)
	if err != nil {
		return "", err
	}

	totalModules := len(pattern) + 2*Code128QuietModules
	width := 2*LabelMarginMM + float64(totalModules)*LabelModuleMM
	height := LabelHeightMM

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%.2fmm" height="%.2fmm" viewBox="0 0 %.2f %.2f" role="img" aria-label="Specimen label %s">`,
		width, height, width, height, html.EscapeString(in.Accession))
	fmt.Fprintf(&b, `<title>%s</title>`, html.EscapeString(in.Accession+" — "+in.Patient))
	fmt.Fprintf(&b, `<rect x="0" y="0" width="%.2f" height="%.2f" fill="#ffffff"/>`, width, height)

	textLeft := LabelMarginMM

	// The label has four text lines and one barcode, and every line gets the
	// full width. Nothing shares a line with anything else, because two
	// pieces of text on one line is how a long laboratory name ends up
	// printed over the top of a tube type.
	//
	// The clips are budgeted against the label rather than set to whatever
	// looked right: at font size 2, Helvetica averages about a millimetre a
	// character, and the usable width is a little over 46mm.
	const topLineChars = 44

	top := in.LabName
	if top == "" {
		top = "(laboratory name not set)"
	}
	fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" font-family="Helvetica, Arial, sans-serif" font-size="2" fill="#000000">%s</text>`,
		textLeft, 2.8, html.EscapeString(clip(top, topLineChars)))

	// The patient, as large as the label allows — this is the line a
	// technician checks against the request form.
	fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" font-family="Helvetica, Arial, sans-serif" font-size="3.4" font-weight="bold" fill="#000000">%s</text>`,
		textLeft, 6.6, html.EscapeString(clip(in.Patient, 26)))
	fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" font-family="Helvetica, Arial, sans-serif" font-size="2.1" fill="#000000">%s</text>`,
		textLeft, 9.6, html.EscapeString(clip(in.Detail, 36)))

	// The bars. One rectangle per run of bar modules, starting after the left
	// quiet zone.
	barTop := 10.6
	x := LabelMarginMM + float64(Code128QuietModules)*LabelModuleMM
	for i := 0; i < len(pattern); {
		j := i
		for j < len(pattern) && pattern[j] == pattern[i] {
			j++
		}
		runWidth := float64(j-i) * LabelModuleMM
		if pattern[i] == '1' {
			fmt.Fprintf(&b, `<rect x="%.3f" y="%.2f" width="%.3f" height="%.2f" fill="#000000"/>`,
				x, barTop, runWidth, LabelBarsMM)
		}
		x += runWidth
		i = j
	}

	// The accession number in human-readable form, centred under the bars, and
	// the collection time and tests underneath.
	fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" text-anchor="middle" font-family="Helvetica, Arial, sans-serif" font-size="2.9" letter-spacing="0.2" fill="#000000">%s</text>`,
		width/2, barTop+LabelBarsMM+3.0, html.EscapeString(in.Accession))
	// The bottom line, in the order it is useful: which tube this label goes
	// on, when the sample was taken, what was asked for.
	foot := []string{}
	for _, part := range []string{in.TubeLabel, in.Collected, in.Tests} {
		if part != "" {
			foot = append(foot, part)
		}
	}
	if len(foot) > 0 {
		fmt.Fprintf(&b, `<text x="%.2f" y="%.2f" font-family="Helvetica, Arial, sans-serif" font-size="2" fill="#000000">%s</text>`,
			textLeft, height-1.2, html.EscapeString(clip(strings.Join(foot, " · "), topLineChars)))
	}
	b.WriteString(`</svg>`)
	return b.String(), nil
}

// clip shortens a line that will not fit, with an ellipsis, so a long name
// cannot run off the label and silently lose the part that mattered.
func clip(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 1 {
		return "…"
	}
	return string(runes[:max-1]) + "…"
}
