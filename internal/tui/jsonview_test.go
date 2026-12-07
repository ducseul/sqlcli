package tui

import "testing"

func TestLooksJSON(t *testing.T) {
	cases := map[string]bool{
		`{"a":1}`:   true,
		` [1, 2] `:  true,
		`1`:         false,
		`"text"`:    false,
		`{bad json`: false,
		``:          false,
		`hello`:     false,
	}
	for in, want := range cases {
		if got := looksJSON(in); got != want {
			t.Errorf("looksJSON(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestJSONView(t *testing.T) {
	in := `{"a": 1, "b": [true, null]}`
	if got := jsonView(in, 'd'); got != in {
		t.Errorf("default changed the value: %q", got)
	}
	wantB := "{\n  \"a\": 1,\n  \"b\": [\n    true,\n    null\n  ]\n}"
	if got := jsonView(in, 'b'); got != wantB {
		t.Errorf("beautiful = %q, want %q", got, wantB)
	}
	wantM := `{"a":1,"b":[true,null]}`
	if got := jsonView(wantB, 'm'); got != wantM {
		t.Errorf("minify = %q, want %q", got, wantM)
	}
}
