package voice

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	decimalNumber = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	groupedNumber = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)
	ordinalNumber = regexp.MustCompile(`^([0-9]+)(st|nd|rd|th)$`)
	plainNumber   = regexp.MustCompile(`^[0-9]+$`)
)

var (
	ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
		"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
	tens          = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
	ordinalWords  = map[string]string{"one": "first", "two": "second", "three": "third", "five": "fifth", "eight": "eighth", "nine": "ninth", "twelve": "twelfth"}
	maxCardinal   = 999_999_999
	maxPlainDigit = 4
)

// NormalizeEnglish spells out the numbers in an English line, so an engine
// whose lexicon holds only words can say it. A token that mixes digits with
// letters or other symbols ("200m", "AK-47", "08:30") has more than one
// reading, so it is not guessed: it comes back in unspoken, and the author
// writes the line's spoken form.
func NormalizeEnglish(text string) (spoken string, unspoken []string) {
	fields := strings.Fields(text)
	for i, field := range fields {
		start := strings.IndexFunc(field, isTokenRune)
		if start < 0 {
			continue
		}
		last := strings.LastIndexFunc(field, isTokenRune)
		_, width := utf8.DecodeRuneInString(field[last:])
		end := last + width
		core := field[start:end]
		words, ok := numberWords(core)
		switch {
		case ok:
			prefix := field[:start]
			if strings.HasSuffix(prefix, "-") {
				prefix, words = strings.TrimSuffix(prefix, "-"), "minus "+words
			}
			fields[i] = prefix + words + field[end:]
		case strings.ContainsFunc(core, unicode.IsDigit):
			unspoken = append(unspoken, core)
		}
	}
	return strings.Join(fields, " "), unspoken
}

func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// numberWords reads one token that is entirely a number, by the rules in the
// order they are tried.
func numberWords(core string) (string, bool) {
	switch {
	case decimalNumber.MatchString(core):
		whole, fraction, _ := strings.Cut(core, ".")
		return cardinalOrDigits(whole) + " point " + digits(fraction), true
	case groupedNumber.MatchString(core):
		value, ok := parseUnsigned(strings.ReplaceAll(core, ",", ""))
		if !ok || value > maxCardinal {
			return "", false
		}
		return cardinal(value), true
	case ordinalNumber.MatchString(core):
		match := ordinalNumber.FindStringSubmatch(core)
		value, ok := parseUnsigned(match[1])
		if !ok || value > maxCardinal || !ordinalSuffixFits(value, match[2]) {
			return "", false
		}
		return ordinal(cardinal(value)), true
	case plainNumber.MatchString(core):
		return cardinalOrDigits(core), true
	}
	return "", false
}

// cardinalOrDigits reads "047" and "12345" digit by digit, as grids and
// frequencies are read aloud, and other numbers as words.
func cardinalOrDigits(number string) string {
	if (len(number) > 1 && number[0] == '0') || len(number) > maxPlainDigit {
		return digits(number)
	}
	value, _ := parseUnsigned(number)
	return cardinal(value)
}

func digits(number string) string {
	words := make([]string, 0, len(number))
	for _, digit := range number {
		words = append(words, ones[digit-'0'])
	}
	return strings.Join(words, " ")
}

func parseUnsigned(number string) (int, bool) {
	if number == "" || len(number) > 10 {
		return 0, false
	}
	value := 0
	for _, digit := range number {
		value = value*10 + int(digit-'0')
	}
	return value, true
}

func cardinal(value int) string {
	switch {
	case value < 20:
		return ones[value]
	case value < 100:
		if value%10 == 0 {
			return tens[value/10]
		}
		return tens[value/10] + " " + ones[value%10]
	case value < 1000:
		return joinScale(value/100, "hundred", value%100)
	case value < 1_000_000:
		return joinScale(value/1000, "thousand", value%1000)
	default:
		return joinScale(value/1_000_000, "million", value%1_000_000)
	}
}

func joinScale(count int, scale string, rest int) string {
	words := cardinal(count) + " " + scale
	if rest > 0 {
		words += " " + cardinal(rest)
	}
	return words
}

// ordinal turns the last word of a cardinal into its ordinal form.
func ordinal(words string) string {
	before, last := "", words
	if i := strings.LastIndexByte(words, ' '); i >= 0 {
		before, last = words[:i+1], words[i+1:]
	}
	switch {
	case ordinalWords[last] != "":
		last = ordinalWords[last]
	case strings.HasSuffix(last, "y"):
		last = strings.TrimSuffix(last, "y") + "ieth"
	default:
		last += "th"
	}
	return before + last
}

func ordinalSuffixFits(value int, suffix string) bool {
	want := "th"
	if value%100 < 11 || value%100 > 13 {
		switch value % 10 {
		case 1:
			want = "st"
		case 2:
			want = "nd"
		case 3:
			want = "rd"
		}
	}
	return suffix == want
}
