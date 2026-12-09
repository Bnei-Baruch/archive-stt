package recorded

import "testing"

func TestDate(t *testing.T) {
	for name, want := range map[string]string{
		"בעל הסולם. תע״ס (מוקלט מתאריך 2.11.2023)": "2023-11-02",
		"שיעור (מוקלט מתאריך 15/03/24)":            "2024-03-15",
		"מוקלט מתאריך  7.1.2022":                   "2022-01-07",
		"בעל הסולם. מתן תורה":                      "",
		"מוקלט מתאריך 40.1.2022":                   "",
	} {
		got, ok := Date(name)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", name, got, ok, want)
		}
	}
}
