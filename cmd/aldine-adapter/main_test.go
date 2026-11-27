package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseErrors(t *testing.T) {
	// Compile dir is paper/ (root paper/paper.tex): log paths are relative to it.
	log := "preamble\n./paper.tex:5: Undefined control sequence.\nl.5 \\BadMacro\n../shared/macros.tex:12: LaTeX Error: File `x' not found.\n./paper.tex:5: Undefined control sequence.\n"
	errs := parseErrors(log, "/data/proj", "paper")
	if len(errs) != 2 {
		t.Fatalf("expected 2 deduped errors, got %d: %v", len(errs), errs)
	}
	if errs[0]["file"] != "paper/paper.tex" || errs[0]["line"] != 5 || errs[0]["message"] != "Undefined control sequence." {
		t.Fatalf("bad first error: %v", errs[0])
	}
	if errs[1]["file"] != "shared/macros.tex" || errs[1]["line"] != 12 {
		t.Fatalf("bad second error: %v", errs[1])
	}
	if parseErrors("nothing here", "/d", ".") == nil {
		t.Fatal("errors must serialize as [], not null")
	}
}

func TestParseRecords(t *testing.T) {
	out := "SyncTeX result on\nPage:1\nx:100\ny:50\nInput:paper/paper.tex\nLine:3\nColumn:0\nPage:2\nInput:/usr/share/texlive/texmf-dist/tex/.../article.cls\n"
	// One record per Page/Input header, like Aldine's parser.
	recs := parseRecords(out)
	if len(recs) != 4 {
		t.Fatalf("expected 4 records, got %d: %v", len(recs), recs)
	}
	if recs[0]["page"] != 1 || recs[0]["x"] != 100 || recs[0]["y"] != 50 {
		t.Fatalf("bad page record: %v", recs[0])
	}
	if recs[1]["input"] != "paper/paper.tex" || recs[1]["line"] != 3 || recs[1]["column"] != 0 {
		t.Fatalf("bad input record: %v", recs[1])
	}
	if recs[3]["input"] != "/usr/share/texlive/texmf-dist/tex/.../article.cls" {
		t.Fatalf("absolute installed files keep their path: %v", recs[3])
	}
}

func TestClipLog(t *testing.T) {
	if got := clipLog(strings.Repeat("a", 100)); len(got) != 100 {
		t.Fatal("short log must pass through")
	}
	head := strings.Repeat("h\n", 60_000)
	tail := strings.Repeat("t\n", 60_000)
	got := clipLog(head + tail)
	if !strings.Contains(got, "of the log left out") {
		t.Fatal("long log must be clipped with a marker")
	}
	if len(got) >= len(head+tail) || !strings.HasPrefix(got, "h\n") || !strings.HasSuffix(got, "t\n") {
		t.Fatalf("clip must keep head and tail, got %d bytes", len(got))
	}
}

func TestSnapshotProject(t *testing.T) {
	src := t.TempDir()
	for _, d := range []string{"paper", "shared", ".git", ".aldine-out"} {
		os.MkdirAll(filepath.Join(src, d), 0o700)
	}
	os.WriteFile(filepath.Join(src, "paper", "paper.tex"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(src, "shared", "macros.tex"), []byte("y"), 0o600)
	os.WriteFile(filepath.Join(src, ".git", "config"), []byte("z"), 0o600)
	os.WriteFile(filepath.Join(src, ".aldine-out", "old.pdf"), []byte("w"), 0o600)
	dst := t.TempDir()
	if err := snapshotProject(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join("paper", "paper.tex"), filepath.Join("shared", "macros.tex")} {
		if _, err := os.Stat(filepath.Join(dst, f)); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
	for _, f := range []string{".git", ".aldine-out"} {
		if _, err := os.Stat(filepath.Join(dst, f)); err == nil {
			t.Fatalf("%s must be excluded", f)
		}
	}
}
