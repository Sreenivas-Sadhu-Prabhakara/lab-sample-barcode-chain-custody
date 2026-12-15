package custody

import (
	"fmt"
	"strings"
	"testing"
)

func TestFormatAccession(t *testing.T) {
	cases := []struct {
		prefix     string
		year       int
		serial     int
		wantPrefix string
		wantErr    bool
	}{
		{prefix: "SVL", year: 26, serial: 137, wantPrefix: "SVL-26-000137-"},
		{prefix: "svl", year: 26, serial: 137, wantPrefix: "SVL-26-000137-"},
		{prefix: " LAB ", year: 6, serial: 1, wantPrefix: "LAB-06-000001-"},
		{prefix: "A", year: 99, serial: 999999, wantPrefix: "A-99-999999-"},
		{prefix: "", year: 26, serial: 1, wantErr: true},
		{prefix: "TOOLONG", year: 26, serial: 1, wantErr: true},
		{prefix: "LA1", year: 26, serial: 1, wantErr: true},
		{prefix: "LAB", year: 100, serial: 1, wantErr: true},
		{prefix: "LAB", year: -1, serial: 1, wantErr: true},
		{prefix: "LAB", year: 26, serial: 0, wantErr: true},
		{prefix: "LAB", year: 26, serial: 1000000, wantErr: true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s-%d-%d", c.prefix, c.year, c.serial), func(t *testing.T) {
			got, err := FormatAccession(c.prefix, c.year, c.serial)
			if c.wantErr {
				if err == nil {
					t.Fatalf("FormatAccession(%q, %d, %d) = %q, want a refusal", c.prefix, c.year, c.serial, got.Text)
				}
				return
			}
			if err != nil {
				t.Fatalf("FormatAccession(%q, %d, %d): %v", c.prefix, c.year, c.serial, err)
			}
			if !strings.HasPrefix(got.Text, c.wantPrefix) {
				t.Errorf("got %q, want it to start %q", got.Text, c.wantPrefix)
			}
			if len(got.Check) != 1 {
				t.Errorf("got check %q, want one character", got.Check)
			}
			// Everything the tool issues must parse back to itself.
			back, err := ParseAccession(got.Text)
			if err != nil {
				t.Fatalf("the tool issued %q and then refused to read it: %v", got.Text, err)
			}
			if back.Text != got.Text || back.Serial != c.serial {
				t.Errorf("%q parsed back as %q serial %d", got.Text, back.Text, back.Serial)
			}
		})
	}
}

func TestParseAccessionToleratesWhatAScannerAndAHumanActuallySend(t *testing.T) {
	canonical, err := FormatAccession("SVL", 26, 137)
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.ReplaceAll(canonical.Text, "-", "")
	cases := []struct {
		name string
		in   string
	}{
		{"as printed", canonical.Text},
		{"with the carriage return a wedge scanner sends", canonical.Text + "\r\n"},
		{"with surrounding spaces", "  " + canonical.Text + "  "},
		{"typed in lower case", strings.ToLower(canonical.Text)},
		{"typed without the dashes", flat},
		{"typed without the dashes, in lower case", strings.ToLower(flat)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseAccession(c.in)
			if err != nil {
				t.Fatalf("ParseAccession(%q): %v", c.in, err)
			}
			if got.Text != canonical.Text {
				t.Errorf("ParseAccession(%q) = %q, want the canonical %q — a tube must be filed under one spelling of its number",
					c.in, got.Text, canonical.Text)
			}
		})
	}
}

func TestParseAccessionRefusals(t *testing.T) {
	good, err := FormatAccession("SVL", 26, 137)
	if err != nil {
		t.Fatal(err)
	}
	// One character of the serial changed: well formed, belongs to nobody,
	// and must be refused on the check character rather than matched to the
	// tube it is one character away from.
	oneOff := strings.Replace(good.Text, "000137", "000138", 1)

	cases := []struct {
		name     string
		in       string
		wantCode string
	}{
		{"empty", "", RefusedUnreadable},
		{"only whitespace", "  \r\n", RefusedUnreadable},
		{"far too short", "SVL-26-1-A", RefusedUnreadable},
		{"no prefix at all", "26000137H", RefusedUnreadable},
		{"prefix longer than five letters", "TOOLONGX-26-000137-H", RefusedUnreadable},
		{"letters where the serial should be", "SVL-26-0001O7-H", RefusedUnreadable},
		{"too many serial digits", "SVL-26-0001370-H", RefusedUnreadable},
		{"too few serial digits", "SVL-26-00137-H", RefusedUnreadable},
		{"check character is a symbol", "SVL-26-000137-!", RefusedUnreadable},
		{"one character of the serial changed", oneOff, RefusedCheckCharacter},
		{"the check character itself changed", good.Text[:len(good.Text)-1] + "Z", RefusedCheckCharacter},
		{"serial zero", "SVL-26-000000-" + mustCheck(t, "SVL26000000"), RefusedUnreadable},
		{"a different laboratory's number", "ZZZ-26-000137-H", RefusedCheckCharacter},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseAccession(c.in)
			if err == nil {
				t.Fatalf("ParseAccession(%q) = %q, want a refusal — guessing here is how a sample gets the wrong name on it", c.in, got.Text)
			}
			refusal, ok := AsRefusal(err)
			if !ok {
				t.Fatalf("ParseAccession(%q) returned a plain error, not a refusal: %v", c.in, err)
			}
			if refusal.Code != c.wantCode {
				t.Errorf("ParseAccession(%q) refused with %q, want %q (%s)", c.in, refusal.Code, c.wantCode, refusal.Reason)
			}
			if strings.TrimSpace(refusal.Reason) == "" {
				t.Error("a refusal with no reason is worse than no refusal")
			}
			if got.Text != "" {
				t.Errorf("a refused parse must not also return a number; got %q", got.Text)
			}
		})
	}
}

// sampleSerials is the set of accession numbers the exhaustive error-detection
// tests run over: every serial from 1 to 2000, then every 997th up to the
// maximum — 997 being prime, so the stride lands on every residue pattern
// rather than the same shape of number over and over.
func sampleSerials() []int {
	out := make([]int, 0, 3100)
	for n := 1; n <= 2000; n++ {
		out = append(out, n)
	}
	for n := 2001; n <= AccessionMaxSerial; n += 997 {
		out = append(out, n)
	}
	return out
}

func TestCheckCharacterCatchesEverySingleCharacterSubstitution(t *testing.T) {
	// The reason it holds in general: the modulus is 37, which is prime, and
	// each character's weight is a power of two, so changing one character by
	// d not equal to nought changes the running total by d times a power of
	// two, which cannot be a multiple of 37. This test demonstrates it over
	// the sample above — a little over three thousand accession numbers,
	// every position in each, and every other character the alphabet allows.
	alphabet := base36 + string(checkSupplementary)
	substitutions, caught := 0, 0
	for _, serial := range sampleSerials() {
		acc, err := FormatAccession("SVL", 26, serial)
		if err != nil {
			t.Fatal(err)
		}
		runes := []byte(acc.Text)
		for i := range runes {
			if runes[i] == '-' {
				continue
			}
			original := runes[i]
			for j := 0; j < len(alphabet); j++ {
				if alphabet[j] == original {
					continue
				}
				runes[i] = alphabet[j]
				substitutions++
				if _, err := ParseAccession(string(runes)); err != nil {
					caught++
				} else {
					t.Fatalf("changing character %d of %s from %q to %q produced %s, which this tool accepted — one misread character would put a result on the wrong patient",
						i, acc.Text, string(original), string(alphabet[j]), string(runes))
				}
			}
			runes[i] = original
		}
	}
	if substitutions == 0 {
		t.Fatal("the test made no substitutions, so it proved nothing")
	}
	if caught != substitutions {
		t.Fatalf("caught %d of %d substitutions", caught, substitutions)
	}
	t.Logf("%d single-character substitutions, all refused", substitutions)
}

func TestCheckCharacterCatchesEveryAdjacentTransposition(t *testing.T) {
	// A transposition of two adjacent characters changes the total by their
	// difference times a power of two, which again cannot be a multiple of
	// 37. Typing 000137 as 000173 is the realistic version of this.
	swaps, caught := 0, 0
	for _, serial := range sampleSerials() {
		acc, err := FormatAccession("SVL", 26, serial)
		if err != nil {
			t.Fatal(err)
		}
		runes := []byte(acc.Text)
		for i := 0; i+1 < len(runes); i++ {
			if runes[i] == '-' || runes[i+1] == '-' || runes[i] == runes[i+1] {
				continue
			}
			runes[i], runes[i+1] = runes[i+1], runes[i]
			swaps++
			if _, err := ParseAccession(string(runes)); err != nil {
				caught++
			} else {
				t.Fatalf("swapping characters %d and %d of %s gave %s, which this tool accepted", i, i+1, acc.Text, string(runes))
			}
			runes[i], runes[i+1] = runes[i+1], runes[i]
		}
	}
	if swaps == 0 {
		t.Fatal("the test swapped nothing, so it proved nothing")
	}
	if caught != swaps {
		t.Fatalf("caught %d of %d transpositions", caught, swaps)
	}
	t.Logf("%d adjacent transpositions, all refused", swaps)
}

func TestNeighbouringSerialsDifferInMoreThanTheirSerial(t *testing.T) {
	// The case the whole format exists for: tube 137 and tube 138 sit in the
	// same rack. Their numbers must never be one character apart, because a
	// scanner that drops a digit or a technician reading in poor light would
	// land on a real, registered, different patient's tube. Every serial for
	// one year is checked here.
	previous := ""
	for serial := 1; serial <= AccessionMaxSerial; serial++ {
		acc, err := FormatAccession("SVL", 26, serial)
		if err != nil {
			t.Fatal(err)
		}
		if previous != "" && countDifferences(previous, acc.Text) < 2 {
			t.Fatalf("%s and %s differ in only one character", previous, acc.Text)
		}
		previous = acc.Text
	}
}

func countDifferences(a, b string) int {
	if len(a) != len(b) {
		return len(a) + len(b)
	}
	n := 0
	for i := 0; i < len(a); i++ {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

func TestTheSupplementaryCheckCharacterIsReachableAndReadable(t *testing.T) {
	// Roughly one accession number in thirty-seven carries '*' as its check
	// character. If that case were broken, it would break for one tube in
	// thirty-seven and look like a mystery.
	found := ""
	for serial := 1; serial <= 500; serial++ {
		acc, err := FormatAccession("SVL", 26, serial)
		if err != nil {
			t.Fatal(err)
		}
		if acc.Check == string(checkSupplementary) {
			found = acc.Text
			break
		}
	}
	if found == "" {
		t.Skip("no accession number in the first 500 serials uses the supplementary check character")
	}
	back, err := ParseAccession(found)
	if err != nil {
		t.Fatalf("ParseAccession(%q): %v", found, err)
	}
	if back.Text != found {
		t.Errorf("ParseAccession(%q) = %q", found, back.Text)
	}
	// And it has to survive the barcode, which is the point of choosing a
	// character Code Set B can carry.
	if _, err := Code128Pattern(strings.ReplaceAll(found, "-", "")); err != nil {
		t.Errorf("the supplementary check character cannot be encoded: %v", err)
	}
}

func TestCheckCharacterRefusesABodyItCannotRead(t *testing.T) {
	for _, body := range []string{"", "svl26000137", "SVL-26-000137", "SVL 26"} {
		if _, err := CheckCharacter(body); err == nil {
			t.Errorf("CheckCharacter(%q) should be refused", body)
		}
	}
}

func TestEveryRefusalCarriesAReason(t *testing.T) {
	// The one rule the whole tool rests on: a refusal always says why. An
	// empty reason would reach somebody's screen as a blank box, which is
	// indistinguishable from the tool having silently accepted something.
	for _, code := range refusalCodes {
		r := NewRefusal(code, "detail", "")
		if r.Reason == "" {
			t.Errorf("refusal %q can be built with no reason", code)
		}
		if r.Code != code {
			t.Errorf("refusal code %q came back as %q", code, r.Code)
		}
		if r.Error() != r.Reason {
			t.Errorf("refusal %q does not report its reason as its error text", code)
		}
	}
	if NewRefusal("", "", "something went wrong").Code != RefusedInvalid {
		t.Error("a refusal with no code should fall back to invalid, not be empty")
	}
}

func mustCheck(t *testing.T, body string) string {
	t.Helper()
	c, err := CheckCharacter(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(c)
}
