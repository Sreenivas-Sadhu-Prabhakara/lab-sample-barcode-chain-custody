package custody

import (
	"fmt"
	"strconv"
	"strings"
)

// The accession number is the only thing that connects a tube of blood to a
// person. Everything else in this tool is bookkeeping around that one string.
//
// Shape: PREFIX-YY-NNNNNN-C
//
//	PREFIX  one to five uppercase letters, the laboratory's own code
//	YY      the last two digits of the collection year
//	NNNNNN  a six-digit serial within that year
//	C       a check character over everything before it
//
// for example SVL-26-000137-5.
//
// The check character is why the format is worth having. A Code 128 symbol has
// its own check character, but a scanner strips it: what reaches this tool is
// the plain text, and a keyboard-wedge scanner that drops a character, or a
// technician who reads 000137 off a tube as 000138, sends a string that is
// perfectly well formed and belongs to somebody else. The check character
// turns that into a refusal.
//
// The construction is a modulo-37 polynomial check character over the base-36
// alphabet, with '*' as the thirty-seventh (supplementary) check symbol — what
// ISO/IEC 7064 calls MOD 37-2. This implementation has NOT been checked
// against a published test vector from that standard. What has been done
// instead, and what the laboratory actually needs, is to demonstrate its error
// detection in accession_test.go rather than assert it: over a sample of some
// three thousand accession numbers, every single-character substitution
// anywhere in the number (1,296,864 of them) and every transposition of two
// adjacent characters is detected; and over all 999,999 serials one year can
// hold, no two neighbouring accession numbers differ in fewer than two
// characters. Both properties hold in general because the modulus is prime and
// the weights are powers of two.
const (
	// AccessionSerialDigits is the width of the serial part.
	AccessionSerialDigits = 6
	// AccessionMaxSerial is the highest serial a year can hold.
	AccessionMaxSerial = 999999
	// checkModulus is prime, which is what makes every single-character
	// substitution and every adjacent transposition detectable.
	checkModulus = 37
	// base36 is the alphabet of the body of an accession number.
	base36 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	// checkSupplementary is the thirty-seventh check symbol, used when the
	// check value comes out as 36. Roughly one accession number in
	// thirty-seven carries it. It is a printable ASCII character and so goes
	// into a Code 128 Set B symbol like any other.
	checkSupplementary = '*'
)

// base36Value is the value of one body character, or false if the character
// has no place in an accession number.
func base36Value(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10, true
	}
	return 0, false
}

// checkSymbol renders a check value as the character that is printed.
func checkSymbol(value int) byte {
	if value == len(base36) {
		return checkSupplementary
	}
	return base36[value]
}

// checkSymbolValue reads a check character back to its value.
func checkSymbolValue(c byte) (int, bool) {
	if c == checkSupplementary {
		return len(base36), true
	}
	return base36Value(c)
}

// CheckCharacter computes the check character over the body of an accession
// number — the prefix, year and serial with the dashes taken out.
//
// P starts at nought; for each character P becomes (P plus the character's
// value) doubled, modulo 37; the check value is 38 minus the final P, modulo
// 37.
func CheckCharacter(body string) (byte, error) {
	if body == "" {
		return 0, errRefusal("there is nothing to compute a check character over")
	}
	p := 0
	for i := 0; i < len(body); i++ {
		v, ok := base36Value(body[i])
		if !ok {
			return 0, refuse(RefusedUnreadable, body,
				"%q is not a character an accession number can contain: only digits and uppercase letters", string(body[i]))
		}
		p = ((p + v) * 2) % checkModulus
	}
	return checkSymbol((checkModulus + 1 - p) % checkModulus), nil
}

// An Accession is a parsed accession number. Text is the canonical printed
// form, and is the string that goes into the barcode and is stored as the tube
// key — so a tube is only ever filed under one spelling of its number.
type Accession struct {
	Text   string `json:"text"`
	Prefix string `json:"prefix"`
	Year   int    `json:"year"`
	Serial int    `json:"serial"`
	Check  string `json:"check"`
}

// FormatAccession builds an accession number from its parts and computes the
// check character. Year is the last two digits.
func FormatAccession(prefix string, year, serial int) (Accession, error) {
	prefix = strings.ToUpper(strings.TrimSpace(prefix))
	if err := validPrefix(prefix); err != nil {
		return Accession{}, err
	}
	if year < 0 || year > 99 {
		return Accession{}, refuse(RefusedInvalid, strconv.Itoa(year),
			"%d is not a two-digit year", year)
	}
	if serial < 1 || serial > AccessionMaxSerial {
		return Accession{}, refuse(RefusedInvalid, strconv.Itoa(serial),
			"%d is outside the serials an accession number can hold, 1 to %d", serial, AccessionMaxSerial)
	}
	body := fmt.Sprintf("%s%02d%0*d", prefix, year, AccessionSerialDigits, serial)
	check, err := CheckCharacter(body)
	if err != nil {
		return Accession{}, err
	}
	return Accession{
		Text:   fmt.Sprintf("%s-%02d-%0*d-%c", prefix, year, AccessionSerialDigits, serial, check),
		Prefix: prefix,
		Year:   year,
		Serial: serial,
		Check:  string(check),
	}, nil
}

func validPrefix(prefix string) error {
	if prefix == "" {
		return refuse(RefusedInvalid, "", "the laboratory code is empty; set one under Settings")
	}
	if len(prefix) > 5 {
		return refuse(RefusedInvalid, prefix, "the laboratory code %q is longer than five letters", prefix)
	}
	for i := 0; i < len(prefix); i++ {
		if prefix[i] < 'A' || prefix[i] > 'Z' {
			return refuse(RefusedInvalid, prefix, "the laboratory code %q must be letters only", prefix)
		}
	}
	return nil
}

// ParseAccession reads a scanned or typed accession number, strictly.
//
// It tolerates exactly three things, because a keyboard-wedge scanner and a
// human produce all three and none of them is an ambiguity: surrounding
// whitespace including the carriage return a scanner sends, lowercase letters,
// and missing dashes. It tolerates nothing else. In particular it never
// repairs a bad check character, never shortens an over-long serial, and never
// picks the nearest registered number — every one of those would be a guess
// about whose blood is in the tube.
func ParseAccession(raw string) (Accession, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(raw))
	if cleaned == "" {
		return Accession{}, refuse(RefusedUnreadable, raw,
			"nothing was scanned — if the scanner beeped, the label may be damaged; type the number from the tube instead")
	}
	flat := strings.ReplaceAll(cleaned, "-", "")

	// Shortest possible: one prefix letter, two year digits, six serial
	// digits, one check character.
	if len(flat) < 1+2+AccessionSerialDigits+1 {
		return Accession{}, refuse(RefusedUnreadable, raw,
			"%q is too short to be an accession number; the shape is PREFIX-YY-%s-C", cleaned, strings.Repeat("N", AccessionSerialDigits))
	}

	letters := 0
	for letters < len(flat) && flat[letters] >= 'A' && flat[letters] <= 'Z' {
		letters++
	}
	prefix := flat[:letters]
	rest := flat[letters:]
	if err := validPrefix(prefix); err != nil {
		return Accession{}, refuse(RefusedUnreadable, raw,
			"%q does not start with a laboratory code of one to five letters", cleaned)
	}
	if len(rest) != 2+AccessionSerialDigits+1 {
		return Accession{}, refuse(RefusedUnreadable, raw,
			"%q has %d characters after the laboratory code; an accession number has %d — two for the year, %d for the serial and one check character",
			cleaned, len(rest), 2+AccessionSerialDigits+1, AccessionSerialDigits)
	}

	digits := rest[:2+AccessionSerialDigits]
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return Accession{}, refuse(RefusedUnreadable, raw,
				"%q has %q where the year and serial digits should be", cleaned, string(digits[i]))
		}
	}
	claimed := rest[len(rest)-1]
	if _, ok := checkSymbolValue(claimed); !ok {
		return Accession{}, refuse(RefusedUnreadable, raw,
			"%q ends in %q, which is not a check character", cleaned, string(claimed))
	}

	body := prefix + digits
	want, err := CheckCharacter(body)
	if err != nil {
		return Accession{}, err
	}
	if claimed != want {
		return Accession{}, refuse(RefusedCheckCharacter, raw,
			"%q does not check out: the check character should be %q, not %q. A character was misread or mistyped — do not guess which, read the number off the tube again",
			cleaned, string(want), string(claimed))
	}

	year, _ := strconv.Atoi(digits[:2])
	serial, _ := strconv.Atoi(digits[2:])
	if serial < 1 {
		return Accession{}, refuse(RefusedUnreadable, raw,
			"%q has serial zero, which no tube is given", cleaned)
	}
	return Accession{
		Text:   fmt.Sprintf("%s-%02d-%0*d-%c", prefix, year, AccessionSerialDigits, serial, want),
		Prefix: prefix,
		Year:   year,
		Serial: serial,
		Check:  string(want),
	}, nil
}
