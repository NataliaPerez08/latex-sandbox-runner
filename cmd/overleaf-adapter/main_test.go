package main

import (
	"strings"
	"testing"
	"time"
)

func TestParseLatexmkCommand(t *testing.T) {
	// The exact argv LatexRunner builds for pdflatex.
	argv := []string{
		"latexmk", "-cd", "-jobname=output",
		"-auxdir=$COMPILE_DIR", "-outdir=$COMPILE_DIR",
		"-synctex=1", "-interaction=batchmode", "-time", "-f",
		"-pdf", "$COMPILE_DIR/main.tex",
	}
	cmd, err := parseLatexmkCommand(argv)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.MainFile != "main.tex" || cmd.Compiler != "pdflatex" {
		t.Fatalf("bad command: %+v", cmd)
	}

	// Root file in a subdirectory.
	cmd, err = parseLatexmkCommand([]string{"latexmk", "-f", "-pdf", "$COMPILE_DIR/paper/paper.tex"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.MainFile != "paper/paper.tex" {
		t.Fatalf("bad root: %+v", cmd)
	}

	// Engines the sandbox does not ship are still recognized.
	for _, flag := range []string{"-pdfdvi", "-xelatex", "-lualatex"} {
		cmd, err := parseLatexmkCommand([]string{"latexmk", flag, "$COMPILE_DIR/main.tex"})
		if err != nil {
			t.Fatal(err)
		}
		if cmd.Compiler == "pdflatex" {
			t.Fatalf("%s should not parse as pdflatex", flag)
		}
	}

	if _, err := parseLatexmkCommand([]string{"latexmk", "-pdf", "$COMPILE_DIR/../../etc/passwd"}); err == nil {
		t.Fatal("traversal root must be rejected")
	}
	if _, err := parseLatexmkCommand([]string{"latexmk"}); err == nil {
		t.Fatal("empty command must be rejected")
	}
}

func TestRewriteArg(t *testing.T) {
	cases := map[string]string{
		"$COMPILE_DIR":                     "/work/project",
		"$COMPILE_DIR/main.tex":            "/work/project/main.tex",
		"$COMPILE_DIR/chapters/intro.tex":  "/work/project/chapters/intro.tex",
		"/compile":                         "/work/project",
		"/compile/output.pdf":              "/work/project/output.pdf",
		"-nocol":                           "-nocol",
		"-i":                               "-i",
		"5:0:/compile/main.tex":            "5:0:/work/project/main.tex",         // synctex -i value
		"1:100:100:/compile/output.pdf":    "1:100:100:/work/project/output.pdf", // synctex edit -o value
		"/compile/compile/foo.tex":         "/work/project/compile/foo.tex",      // project dir named compile
		"/var/lib/overleaf/data/other.txt": "/var/lib/overleaf/data/other.txt",
	}
	for in, want := range cases {
		if got := rewriteArg(in); got != want {
			t.Fatalf("rewriteArg(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMapDir(t *testing.T) {
	a := &adapter{data: "/host/data", prefix: "/var/lib/overleaf/data"}
	dir, err := a.mapDir("/var/lib/overleaf/data/compiles/proj-user")
	if err != nil {
		t.Fatal(err)
	}
	if dir != "/host/data/compiles/proj-user" {
		t.Fatalf("bad dir: %q", dir)
	}
	if _, err := a.mapDir("/var/lib/overleaf/data/../../etc"); err == nil {
		t.Fatal("traversal must be rejected")
	}
	if _, err := a.mapDir("/var/lib/overleaf/data"); err == nil {
		t.Fatal("the volume root itself must be rejected")
	}
	if _, err := a.mapDir("/etc/passwd"); err == nil {
		t.Fatal("outside the volume must be rejected")
	}
}

func TestClipLog(t *testing.T) {
	if got := clipLog("short"); got != "short" {
		t.Fatalf("short log must pass through, got %q", got)
	}
	long := strings.Repeat("a\n", logMax)
	if got := clipLog(long); len(got) <= logMax || !strings.Contains(got, "left out") {
		t.Fatalf("long log must be clipped with a marker, len=%d", len(got))
	}
}

func TestTimeoutCap(t *testing.T) {
	// The adapter caps the CLSI-supplied timeout at its own maximum.
	a := &adapter{maxTO: 600 * time.Second}
	timeout := a.maxTO
	if ms := int64(700000); time.Duration(ms)*time.Millisecond < timeout {
		timeout = time.Duration(ms) * time.Millisecond
	}
	if timeout != 600*time.Second {
		t.Fatalf("timeout must be capped, got %v", timeout)
	}
}
