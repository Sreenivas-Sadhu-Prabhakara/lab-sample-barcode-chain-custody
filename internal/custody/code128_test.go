package custody

import (
	"strings"
	"testing"
)

// What is actually verified about this encoder, and what is not.
//
// VERIFIED HERE:
//
//   - The symbol character table satisfies every structural rule of Code 128
//     that can be checked without the table: six elements and eleven modules
//     for a data or start character, seven and thirteen for the stop
//     character, every element one to four modules, an even number of bar
//     modules in every character, and no two characters sharing a pattern.
//     A single mistyped digit anywhere in the 107 rows fails this.
//   - Five patterns stated in the specification's own prose and reproduced
//     everywhere Code 128 is described — the three start characters, the stop
//     character, and the pattern for value 0 — come out of the table byte for
//     byte.
//   - The modulo-103 check character matches values computed outside this
//     program, from the published rule, for payloads including one worked by
//     hand in the comment below.
//   - A complete symbol, start to stop, matches a module string computed
//     outside this program.
//   - Everything the encoder produces is read back correctly by a decoder, and
//     a symbol with one module flipped is refused rather than misread.
//
// NOT VERIFIED, and not claimed anywhere in this repository: that a physical
// barcode scanner reads a label printed from this tool. We have no scanner to
// test against. If you are about to rely on these labels, print one and scan
// it with the reader you actually own before you rely on it — which you should
// do with any label stock and any printer anyway.

func TestCode128TableSelfCheck(t *testing.T) {
	if err := Code128TableSelfCheck(); err != nil {
		t.Fatalf("the Code 128 symbol table is wrong: %v", err)
	}
}

func TestCode128AnchorPatterns(t *testing.T) {
	// These five are given in the specification's description of the
	// symbology and are reproduced in every account of it. They are the
	// anchors that catch the table being shifted by a row.
	cases := []struct {
		value int
		name  string
		want  string
	}{
		{0, "value 0 (space in Set B)", "11011001100"},
		{103, "start A", "11010000100"},
		{104, "start B", "11010010000"},
		{105, "start C", "11010011100"},
		{106, "stop", "1100011101011"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := code128Modules(c.value); got != c.want {
				t.Errorf("symbol character %d is %s, want %s", c.value, got, c.want)
			}
		})
	}
}

func TestCode128SetBValue(t *testing.T) {
	cases := []struct {
		in   rune
		want int
		ok   bool
	}{
		{' ', 0, true},
		{'0', 16, true},
		{'9', 25, true},
		{'A', 33, true},
		{'Z', 58, true},
		{'a', 65, true},
		{'~', 94, true},
		{'*', 10, true},
		{'-', 13, true},
		{'\n', 0, false},
		{'\t', 0, false},
		{127, 0, false},
		{'é', 0, false},
	}
	for _, c := range cases {
		got, err := Code128SetBValue(c.in)
		if c.ok && err != nil {
			t.Errorf("Code128SetBValue(%q) refused: %v", c.in, err)
			continue
		}
		if !c.ok {
			if err == nil {
				t.Errorf("Code128SetBValue(%q) should be refused; a character Set B cannot carry must not be silently mapped to one it can", c.in)
			}
			continue
		}
		if got != c.want {
			t.Errorf("Code128SetBValue(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestCode128CheckAgainstIndependentlyComputedValues(t *testing.T) {
	// Each of these was computed outside this program from the published
	// rule: start value 104, plus each data character's value multiplied by
	// its one-based position, modulo 103.
	//
	// "A" worked in full: 'A' is ASCII 65, so its Set B value is 65 − 32 = 33.
	//   104 + (1 × 33) = 137; 137 mod 103 = 34.
	//
	// "HELLO" worked in full: H=40, E=37, L=44, L=44, O=47.
	//   104 + 40 + (2×37) + (3×44) + (4×44) + (5×47)
	//   = 104 + 40 + 74 + 132 + 176 + 235 = 761; 761 mod 103 = 40.
	cases := []struct {
		text string
		want int
	}{
		{"A", 34},
		{"0", 17},
		{"HELLO", 40},
		{"Wikipedia", 88},
		{"SVL26000137H", 32},
		{"LAB26000001", 89},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			got, err := Code128Check(c.text)
			if err != nil {
				t.Fatalf("Code128Check(%q): %v", c.text, err)
			}
			if got != c.want {
				t.Errorf("Code128Check(%q) = %d, want %d — a wrong check character does not make a slightly wrong barcode, it makes one a scanner refuses or misreads", c.text, got, c.want)
			}
		})
	}
}

func TestCode128FullSymbolAgainstIndependentlyComputedModules(t *testing.T) {
	// Computed outside this program: start B, the data character, the check
	// character and the stop character, each expanded from its element
	// widths.
	cases := []struct {
		text string
		want string
	}{
		{"A", "1101001000010100011000100010110001100011101011"},
		{"0", "1101001000010011101100100111001101100011101011"},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			got, err := Code128Pattern(c.text)
			if err != nil {
				t.Fatalf("Code128Pattern(%q): %v", c.text, err)
			}
			if got != c.want {
				t.Errorf("Code128Pattern(%q)\n got %s\nwant %s", c.text, got, c.want)
			}
		})
	}
}

func TestCode128PatternLengthFollowsTheSymbolCount(t *testing.T) {
	// Every symbol is start + data + check + stop: eleven modules each except
	// the stop character's thirteen.
	for _, text := range []string{"A", "AB", "SVL26000137H", strings.Repeat("X", 40)} {
		pattern, err := Code128Pattern(text)
		if err != nil {
			t.Fatalf("Code128Pattern(%q): %v", text, err)
		}
		want := (len(text)+2)*11 + 13
		if len(pattern) != want {
			t.Errorf("Code128Pattern(%q) is %d modules, want %d", text, len(pattern), want)
		}
		if pattern[0] != '1' || pattern[len(pattern)-1] != '1' {
			t.Errorf("Code128Pattern(%q) must start and end with a bar module", text)
		}
	}
}

func TestCode128RoundTrips(t *testing.T) {
	for _, text := range []string{
		"A", "0", "HELLO", "SVL26000137H", "LAB26000001", "ab~ 123", "*", "QWERTY-26-000001-X",
	} {
		pattern, err := Code128Pattern(text)
		if err != nil {
			t.Fatalf("Code128Pattern(%q): %v", text, err)
		}
		got, err := Code128Decode(pattern)
		if err != nil {
			t.Fatalf("Code128Decode of %q: %v", text, err)
		}
		if got != text {
			t.Errorf("round trip of %q came back as %q", text, got)
		}
	}
}

func TestCode128DecodeRefusesDamagedSymbols(t *testing.T) {
	good, err := Code128Pattern("SVL26000137H")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("one module flipped", func(t *testing.T) {
		// Flip a module in the middle of the data. The symbol can no longer
		// match any character, or matches a different one and fails the check
		// character. Either way it must be refused, never read.
		flipped := []byte(good)
		if flipped[30] == '1' {
			flipped[30] = '0'
		} else {
			flipped[30] = '1'
		}
		if text, err := Code128Decode(string(flipped)); err == nil {
			t.Fatalf("a damaged symbol decoded to %q instead of being refused", text)
		}
	})

	t.Run("check character replaced", func(t *testing.T) {
		// Swap the check character for the pattern of value 0. The data is
		// intact, so this is exactly the failure a wrong check character
		// causes, and it must be caught.
		head := good[:len(good)-11-13]
		broken := head + code128Modules(0) + code128Modules(Code128Stop)
		_, err := Code128Decode(broken)
		if err == nil {
			t.Fatal("a symbol with the wrong check character must be refused")
		}
		if !strings.Contains(err.Error(), "check character") {
			t.Errorf("the refusal should name the check character, got %q", err.Error())
		}
	})

	t.Run("no stop character", func(t *testing.T) {
		if _, err := Code128Decode(good[:len(good)-13]); err == nil {
			t.Fatal("a symbol with no stop character must be refused")
		}
	})

	t.Run("wrong start character", func(t *testing.T) {
		broken := code128Modules(Code128StartB-1) + good[11:]
		if _, err := Code128Decode(broken); err == nil {
			t.Fatal("a symbol that does not start with start B must be refused")
		}
	})

	t.Run("not a whole number of characters", func(t *testing.T) {
		if _, err := Code128Decode("1101" + good); err == nil {
			t.Fatal("a pattern that is not a whole number of symbol characters must be refused")
		}
	})

	t.Run("empty", func(t *testing.T) {
		if _, err := Code128Decode(""); err == nil {
			t.Fatal("an empty pattern must be refused")
		}
	})
}

func TestCode128RefusesWhatItCannotEncode(t *testing.T) {
	for _, text := range []string{"", "line\nbreak", "tab\there", "naïve", "\x00"} {
		if _, err := Code128Pattern(text); err == nil {
			t.Errorf("Code128Pattern(%q) should be refused rather than encoded as something else", text)
		}
	}
}

func TestCode128DecodeRefusesEveryCharacterSetButB(t *testing.T) {
	// A symbol that opens in Set A or Set C is a valid barcode this tool does
	// not read. It must say so rather than return the bytes it happens to
	// find.
	for _, start := range []int{103, 105} {
		pattern := code128Modules(start) + code128Modules(33) + code128Modules(0) + code128Modules(Code128Stop)
		if _, err := Code128Decode(pattern); err == nil {
			t.Errorf("a symbol starting with character %d must be refused, not guessed at", start)
		}
	}
}
