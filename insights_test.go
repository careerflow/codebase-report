package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCobolCommentsAreCounted(t *testing.T) {
	fi := &FileInfo{}
	src := "       IDENTIFICATION DIVISION.\n      * a comment\n      *> another\n\n       PROGRAM-ID. DEMO.\n"
	// Real fixed-format comments have * in column 7; after trimming they start with *.
	l := detectLang("claims.cbl")
	if l.Name != "COBOL" {
		t.Fatalf("language = %q", l.Name)
	}
	countLines(fi, []byte(src), l)
	if fi.Comment != 2 || fi.Code != 2 || fi.Blank != 1 {
		t.Fatalf("code %d comment %d blank %d", fi.Code, fi.Comment, fi.Blank)
	}
}

func TestReadCoverage(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "lcov.info"), []byte("SF:a.js\nLF:10\nLH:4\nend_of_record\nSF:b.js\nLF:10\nLH:6\nend_of_record\n"), 0o644)
	pct, src, ok := readCoverage(dir)
	if !ok || pct != 50 || src != "lcov.info" {
		t.Fatalf("lcov: %v %q %v", pct, src, ok)
	}
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "coverage.out"), []byte("mode: set\nx/a.go:1.1,2.2 3 1\nx/a.go:3.1,4.2 1 0\n"), 0o644)
	if pct, _, ok := readCoverage(dir); !ok || pct != 75 {
		t.Fatalf("go cover: %v %v", pct, ok)
	}
	if _, _, ok := readCoverage(t.TempDir()); ok {
		t.Fatal("found coverage where there is none")
	}
}

func TestCIOnPRs(t *testing.T) {
	dir := t.TempDir()
	wf := filepath.Join(dir, "ci.yml")
	os.WriteFile(wf, []byte("on:\n  pull_request:\n"), 0o644)
	if got := ciOnPRs([]*FileInfo{{Path: ".github/workflows/ci.yml", abs: wf}}); got != "yes" {
		t.Fatalf("pull_request workflow = %q", got)
	}
	os.WriteFile(wf, []byte("on:\n  push:\n"), 0o644)
	if got := ciOnPRs([]*FileInfo{{Path: ".github/workflows/ci.yml", abs: wf}}); got != "unclear" {
		t.Fatalf("push-only workflow = %q", got)
	}
	if got := ciOnPRs(nil); got != "no" {
		t.Fatalf("no CI = %q", got)
	}
}

func TestInventoryRowAndCharts(t *testing.T) {
	dir := writeRepo(t)
	sc := NewScanner(dir, 1<<20)
	sc.Walk()
	r := BuildReport(dir, sc, nil, nil)
	r.Analytics = BuildAnalytics(dir, r)
	r.Qualification = BuildQualification(r)
	r.inputs = Inputs{Exclusivity: "non-exclusive", Price: "1000", Description: "A demo"}
	out := t.TempDir()
	if err := WriteReport(r, sc.Leak, out); err != nil {
		t.Fatal(err)
	}
	csv, _ := os.ReadFile(filepath.Join(out, "inventory-row.csv"))
	lines := strings.Split(strings.TrimSpace(string(csv)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "Codebase name,Description,Scope") || !strings.Contains(lines[1], "non-exclusive") {
		t.Fatalf("csv: %s", csv)
	}
	md, _ := os.ReadFile(filepath.Join(out, "report.md"))
	for _, want := range []string{"```chart bars", "## 8. Analytics", "## 12. Inventory row", "## 9. Token count and buyer check", "Pull requests | -"} {
		if !strings.Contains(string(md), want) {
			t.Errorf("report.md is missing %q", want)
		}
	}
	if err := writeExports(out, zipFileName("proj")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(out, "report.pdf")); err != nil || st.Size() < 2000 {
		t.Fatal("pdf with charts was not written")
	}
}

// Downloads that happen while the report is rewritten must never fail or be cut short.
func TestFilesReadableWhileRewritten(t *testing.T) {
	dir := writeRepo(t)
	sc := NewScanner(dir, 1<<20)
	sc.Walk()
	r := BuildReport(dir, sc, nil, nil)
	out := t.TempDir()
	if err := WriteReport(r, sc.Leak, out); err != nil {
		t.Fatal(err)
	}
	if err := writeExports(out, zipFileName("proj")); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 15; i++ {
			WriteReport(r, sc.Leak, out)
			writeExports(out, zipFileName("proj"))
		}
	}()
	bad := 0
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		for _, n := range []string{"report.pdf", "report.md", "report.xlsx", "report.json", zipFileName("proj")} {
			data, err := readFileRetry(filepath.Join(out, n))
			if err != nil || len(data) < 100 {
				bad++
				if bad < 4 {
					t.Logf("%s: len=%d err=%v", n, len(data), err)
				}
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d reads failed or were short while the report was being rewritten", bad)
	}
}
