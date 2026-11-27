package runner

import "testing"

func TestValidRootFile(t *testing.T) {
	for _, ok := range []string{"main.tex", "paper/paper.tex", "a/b/c.tex"} {
		if !ValidRootFile(ok) {
			t.Fatalf("%q must be valid", ok)
		}
	}
	for _, bad := range []string{"", "..", "../x.tex", "/abs.tex", "-flag.tex", "a/-b.tex", "a//b.tex", "a\\..\\x"} {
		if ValidRootFile(bad) {
			t.Fatalf("%q must be invalid", bad)
		}
	}
}
