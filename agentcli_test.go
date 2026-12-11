package main

import (
	"archive/zip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type exitCode int

// exits runs f and returns the exit code it asked for (0 if it returned normally).
func exits(f func()) (code int) {
	exitFunc = func(c int) { panic(exitCode(c)) }
	defer func() {
		exitFunc = os.Exit
		if r := recover(); r != nil {
			c, ok := r.(exitCode)
			if !ok {
				panic(r)
			}
			code = int(c)
		}
	}()
	f()
	return 0
}

func agentOpts(root, out string) options {
	return options{root: root, out: out, llm: "openai", concurrency: 2, maxFileSize: 1 << 20, salt: "s"}
}

func fillAbout(t *testing.T, path string) {
	t.Helper()
	os.WriteFile(path, []byte("# note\ncompany_type: startup\nindustry: retail\nregion: EU\nrights_basis: I wrote it as the sole owner\n"), 0o644)
}

func zipNames(t *testing.T, p string) string {
	t.Helper()
	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return strings.Join(names, " ")
}

func TestAgentTerminalFlowSingleFolder(t *testing.T) {
	for _, k := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GITHUB_TOKEN", "GH_TOKEN"} {
		t.Setenv(k, "")
	}
	t.Setenv("CODEBASE_REPORT_API_BASE", "http://127.0.0.1:1") // an AI call would fail loudly
	ghCommand = "no-such-gh-program"
	defer func() { ghCommand = "gh" }()
	dir := writeRepo(t) // no .git folder: GitHub counts are skipped
	out := filepath.Join(t.TempDir(), "out")
	about := filepath.Join(t.TempDir(), "about.txt")

	if c := exits(func() { runAgentScan(agentOpts(dir, out), nil, "") }); c != 2 {
		t.Fatalf("no --about should stop with 2, got %d", c)
	}
	exits(func() { cmdAbout([]string{"--file", about}) })
	if c := exits(func() { runAgentScan(agentOpts(dir, out), nil, about) }); c != 2 {
		t.Fatalf("empty about.txt should stop with 2, got %d", c)
	}
	fillAbout(t, about)
	if c := exits(func() { runAgentScan(agentOpts(dir, out), nil, about) }); c != 0 {
		t.Fatalf("scan --agent exited %d", c)
	}
	prompt, err := os.ReadFile(filepath.Join(out, agentPromptFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{leakyLine, "takes card payments", "sk_live"} {
		if strings.Contains(string(prompt), bad) {
			t.Fatalf("source or document text in the brief: %q", bad)
		}
	}
	if !strings.Contains(string(prompt), "express") || !strings.Contains(string(prompt), repoMarker) {
		t.Fatalf("brief is missing parts: %s", prompt)
	}
	rj, _ := os.ReadFile(filepath.Join(out, runFile))
	if !strings.Contains(string(rj), "startup") {
		t.Fatalf("run.json should hold the seller's answers: %s", rj)
	}
	// finish before any answer: asks for it
	if c := exits(func() { runFinish([]string{"--out", out}) }); c != 2 {
		t.Fatalf("finish without answers should stop with 2, got %d", c)
	}
	// an unusable answer is refused
	os.WriteFile(filepath.Join(out, agentAnswerFile), []byte("I would rather not."), 0o644)
	if c := exits(func() { runFinish([]string{"--out", out}) }); c != 2 {
		t.Fatalf("finish with a bad answer should stop with 2, got %d", c)
	}
	os.WriteFile(filepath.Join(out, agentAnswerFile), []byte(goodAnswer), 0o644)
	if c := exits(func() { runFinish([]string{"--out", out}) }); c != 0 {
		t.Fatalf("finish exited %d", c)
	}
	md, _ := os.ReadFile(filepath.Join(out, "report.md"))
	if !strings.Contains(string(md), "A small online shop") || !strings.Contains(string(md), "coding agent") {
		t.Fatal("the description is not in the report")
	}
	if strings.Contains(string(md), leakyLine) {
		t.Fatal("leak check failed")
	}
	row, _ := os.ReadFile(filepath.Join(out, "inventory-row.csv"))
	if !strings.Contains(string(row), "startup") || !strings.Contains(string(row), "retail") || !strings.Contains(string(row), "sole owner") {
		t.Fatalf("the seller's four facts are not in the inventory row: %s", row)
	}
	z := zipNames(t, filepath.Join(out, zipFileName(dir)))
	if strings.Contains(z, runFile) || strings.Contains(z, agentPromptFile) || strings.Contains(z, agentAnswerFile) {
		t.Fatalf("working files in the zip: %s", z)
	}
}

func gitRepo(t *testing.T, parent, name, remote string) string {
	t.Helper()
	d := filepath.Join(parent, name)
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "a.py"), []byte(strings.Repeat("def f(x):\n    return x + 1\n", 100)), 0o644)
	cmds := [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=a", "-c", "user.email=a@b.c", "commit", "-q", "-m", "init"}}
	if remote != "" {
		cmds = append(cmds, []string{"remote", "add", "origin", remote})
	}
	for _, a := range cmds {
		if out, err := exec.Command("git", append([]string{"-C", d}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	return d
}

func TestAgentGitHubIsRequired(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, k := range []string{"OPENAI_API_KEY", "GITHUB_TOKEN", "GH_TOKEN"} {
		t.Setenv(k, "")
	}
	ghCommand = "no-such-gh-program"
	defer func() { ghCommand = "gh" }()
	parent := t.TempDir()
	gitRepo(t, parent, "api", "git@github.com:acme/api.git")
	gitRepo(t, parent, "web", "git@github.com:acme/web.git")
	gitRepo(t, parent, "local", "") // no remote: skipped with a note
	about := filepath.Join(t.TempDir(), "about.txt")
	fillAbout(t, about)

	// no login: stops before scanning
	out := filepath.Join(t.TempDir(), "out")
	if c := exits(func() { runAgentScan(agentOpts(parent, out), nil, about) }); c != 3 {
		t.Fatalf("missing GitHub login should stop with 3, got %d", c)
	}
	if _, err := os.Stat(filepath.Join(out, agentPromptFile)); err == nil {
		t.Fatal("it should stop before making anything")
	}

	// with a login and a GitHub that answers
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "issues(first") {
			w.Write([]byte(`{"data":{"repository":{"issues":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[]}}}}`))
			return
		}
		w.Write([]byte(`{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[]}}}}`))
	}))
	defer srv.Close()
	t.Setenv("CODEBASE_REPORT_GITHUB_API_BASE", srv.URL)
	t.Setenv("GITHUB_TOKEN", "tok")
	out = filepath.Join(t.TempDir(), "out")
	if c := exits(func() { runAgentScan(agentOpts(parent, out), []string{"api", "local"}, about) }); c != 0 {
		t.Fatalf("scan --agent exited %d", c)
	}
	prompt, _ := os.ReadFile(filepath.Join(out, agentPromptFile))
	p := string(prompt)
	if !strings.Contains(p, repoMarker+" api") || !strings.Contains(p, repoMarker+" local") || strings.Contains(p, repoMarker+" web") {
		t.Fatalf("--only was not applied: %s", p)
	}
	js, _ := os.ReadFile(filepath.Join(out, "api", "report.json"))
	if !strings.Contains(string(js), "pull_requests") {
		t.Fatal("GitHub counts are missing for the repository that has a GitHub remote")
	}
	// two repositories described, one answer missing: finish names the gap
	os.WriteFile(filepath.Join(out, agentAnswerFile), []byte("### REPO: api\n"+goodAnswer), 0o644)
	if c := exits(func() { runFinish([]string{"--out", out}) }); c != 2 {
		t.Fatalf("a missing repository answer should stop with 2, got %d", c)
	}
	os.WriteFile(filepath.Join(out, agentAnswerFile), []byte("### REPO: api\n"+goodAnswer+"\n\n### REPO: local\n"+goodAnswer), 0o644)
	if c := exits(func() { runFinish([]string{"--out", out}) }); c != 0 {
		t.Fatalf("finish exited %d", c)
	}
	for _, n := range []string{"api", "local"} {
		md, _ := os.ReadFile(filepath.Join(out, n, "report.md"))
		if !strings.Contains(string(md), "A small online shop") {
			t.Fatalf("%s: description missing", n)
		}
	}

	// a GitHub that refuses: the reports are made, but the run says counts failed (exit 3)
	t.Setenv("GITHUB_TOKEN", "wrong")
	prCache = map[string]*PRStats{} // the in-process cache would hide the refusal
	out = filepath.Join(t.TempDir(), "out")
	if c := exits(func() { runAgentScan(agentOpts(parent, out), []string{"api"}, about) }); c != 3 {
		t.Fatalf("failed GitHub counts should exit 3, got %d", c)
	}
}

const goodAnswer = "DESCRIPTION: A small online shop service that takes payments and stores orders.\nDOMAIN: ecommerce, payments\nCOMPONENTS:\n- Web server\n- Payment integration\n"

func TestAboutSavesTheGivenWords(t *testing.T) {
	f := filepath.Join(t.TempDir(), "about.txt")
	args := []string{"--file", f, "--company-type", "startup", "--industry", "retail", "--region", "EU", "--rights", "I wrote it: it is mine\nline two"}
	if c := exits(func() { cmdAbout(args) }); c != 0 {
		t.Fatalf("exit %d", c)
	}
	var in Inputs
	if missing, err := readAbout(f, &in); err != nil || len(missing) > 0 {
		t.Fatalf("%v %v", missing, err)
	}
	if in.RightsBasis != "I wrote it: it is mine line two" || in.Industry != "retail" {
		t.Fatalf("%+v", in)
	}
	if c := exits(func() { cmdAbout([]string{"--file", f, "--company-type", "x", "--industry", "y"}) }); c != 2 {
		t.Fatalf("missing fields should stop with 2, got %d", c)
	}
}
