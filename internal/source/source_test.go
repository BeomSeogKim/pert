package source

import "testing"

func TestAt(t *testing.T) {
	f := &File{Path: "app/src/bad.pert", Bytes: []byte("const n: usize = false;\n\tx é y\r\nz")}
	cases := []struct {
		off  int
		want string
	}{
		{0, "app/src/bad.pert:1:1"},
		{17, "app/src/bad.pert:1:18"}, // the example of document 13
		{24, "app/src/bad.pert:2:1"},
		{25, "app/src/bad.pert:2:2"}, // after a tab, which counts as one
		{29, "app/src/bad.pert:2:5"}, // é is two bytes and one scalar
		{33, "app/src/bad.pert:3:1"}, // CRLF ends the line
	}
	for _, c := range cases {
		if got := (Span{File: f, Start: c.off}).At(); got != c.want {
			t.Errorf("offset %d: got %s, want %s", c.off, got, c.want)
		}
	}
}
