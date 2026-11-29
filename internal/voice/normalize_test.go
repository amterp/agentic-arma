package voice

import (
	"slices"
	"testing"
)

func TestNormalizeEnglish(t *testing.T) {
	cases := []struct {
		text, spoken string
		unspoken     []string
	}{
		{"Contact left, 200 meters!", "Contact left, two hundred meters!", nil},
		{"Move to grid 047 132.", "Move to grid zero four seven one hundred thirty two.", nil},
		{"Hold at 12345.", "Hold at one two three four five.", nil},
		{"Wind 0.5, then -2.25.", "Wind zero point five, then minus two point two five.", nil},
		{"Range 1,200 meters.", "Range one thousand two hundred meters.", nil},
		{"The 1st, 2nd, 3rd, 11th, 22nd and 40th.", "The first, second, third, eleventh, twenty second and fortieth.", nil},
		{"Temperature -5.", "Temperature minus five.", nil},
		{"Bravo 2, over.", "Bravo two, over.", nil},
		{"9999 and 10000", "nine thousand nine hundred ninety nine and one zero zero zero zero", nil},
		{"Two AK-47 at 200m, 08:30.", "Two AK-47 at 200m, 08:30.", []string{"AK-47", "200m", "08:30"}},
		{"The 2th squad.", "The 2th squad.", []string{"2th"}},
		{"No numbers here.", "No numbers here.", nil},
		{"A 50Ω load, la 1ère, ٢ hours.", "A 50Ω load, la 1ère, ٢ hours.", []string{"50Ω", "1ère", "٢"}},
	}
	for _, c := range cases {
		spoken, unspoken := NormalizeEnglish(c.text)
		if spoken != c.spoken || !slices.Equal(unspoken, c.unspoken) {
			t.Errorf("NormalizeEnglish(%q) = %q, %q; want %q, %q", c.text, spoken, unspoken, c.spoken, c.unspoken)
		}
	}
}

func TestCardinal(t *testing.T) {
	cases := map[int]string{
		0: "zero", 13: "thirteen", 20: "twenty", 21: "twenty one", 100: "one hundred",
		105: "one hundred five", 1000: "one thousand", 1001: "one thousand one",
		1_200_000: "one million two hundred thousand",
	}
	for value, want := range cases {
		if got := cardinal(value); got != want {
			t.Errorf("cardinal(%d) = %q, want %q", value, got, want)
		}
	}
}
