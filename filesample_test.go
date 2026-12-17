package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestFileSampleIsRepresentative(t *testing.T) {
	r := &Report{}
	for i := 0; i < 120; i++ {
		r.Files = append(r.Files, f(fmt.Sprintf("api/h%03d.py", i), "Python", kindCode, 1000+i*10))
	}
	for i := 0; i < 60; i++ {
		r.Files = append(r.Files, f(fmt.Sprintf("web/c%03d.ts", i), "TypeScript", kindCode, 800+i*5))
	}
	r.Files = append(r.Files, f("tools/only.rs", "Rust", kindCode, 500)) // lone file in its language
	gen := f("api/gen.py", "Python", kindCode, 9000)
	gen.Generated = true
	r.Files = append(r.Files, gen, f("vendor/x.py", "Python", kindCode, 9000))

	s := BuildFileSample(r, "seed", sampleShare, 0)
	if s.Eligible != 181 {
		t.Fatalf("eligible %d, want 181 (generated and vendored files are not counted)", s.Eligible)
	}
	if s.Picked < 19 || s.Picked > 22 {
		t.Fatalf("picked %d of 181, want about 10%%", s.Picked)
	}
	langs := map[string]int{}
	for _, p := range s.Files {
		langs[p.Language]++
		if strings.Contains(p.Path, "gen.py") || strings.HasPrefix(p.Path, "vendor/") {
			t.Fatalf("sample includes a file the buyer does not count: %s", p.Path)
		}
	}
	for _, l := range []string{"Python", "TypeScript", "Rust"} {
		if langs[l] == 0 {
			t.Fatalf("language %s missing from the sample: %v", l, langs)
		}
	}
	if s.TokenPct < 6 || s.TokenPct > 14 {
		t.Fatalf("sample holds %.1f%% of the tokens, want near 10%%", s.TokenPct)
	}
	again := BuildFileSample(r, "seed", sampleShare, 0)
	if fmt.Sprint(again.Files) != fmt.Sprint(s.Files) {
		t.Fatal("same input and seed gave a different sample")
	}
	csv := string(fileSampleCSV(s))
	if !strings.HasPrefix(csv, "path,language") || strings.Count(csv, "\n") != s.Picked+1 {
		t.Fatalf("bad csv: %q", csv[:80])
	}
	if BuildFileSample(&Report{}, "x", sampleShare, 0) != nil {
		t.Fatal("empty report should have no sample")
	}
}
