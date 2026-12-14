package catalog

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		model  string
		vendor string
		price  string
		input  float64
	}{
		{"doubao-seed-2.1-pro", "volcengine-ark", "doubao-seed-2.1-pro", 6},
		{"doubao-seed-2-1-pro-260115", "volcengine-ark", "doubao-seed-2.1-pro", 6},
		{"Doubao-Seed-2.0-lite", "volcengine-ark", "doubao-seed-2.0-lite", 0.6},
		{"volcengine/deepseek-v4-pro", "volcengine-ark", "deepseek-v4-pro", 9},
		{"deepseek-v4-flash", "volcengine-ark", "deepseek-v4-flash", 3},
		{"mimo-v2.6-pro", "xiaomi-mimo", "mimo-v2.6-pro", 3},
		{"mimo-v2.6-flash", "xiaomi-mimo", "mimo-v2.6-flash", 1},
		{"deepseek-chat", "", "", 0},
		{"ep-20250101xxxxxx", "", "", 0},
		{"", "", "", 0},
	}
	for _, tc := range cases {
		m := Match(tc.model)
		if tc.price == "" {
			if m != nil {
				t.Errorf("%s: unexpected match %s", tc.model, m.Model)
			}
			continue
		}
		if m == nil || m.VendorID != tc.vendor || m.Model != tc.price || m.Input != tc.input {
			t.Errorf("%s: got %+v, want %s/%s/%v", tc.model, m, tc.vendor, tc.price, tc.input)
		}
	}
}
