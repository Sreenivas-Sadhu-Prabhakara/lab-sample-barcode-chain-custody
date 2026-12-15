package custody

import (
	"fmt"
	"strings"
)

// Code 128, Code Set B, implemented here with nothing outside the Go standard
// library. A barcode on a blood tube is not decoration: if the check character
// is wrong the symbol scans as something else or does not scan at all, and a
// sample with an unreadable label is a sample somebody will identify by hand.
// So the encoder is written out in full rather than approximated.
//
// What is implemented, precisely:
//
//   - Code Set B only. Every character of the payload is a printable ASCII
//     character in the range 32..126, which is exactly the range Set B carries
//     as data. There is no Set A, no Set C, no shift and no function
//     character. An all-digit payload would be half the width in Set C; this
//     tool never generates an all-digit payload, so that compression is not
//     worth the code it would cost.
//   - The symbol character table of 107 patterns, each given as six element
//     widths (bar, space, bar, space, bar, space) in modules, and the
//     seven-element stop pattern.
//   - The modulo-103 symbol check character: the start character's value plus
//     each data character's value multiplied by its position, counting the
//     first data character as position 1.
//   - Quiet zones of ten modules each side, which BarcodeSVG adds.
//
// What has NOT been done, and is stated here and in the README rather than
// implied away: this encoder has not been tested against a physical barcode
// scanner, and no claim of scanner compatibility is made on that basis. What
// has been verified is in code128_test.go — see Code128TableSelfCheck.
const (
	// Code128StartB is the symbol character value that opens a Set B symbol.
	Code128StartB = 104
	// Code128Stop is the symbol character value that closes every symbol.
	Code128Stop = 106
	// Code128Modulus is the modulus of the symbol check character.
	Code128Modulus = 103
	// Code128QuietModules is the quiet zone each side, in modules. The
	// specification requires at least ten.
	Code128QuietModules = 10
)

// code128Widths holds the element widths of every Code 128 symbol character,
// indexed by its value. Values 0..105 have six elements totalling eleven
// modules; value 106, the stop character, has seven totalling thirteen.
// Elements alternate bar, space, bar, space and so on, starting with a bar.
var code128Widths = [107]string{
	"212222", "222122", "222221", "121223", "121322", "131222", "122213", "122312",
	"132212", "221213", "221312", "231212", "112232", "122132", "122231", "113222",
	"123122", "123221", "223211", "221132", "221231", "213212", "223112", "312131",
	"311222", "321122", "321221", "312212", "322112", "322211", "212123", "212321",
	"232121", "111323", "131123", "131321", "112313", "132113", "132311", "211313",
	"231113", "231311", "112133", "112331", "132131", "113123", "113321", "133121",
	"313121", "211331", "231131", "213113", "213311", "213131", "311123", "311321",
	"331121", "312113", "312311", "332111", "314111", "221411", "431111", "111224",
	"111422", "121124", "121421", "141122", "141221", "112214", "112412", "122114",
	"122411", "142112", "142211", "241211", "221114", "413111", "241112", "134111",
	"111242", "121142", "121241", "114212", "124112", "124211", "411212", "421112",
	"421211", "212141", "214121", "412121", "111143", "111341", "131141", "114113",
	"114311", "411113", "411311", "113141", "114131", "311141", "411131",
	"211412",  // 103, start A
	"211214",  // 104, start B
	"211232",  // 105, start C
	"2331112", // 106, stop
}

// Code128SetBValue is the symbol character value of one payload character in
// Code Set B. Set B carries printable ASCII 32..126 as values 0..94; every
// value above 94 is a shift or function character and is not data, so a
// character outside that range is refused rather than mapped to something.
func Code128SetBValue(r rune) (int, error) {
	if r < 32 || r > 126 {
		return 0, fmt.Errorf("%q cannot go in a Code 128 Set B barcode: only printable ASCII 32 to 126 can", r)
	}
	return int(r) - 32, nil
}

// Code128Values turns a payload into the symbol character values that carry
// it, without the start, check or stop characters.
func Code128Values(text string) ([]int, error) {
	if text == "" {
		return nil, errRefusal("a barcode needs something to encode; this payload is empty")
	}
	out := make([]int, 0, len(text))
	for _, r := range text {
		v, err := Code128SetBValue(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Code128Check is the modulo-103 symbol check character value for a Set B
// payload: the start character's value, plus each data character's value
// multiplied by its one-based position, taken modulo 103.
//
// This is the character that makes a Code 128 symbol self-checking. Getting it
// wrong does not produce a slightly wrong barcode; it produces one a scanner
// rejects, or — worse — one it reads as a different string.
func Code128Check(text string) (int, error) {
	values, err := Code128Values(text)
	if err != nil {
		return 0, err
	}
	sum := Code128StartB
	for i, v := range values {
		sum += (i + 1) * v
	}
	return sum % Code128Modulus, nil
}

// Code128Symbols is the full sequence of symbol character values for a
// payload: start B, the data, the check character, stop.
func Code128Symbols(text string) ([]int, error) {
	values, err := Code128Values(text)
	if err != nil {
		return nil, err
	}
	check, err := Code128Check(text)
	if err != nil {
		return nil, err
	}
	out := make([]int, 0, len(values)+3)
	out = append(out, Code128StartB)
	out = append(out, values...)
	out = append(out, check, Code128Stop)
	return out, nil
}

// code128Modules expands one symbol character's widths into modules, "1" for a
// bar module and "0" for a space module, starting with a bar.
func code128Modules(value int) string {
	widths := code128Widths[value]
	var b strings.Builder
	for i := 0; i < len(widths); i++ {
		module := "0"
		if i%2 == 0 {
			module = "1"
		}
		b.WriteString(strings.Repeat(module, int(widths[i]-'0')))
	}
	return b.String()
}

// Code128Pattern is the whole symbol as a string of modules — "1" a bar
// module, "0" a space module — from the first module of the start character to
// the last module of the stop character. Quiet zones are not included; the
// renderer adds them.
func Code128Pattern(text string) (string, error) {
	symbols, err := Code128Symbols(text)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, v := range symbols {
		b.WriteString(code128Modules(v))
	}
	return b.String(), nil
}

// code128ValueOfPattern looks a module pattern back up in the table. It is the
// reverse of code128Modules and exists for Code128Decode.
func code128ValueOfPattern(pattern string) (int, bool) {
	for value := range code128Widths {
		if code128Modules(value) == pattern {
			return value, true
		}
	}
	return 0, false
}

// Code128Decode reads a module pattern back to the payload it carries, and
// refuses anything that is not a well-formed Set B symbol: a wrong start
// character, an unknown symbol character, a check character that does not
// agree with the data, or a missing stop.
//
// It is here so the encoder is tested against something that reads barcodes
// rather than only against itself, and so a label that has been stored and
// loaded can be proved to still say what it said. It decodes Set B only.
func Code128Decode(pattern string) (string, error) {
	stop := code128Modules(Code128Stop)
	if !strings.HasSuffix(pattern, stop) {
		return "", errRefusal("this is not a Code 128 symbol: it does not end with the stop character")
	}
	body := strings.TrimSuffix(pattern, stop)
	if len(body)%11 != 0 || len(body) < 22 {
		return "", errRefusal(fmt.Sprintf("this is not a Code 128 symbol: %d modules before the stop character is not a whole number of symbol characters", len(body)))
	}

	values := make([]int, 0, len(body)/11)
	for i := 0; i < len(body); i += 11 {
		v, ok := code128ValueOfPattern(body[i : i+11])
		if !ok {
			return "", errRefusal(fmt.Sprintf("this is not a Code 128 symbol: the bars at module %d match no symbol character", i))
		}
		values = append(values, v)
	}
	if values[0] != Code128StartB {
		return "", errRefusal("this tool reads Code Set B only, and this symbol does not start with the Set B start character")
	}

	data := values[1 : len(values)-1]
	claimed := values[len(values)-1]
	var b strings.Builder
	for _, v := range data {
		if v > 94 {
			return "", errRefusal("this symbol carries a shift or function character, which this tool does not read")
		}
		b.WriteRune(rune(v + 32))
	}
	text := b.String()
	want, err := Code128Check(text)
	if err != nil {
		return "", err
	}
	if claimed != want {
		return "", errRefusal(fmt.Sprintf("the check character is %d but the data works out to %d, so this symbol is damaged or was not made by this tool", claimed, want))
	}
	return text, nil
}

// Code128TableSelfCheck verifies the symbol character table against the
// structural rules of Code 128 that can be checked without the table itself: a
// data or start character is six elements and eleven modules, the stop
// character is seven elements and thirteen, every element is one to four
// modules wide, the bar modules of every character total an even number, and
// no two characters share a pattern.
//
// It runs as a test. It is exported so a lab that wants to satisfy itself the
// table has not been mangled can run it from its own code too.
func Code128TableSelfCheck() error {
	seen := make(map[string]int, len(code128Widths))
	for value, widths := range code128Widths {
		wantElements, wantModules := 6, 11
		if value == Code128Stop {
			wantElements, wantModules = 7, 13
		}
		if len(widths) != wantElements {
			return fmt.Errorf("symbol character %d has %d elements, not %d", value, len(widths), wantElements)
		}
		total, bars := 0, 0
		for i := 0; i < len(widths); i++ {
			w := int(widths[i] - '0')
			if w < 1 || w > 4 {
				return fmt.Errorf("symbol character %d has an element %d modules wide; Code 128 elements are one to four", value, w)
			}
			total += w
			if i%2 == 0 {
				bars += w
			}
		}
		if total != wantModules {
			return fmt.Errorf("symbol character %d is %d modules wide, not %d", value, total, wantModules)
		}
		if bars%2 != 0 {
			return fmt.Errorf("symbol character %d has %d bar modules; every Code 128 character has an even number", value, bars)
		}
		pattern := code128Modules(value)
		if other, clash := seen[pattern]; clash {
			return fmt.Errorf("symbol characters %d and %d have the same pattern %s", other, value, pattern)
		}
		seen[pattern] = value
	}
	return nil
}
