package main

import (
	"archive/zip"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const secretLookingURL = "https://x-access-token:TOPSECRETVALUE@github.com/acme/child-app.git"

// makeParent builds a folder with two repositories: "app" has a git submodule, a CLAUDE.md
// and a source line the test will try to leak; "lib" is plain.
func makeParent(t *testing.T) string {
	t.Helper()
	parent := t.TempDir()
	app := gitRepo(t, parent, "app", "")
	gitRepo(t, parent, "lib", "")
	os.WriteFile(filepath.Join(app, "service.py"), []byte("def total(cart):\n    value = compute_checkout_total(cart, tax_rate)\n    return value\n"), 0o644)
	os.WriteFile(filepath.Join(app, "CLAUDE.md"), []byte("# notes for the coding agent\n"), 0o644)
	os.WriteFile(filepath.Join(app, "README.md"), []byte("# Checkout service\n\nHandles carts and payments for the shop. See https://internal.example.com/wiki or mail ops@example.com.\n\n```\ncode block text\n```\n\nPASSWORD=hunter2hunter2\n"), 0o644)
	os.MkdirAll(filepath.Join(app, ".claude"), 0o755)
	os.WriteFile(filepath.Join(app, ".claude", "settings.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(app, ".gitmodules"), []byte("[submodule \"apps/child-app\"]\n\tpath = apps/child-app\n\turl = "+secretLookingURL+"\n"), 0o644)
	os.MkdirAll(filepath.Join(app, "apps", "child-app"), 0o755) // an empty, unfetched submodule folder
	return parent
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

var (
	reGenJSON = regexp.MustCompile(`"generated_at": "[^"]*"`)
	reGenMD   = regexp.MustCompile(`Generated \d{4}-\d\d-\d\d`)
)

func normalise(b []byte) string {
	s := reGenJSON.ReplaceAllString(string(b), `"generated_at": "X"`)
	return reGenMD.ReplaceAllString(s, "Generated X")
}

// The new finish (from the saved scan) must give exactly what the old finish (scan
// again) gave, for every report file, and must still remove copied source lines.
func TestFastFinishMatchesFullFinish(t *testing.T) {
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GITHUB_TOKEN", "GH_TOKEN"} {
		t.Setenv(k, "")
	}
	ghCommand = "no-such-gh-program"
	defer func() { ghCommand = "gh" }()
	parent := makeParent(t)
	about := filepath.Join(t.TempDir(), "about.txt")
	fillAbout(t, about)
	ab, _ := os.ReadFile(about)
	os.WriteFile(about, append(ab, []byte("share_readme_text: yes\n")...), 0o644)
	outA := filepath.Join(t.TempDir(), "A")
	if c := exits(func() { runAgentScan(agentOpts(parent, outA), nil, about) }); c != 0 {
		t.Fatalf("scan exited %d", c)
	}
	for _, n := range []string{"app", "lib"} {
		if _, err := os.Stat(filepath.Join(outA, n, stateFile)); err != nil {
			t.Fatalf("the scan did not save its state for %s: %v", n, err)
		}
	}
	outB := filepath.Join(t.TempDir(), "B")
	copyTree(t, outA, outB)
	rj, _ := os.ReadFile(filepath.Join(outB, runFile))
	var rc runConfig
	json.Unmarshal(rj, &rc)
	rc.Out = outB
	js, _ := json.Marshal(rc)
	os.WriteFile(filepath.Join(outB, runFile), js, 0o644)
	filepath.WalkDir(outB, func(p string, d fs.DirEntry, err error) error { // B has no saved scan: it scans again
		if err == nil && d.Name() == stateFile {
			os.Remove(p)
		}
		return nil
	})

	copied := "The checkout code is value = compute_checkout_total(cart, tax_rate) and nothing else."
	answer := "### REPO: app\nDESCRIPTION: A small checkout service. " + copied + " It is probably used by shop staff.\n" +
		"SUBPROJECTS: apps/child-app: probably the storefront front end\nAI USE: The service probably does not use AI; coding agent files are present.\n" +
		"DOMAIN: ecommerce; payments\nCOMPONENTS:\n- Service module\n- Agent notes\n\n" +
		"### REPO: lib\nDESCRIPTION: A tiny helper library.\nDOMAIN: developer tooling\nCOMPONENTS:\n- Helper functions\n"
	for _, out := range []string{outA, outB} {
		os.WriteFile(filepath.Join(out, agentAnswerFile), []byte(answer), 0o644)
	}
	var logs []string
	logHook = func(s string) { logs = append(logs, s) }
	defer func() { logHook = nil }()
	// The sample answer says "probably", so the check-only pass must report it (exit 1).
	if c := exits(func() { runFinish([]string{"--out", outA, "--check-only"}) }); c != 1 {
		t.Fatalf("check-only finish exited %d, want 1 for a hedged answer", c)
	}
	if _, err := os.Stat(filepath.Join(outA, "app", "what-was-sent-to-ai.txt")); err == nil {
		t.Fatal("check-only wrote report files")
	}
	if c := exits(func() { runFinish([]string{"--out", outA}) }); c != 0 {
		t.Fatalf("fast finish exited %d", c)
	}
	fastLogs := strings.Join(logs, "\n")
	logs = nil
	if c := exits(func() { runFinish([]string{"--out", outB}) }); c != 0 {
		t.Fatalf("full finish exited %d", c)
	}
	fullLogs := strings.Join(logs, "\n")
	if !strings.Contains(fastLogs, "Using the saved scan") || strings.Contains(fastLogs, "Scanning files") {
		t.Fatalf("finish A should use the saved scan:\n%s", fastLogs)
	}
	if !strings.Contains(fullLogs, "Scanning files") {
		t.Fatalf("finish B should scan again:\n%s", fullLogs)
	}

	for _, rel := range []string{"manifest.csv", "app/report.md", "app/report.json", "app/inventory-row.csv", "app/git-history.csv", "app/file-sample.csv", "app/what-was-sent-to-ai.txt",
		"lib/report.md", "lib/report.json", "lib/inventory-row.csv", "lib/git-history.csv", "lib/file-sample.csv", "lib/what-was-sent-to-ai.txt"} {
		a, errA := os.ReadFile(filepath.Join(outA, rel))
		b, errB := os.ReadFile(filepath.Join(outB, rel))
		if errA != nil || errB != nil {
			t.Fatalf("%s: %v %v", rel, errA, errB)
		}
		if normalise(a) != normalise(b) {
			t.Errorf("%s differs between the fast and the full finish", rel)
			na, nb := normalise(a), normalise(b)
			for i := 0; i < len(na) && i < len(nb); i++ {
				if na[i] != nb[i] {
					lo := max(0, i-80)
					t.Logf("first difference near: fast=%q full=%q", na[lo:min(len(na), i+80)], nb[lo:min(len(nb), i+80)])
					break
				}
			}
		}
	}

	md, _ := os.ReadFile(filepath.Join(outA, "app", "report.md"))
	text := string(md)
	if strings.Contains(text, "compute_checkout_total(cart, tax_rate)") {
		t.Error("a source line copied into the description was not removed")
	}
	if !strings.Contains(text, "removed: matched source code") {
		t.Error("the leak check did not report removing the copied line")
	}
	for _, want := range []string{"child-app", "Linked repositories", "CLAUDE.md", ".claude/", "probably the storefront front end", "Use of AI"} {
		if !strings.Contains(text, want) {
			t.Errorf("report.md is missing %q", want)
		}
	}
	for _, f := range []string{"app/report.md", "app/report.json"} {
		b, _ := os.ReadFile(filepath.Join(outA, f))
		if strings.Contains(string(b), "TOPSECRETVALUE") || strings.Contains(string(b), "x-access-token") {
			t.Errorf("the submodule address leaked into %s", f)
		}
	}
	z := zipNames(t, filepath.Join(outA, zipFileName(parent)))
	if strings.Contains(z, stateFile) || strings.Contains(z, runFile) {
		t.Errorf("a working file is in the zip: %s", z)
	}
	prompt, _ := os.ReadFile(filepath.Join(outA, agentPromptFile))
	for _, want := range []string{"Handles carts and payments for the shop", "README and documentation excerpts"} {
		if !strings.Contains(string(prompt), want) {
			t.Errorf("the brief should carry the README text; missing %q", want)
		}
	}
	for _, bad := range []string{"internal.example.com", "ops@example.com", "code block text", "hunter2"} {
		if strings.Contains(string(prompt), bad) {
			t.Errorf("the brief holds %q from the README; it should have been cleaned out", bad)
		}
	}
	if !strings.Contains(string(prompt), "child-app") || !strings.Contains(string(prompt), "not checked out") || strings.Contains(string(prompt), "TOPSECRETVALUE") {
		t.Errorf("the brief should name the linked repository and never its address")
	}
}

func TestOldStyleAnswerStillParses(t *testing.T) {
	m := parseMetaAnswer(goodAnswer)
	if m.Desc == "" || m.Tags == "" || len(m.Comps) != 2 || len(m.Subs) != 0 || m.AIUse != "" {
		t.Fatalf("old three-field answer misread: %+v", m)
	}
	n := parseMetaAnswer("DESCRIPTION: First sentence.\nSecond sentence wrapped.\nSUBPROJECTS: a: does x; b: does y\n- c: does z\nAI USE: None seen.\nDOMAIN: x\nCOMPONENTS:\n- one\n")
	if n.Desc != "First sentence. Second sentence wrapped." || len(n.Subs) != 3 || n.AIUse != "None seen." || len(n.Comps) != 1 {
		t.Fatalf("new answer misread: %+v", n)
	}
	if got := parseMetaAnswer("DESCRIPTION: x\nSUBPROJECTS: none\n").Subs; len(got) != 0 {
		t.Fatalf("none should mean no parts: %v", got)
	}
}

func TestSubmoduleReaderKeepsNamesOnly(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".gitmodules"), []byte("[submodule \"a\"]\n\tpath = apps/a\n\turl = git@github.com-office:acme/ai-screening.git\n[submodule \"b\"]\n\tpath = packages/b\n\turl = "+secretLookingURL+"\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "apps", "a"), 0o755)
	os.MkdirAll(filepath.Join(dir, "packages", "b"), 0o755)
	os.WriteFile(filepath.Join(dir, "packages", "b", "x.go"), []byte("package b"), 0o644)
	got := readSubmodules(dir)
	if len(got) != 2 || got[0].Repo != "ai-screening" || got[0].CheckedOut || got[1].Repo != "child-app" || !got[1].CheckedOut {
		t.Fatalf("%+v", got)
	}
	js, _ := json.Marshal(got)
	if strings.Contains(string(js), "office") || strings.Contains(string(js), "TOPSECRET") {
		t.Fatalf("an address was kept: %s", js)
	}
}

func TestDescriptionFigureCheck(t *testing.T) {
	r := &Report{Repository: "demo",
		Files:     []*FileInfo{{Kind: kindCode, Code: 9000}, {Kind: kindMarkup, Code: 825}, {Kind: kindDocs, Code: 6000}},
		Languages: []LangStat{{Language: "TypeScript", Code: 3448}},
		Git:       &GitStats{Commits: 71, Contributors: 9}}
	good := "It has about 9,800 lines, about 3,400 lines of TypeScript, 71 commits and 9 contributors."
	if w := descriptionFigureWarnings(r, good); len(w) != 0 {
		t.Fatalf("matching figures were flagged: %v", w)
	}
	bad := "It has about 15,800 lines, 90 commits and 12 contributors."
	if w := descriptionFigureWarnings(r, bad); len(w) != 3 {
		t.Fatalf("want 3 warnings, got %v", w)
	}
	if lines, files := sourceFigures(r); lines != 9825 || files != 2 {
		t.Fatalf("sourceFigures = %d, %d", lines, files)
	}
}

func TestRepoWithNoSourceIsLeftOut(t *testing.T) {
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GITHUB_TOKEN", "GH_TOKEN"} {
		t.Setenv(k, "")
	}
	ghCommand = "no-such-gh-program"
	defer func() { ghCommand = "gh" }()
	parent := t.TempDir()
	gitRepo(t, parent, "real", "")
	hollow := gitRepo(t, parent, "hollow", "")
	os.Remove(filepath.Join(hollow, "a.py")) // leave only a note, no source
	os.WriteFile(filepath.Join(hollow, "notes.txt"), []byte("just a note\n"), 0o644)
	about := filepath.Join(t.TempDir(), "about.txt")
	fillAbout(t, about)
	out := filepath.Join(t.TempDir(), "out")
	os.MkdirAll(filepath.Join(out, "old-report"), 0o755) // a stray folder someone left in the output folder
	os.WriteFile(filepath.Join(out, "old-report", "old.md"), []byte("old"), 0o644)
	if c := exits(func() { runAgentScan(agentOpts(parent, out), nil, about) }); c != 0 {
		t.Fatalf("scan exited %d", c)
	}
	zips, _ := filepath.Glob(filepath.Join(out, "*"+zipSuffix))
	if len(zips) != 1 {
		t.Fatalf("want one zip, got %v", zips)
	}
	zr, err := zip.OpenReader(zips[0])
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "old-report/") || strings.HasPrefix(f.Name, "hollow/") {
			t.Fatalf("the zip holds %s", f.Name)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "hollow")); err == nil {
		t.Fatal("the repo with no source still has a report folder")
	}
	if _, err := os.Stat(filepath.Join(out, "real", "report.md")); err != nil {
		t.Fatalf("the normal repo is missing: %v", err)
	}
	m, _ := os.ReadFile(filepath.Join(out, "manifest.csv"))
	if strings.Contains(string(m), "hollow") || !strings.Contains(string(m), "real") {
		t.Fatalf("manifest should list only the normal repo:\n%s", m)
	}
}
