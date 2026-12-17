package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const leakyLine = `const total = items.reduce((sum, item) => sum + item.price, 0);`

func writeRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"README.md":    "# Shop\n\nA small online shop that takes card payments.\n",
		"LICENSE":      "MIT License\n\nPermission is hereby granted, free of charge, to any person\n",
		"package.json": `{"dependencies":{"stripe":"^14.0.0","express":"^4.18.0","pg":"^8.11.0"},"devDependencies":{"jest":"^29.0.0"}}`,
		"src/server.js": "import express from 'express';\nimport Stripe from 'stripe';\n// start server\n" + leakyLine +
			"\nconst key = process.env.STRIPE_SECRET_KEY;\nfetch('https://api.stripe.com/v1/charges');\n",
		"src/db.js":                "const { Pool } = require('pg');\n/* pool */\nmodule.exports = new Pool();\n",
		"src/server.test.js":       "test('works', () => {});\n",
		".env":                     "STRIPE_SECRET_KEY=sk_" + "live_abcdefghijklmnopqrstuvwx\n", // split so secret scanners do not flag the fake key
		".github/workflows/ci.yml": "on: push\n",
		"node_modules/x/index.js":  "ignored\n",
	}
	for p, c := range files {
		full := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCountLines(t *testing.T) {
	fi := &FileInfo{}
	countLines(fi, []byte("a := 1\n\n// c\n/* x\ny */\nb := 2\n"), langByExt[".go"])
	if fi.Lines != 6 || fi.Code != 2 || fi.Comment != 3 || fi.Blank != 1 {
		t.Fatalf("got %+v", fi)
	}
}

func TestLeakIndex(t *testing.T) {
	l := NewLeakIndex()
	l.AddSource([]byte("short\n    " + leakyLine + "\n"))
	if hits := l.Find("Summary: it does " + leakyLine + " then stops"); len(hits) != 1 {
		t.Fatalf("expected one hit, got %v", hits)
	}
	if hits := l.Find("It adds up the prices of the items in the basket."); len(hits) != 0 {
		t.Fatalf("unexpected hits %v", hits)
	}
}

func TestScanAndReportNoAI(t *testing.T) {
	dir := writeRepo(t)
	sc := NewScanner(dir, 1<<20)
	if err := sc.Walk(); err != nil {
		t.Fatal(err)
	}
	deps, _ := ParseManifests(dir, sc.ManifestPaths)
	sc.Det.AddDependencies(deps)
	r := BuildReport(dir, sc, deps, nil)
	out := t.TempDir()
	if err := WriteReport(r, sc.Leak, out); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(out, "report.md"))
	s := string(md)
	for _, want := range []string{"Stripe", "Express", "PostgreSQL", "api.stripe.com", "STRIPE_SECRET_KEY", "GitHub Actions", "MIT", "jest"} {
		if !strings.Contains(s, want) {
			t.Errorf("report missing %q", want)
		}
	}
	if strings.Contains(s, "sk_live") || strings.Contains(s, "node_modules") || strings.Contains(s, leakyLine) {
		t.Error("report contains something it must not")
	}
	if r.Totals.EnvFilesNotRead != 1 || r.Quality.TestFiles != 1 {
		t.Errorf("totals %+v quality %+v", r.Totals, r.Quality)
	}
	var js map[string]any
	data, _ := os.ReadFile(filepath.Join(out, "report.json"))
	if err := json.Unmarshal(data, &js); err != nil {
		t.Fatal(err)
	}
}

// A mock AI that misbehaves by echoing a source line: the leak check must remove it.
func TestAIWithLeakyModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "test-key" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{{"type": "text", "text": "Computes totals using " + leakyLine}},
			"usage":   map[string]int{"input_tokens": 100, "output_tokens": 10},
		})
	}))
	defer srv.Close()
	t.Setenv("CODEBASE_REPORT_API_BASE", srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	dir := writeRepo(t)
	p, err := NewProvider("anthropic", "")
	if err != nil {
		t.Fatal(err)
	}
	sc := NewScanner(dir, 1<<20)
	sc.Walk()
	r := BuildReport(dir, sc, nil, nil)
	ai := NewAIRunner(p, 2)
	files, docs := ai.Plan(r, 100)
	ai.Run(t.Context(), r, files, docs)
	r.AI = ai.Usage()
	out := t.TempDir()
	if err := WriteReport(r, sc.Leak, out); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(out, "report.md"))
	if strings.Contains(string(md), leakyLine) {
		t.Fatal("leaked source line reached the report")
	}
	if !strings.Contains(string(md), "[removed: matched source code]") || r.AI.Requests == 0 {
		t.Fatalf("expected redaction and AI requests; usage %+v", r.AI)
	}
}

func TestDependencyParsers(t *testing.T) {
	if d := parseGoMod([]byte("module x\nrequire (\n\tgithub.com/a/b v1.2.3\n\tgolang.org/x/c v0.1.0 // indirect\n)\nrequire github.com/d/e v2.0.0\n")); len(d) != 3 {
		t.Fatalf("go.mod: %v", d)
	}
	if d := parseRequirements([]byte("django>=4.2\n# c\nrequests[security]==2.31 ; python_version>'3'\n-r other.txt\n")); len(d) != 2 || d[1].Name != "requests" {
		t.Fatalf("requirements: %v", d)
	}
	py := parsePyproject([]byte("[project]\nname='x'\ndependencies = [\n  \"fastapi>=0.100\",\n  \"sqlalchemy\",\n]\n[tool.poetry.dependencies]\npython = \"^3.11\"\ncelery = \"^5\"\n"))
	if len(py) != 3 {
		t.Fatalf("pyproject: %v", py)
	}
	cargo := parseTOMLSections([]byte("[package]\nname='x'\n[dependencies]\nserde = { version = \"1.0\", features=[\"derive\"] }\ntokio = \"1\"\n[dev-dependencies]\ncriterion = \"0.5\"\n"),
		"crates.io", map[string]bool{"dependencies": false, "dev-dependencies": true})
	if len(cargo) != 3 || cargo[0].Version != "1.0" || !cargo[2].Dev {
		t.Fatalf("cargo: %v", cargo)
	}
	pom, err := parsePom([]byte(`<project><dependencies><dependency><groupId>org.springframework</groupId><artifactId>spring-core</artifactId><version>6.0</version></dependency></dependencies></project>`))
	if err != nil || len(pom) != 1 {
		t.Fatalf("pom: %v %v", pom, err)
	}
}

func TestProvidersParseResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/v1/messages"):
			w.Write([]byte(`{"content":[{"type":"text","text":"from claude"}],"usage":{"input_tokens":5,"output_tokens":2}}`))
		case strings.HasSuffix(r.URL.Path, "/v1/chat/completions"):
			w.Write([]byte(`{"choices":[{"message":{"content":"from openai"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
		case strings.Contains(r.URL.Path, ":generateContent"):
			w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"from gemini"}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	t.Setenv("CODEBASE_REPORT_API_BASE", srv.URL)
	for name, env := range keyEnv {
		t.Setenv(env, "k")
		p, err := NewProvider(name, "")
		if err != nil {
			t.Fatal(err)
		}
		text, in, out, err := p.Complete(t.Context(), "s", "p", 10)
		if err != nil || !strings.HasPrefix(text, "from ") || in != 5 || out != 2 {
			t.Fatalf("%s: %q %d %d %v", name, text, in, out, err)
		}
	}
}

// A README line that is only a folder path must not wreck the file paths in
// the report, but real code lines must still be removed.
func TestPathLineIsNotALeak(t *testing.T) {
	dir := writeRepo(t)
	os.MkdirAll(filepath.Join(dir, "docs", "internal-notes"), 0o755)
	os.WriteFile(filepath.Join(dir, "docs", "internal-notes", "a.md"), []byte("# A\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "docs", "README.md"), []byte("# Docs\n\ndocs/internal-notes/\n"), 0o644)
	sc := NewScanner(dir, 1<<20)
	if err := sc.Walk(); err != nil {
		t.Fatal(err)
	}
	r := BuildReport(dir, sc, nil, nil)
	out := t.TempDir()
	if err := WriteReport(r, sc.Leak, out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.md", "report.json"} {
		data, _ := os.ReadFile(filepath.Join(out, name))
		s := string(data)
		if strings.Contains(s, "removed: matched") {
			t.Errorf("%s: a path was wrongly removed", name)
		}
		if !strings.Contains(s, "docs/internal-notes/a.md") {
			t.Errorf("%s: path missing", name)
		}
		if strings.Contains(s, leakyLine) {
			t.Errorf("%s: leaked code", name)
		}
	}
}

func runAIWithMock(t *testing.T, handler http.HandlerFunc) (*Report, string) {
	t.Helper()
	retryBase = time.Millisecond
	t.Cleanup(func() { retryBase = 2 * time.Second })
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Setenv("CODEBASE_REPORT_API_BASE", srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	dir := writeRepo(t)
	p, _ := NewProvider("anthropic", "")
	sc := NewScanner(dir, 1<<20)
	sc.Walk()
	r := BuildReport(dir, sc, nil, nil)
	ai := NewAIRunner(p, 2)
	files, docs := ai.Plan(r, 100)
	ai.Run(t.Context(), r, files, docs)
	r.AI = ai.Usage()
	out := t.TempDir()
	if err := WriteReport(r, sc.Leak, out); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(out, "report.md"))
	return r, string(md)
}

// A provider that rate-limits the first try of every request still gets a full report.
func TestAIRetriesRateLimits(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]int{}
	r, md := runAIWithMock(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		seen[string(body)]++
		n := seen[string(body)]
		mu.Unlock()
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"content": []map[string]string{{"type": "text", "text": "Does a thing."}}, "usage": map[string]int{}})
	})
	if r.AI.Failed != 0 || r.Overview == "" || strings.Contains(md, "could not be written") {
		t.Fatalf("expected recovery after 429s; usage %+v overview %q", r.AI, r.Overview)
	}
}

// A provider that always fails must be reported clearly, not silently.
func TestAIFailureIsReported(t *testing.T) {
	r, md := runAIWithMock(t, func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(429)
		w.Write([]byte("quota exceeded"))
	})
	if r.AI.Failed == 0 || !strings.Contains(r.AI.FirstError, "429") {
		t.Fatalf("failures not recorded: %+v", r.AI)
	}
	if !strings.Contains(md, "could not be written") {
		t.Fatal("report does not explain the missing overview")
	}
}

func TestGitHubRemoteParsing(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:acme/widgets.git":      "acme/widgets",
		"git@github.com-work:acme/widgets.git": "acme/widgets",
		"https://github.com/owner/repo":        "owner/repo",
		"https://github.com/owner/repo.git/":   "owner/repo",
	} {
		if m := githubRemote.FindStringSubmatch(url); m == nil || m[1]+"/"+m[2] != want {
			t.Errorf("%s -> %v, want %s", url, m, want)
		}
	}
}

func TestReadPullRequests(t *testing.T) {
	page := func(after bool) string {
		next, cur := "false", ""
		nodes := `{"state":"MERGED","createdAt":"2025-01-10T10:00:00Z","mergedAt":"2025-01-10T14:00:00Z","author":{"login":"ann"},"comments":{"totalCount":2},"reviews":{"totalCount":1,"nodes":[{"author":{"login":"bob"}}]},"reviewThreads":{"nodes":[{"comments":{"totalCount":3}}]}},
		 {"state":"MERGED","createdAt":"2025-01-12T10:00:00Z","mergedAt":"2025-01-13T10:00:00Z","author":{"login":"ann"},"comments":{"totalCount":0},"reviews":{"totalCount":1,"nodes":[{"author":{"login":"ann"}}]},"reviewThreads":{"nodes":[]}}`
		if !after {
			next, cur = "true", "c1"
		} else {
			nodes = `{"state":"CLOSED","createdAt":"2025-02-01T10:00:00Z","mergedAt":null,"author":{"login":"cy"},"comments":{"totalCount":1},"reviews":{"totalCount":0,"nodes":[]},"reviewThreads":{"nodes":[]}},
			 {"state":"OPEN","createdAt":"2025-02-02T10:00:00Z","mergedAt":null,"author":null,"comments":{"totalCount":9},"reviews":{"totalCount":1,"nodes":[{"author":{"login":"bob"}}]},"reviewThreads":{"nodes":[]}}`
		}
		return `{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":` + next + `,"endCursor":"` + cur + `"},"nodes":[` + nodes + `]}}}}`
	}
	issues := `{"data":{"repository":{"issues":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[
		{"state":"CLOSED","createdAt":"2025-03-01T00:00:00Z","closedAt":"2025-03-02T00:00:00Z","comments":{"totalCount":4}},
		{"state":"CLOSED","createdAt":"2025-03-05T00:00:00Z","closedAt":"2025-03-05T12:00:00Z","comments":{"totalCount":2}},
		{"state":"OPEN","createdAt":"2025-04-01T00:00:00Z","closedAt":null,"comments":{"totalCount":7}}]}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "issues(first") {
			w.Write([]byte(issues))
			return
		}
		w.Write([]byte(page(strings.Contains(string(b), `"after":"c1"`))))
	}))
	defer srv.Close()
	t.Setenv("CODEBASE_REPORT_GITHUB_API_BASE", srv.URL)
	st, err := ReadPullRequests(t.Context(), "o/r", "tok")
	if err != nil {
		t.Fatal(err)
	}
	// 4 opened: 2 merged, 1 closed unmerged, 1 open. Reviewed by someone else: PR1 (bob) and PR4 (bob); PR2 was reviewed only by its author.
	if st.Opened != 4 || st.Merged != 2 || st.ClosedUnmerged != 1 || st.Open != 1 || st.Reviewed != 2 || st.MergedReviewed != 1 {
		t.Fatalf("%+v", st)
	}
	if st.MedianHoursToMerge != 24 { // merge times are 4h and 24h; the upper middle is 24
		t.Fatalf("median %v", st.MedianHoursToMerge)
	}
	// Closed PRs are the 2 merged and the 1 closed: comments 2+3, 0, 1 = 6 over 3; reviews 1, 1, 0 = 2 over 3. The open PR is left out.
	if st.Closed != 3 || st.AvgCommentsClosed != 2 || st.AvgReviewsClosed != 0.67 {
		t.Fatalf("closed %d comments %v reviews %v", st.Closed, st.AvgCommentsClosed, st.AvgReviewsClosed)
	}
	is := st.Issues
	if is == nil || is.Opened != 3 || is.Closed != 2 || is.Open != 1 || is.AvgCommentsClosed != 3 || is.MedianHoursToClose != 24 {
		t.Fatalf("issues %+v note %q", is, st.IssuesNote)
	}
	if _, err := ReadPullRequests(t.Context(), "o/other", "wrong"); err == nil || !strings.Contains(err.Error(), "token") {
		t.Fatalf("bad token error: %v", err)
	}
	if _, err := ReadPullRequests(t.Context(), "o/none", ""); err == nil {
		t.Fatal("missing token should be an error")
	}
}

// The default AI mode sends names and counts only, in a single request.
func TestMetadataOnlyAI(t *testing.T) {
	var gotBody string
	var calls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		mu.Lock()
		gotBody = string(b)
		calls++
		mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"content": []map[string]string{{"type": "text",
			"text": "DESCRIPTION: A small online shop, probably used by shoppers, built with Node.\nDOMAIN: e-commerce; payments; web shop\nCOMPONENTS:\n- Web server\n- Payment integration"}},
			"usage": map[string]int{"input_tokens": 50, "output_tokens": 20}})
	}))
	defer srv.Close()
	t.Setenv("CODEBASE_REPORT_API_BASE", srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	dir := writeRepo(t)
	p, _ := NewProvider("anthropic", "")
	sc := NewScanner(dir, 1<<20)
	sc.Walk()
	deps, _ := ParseManifests(dir, sc.ManifestPaths)
	r := BuildReport(dir, sc, deps, nil)
	ai := NewAIRunner(p, 2)
	sent := ai.RunMetadata(t.Context(), r)
	r.AI = ai.Usage()
	if calls != 1 || r.AI.FilesSent != 0 || r.AI.DocsSent != 0 {
		t.Fatalf("calls %d, usage %+v", calls, r.AI)
	}
	for _, text := range []string{gotBody, sent} {
		if strings.Contains(text, leakyLine) || strings.Contains(text, "takes card payments") || strings.Contains(text, "sk_live") {
			t.Fatal("source or document text reached the AI request")
		}
	}
	if !strings.Contains(sent, "express") || !strings.Contains(sent, "src/") {
		t.Fatalf("prompt is missing names it should send: %s", sent)
	}
	if !strings.Contains(r.Overview, "#### Purpose") || r.AIDomainTags != "e-commerce; payments; web shop" || r.AI.Mode != "names and counts only" {
		t.Fatalf("overview %q tags %q mode %q", r.Overview, r.AIDomainTags, r.AI.Mode)
	}
	row := BuildInventory(r, Inputs{})
	if row.DomainTags != "e-commerce; payments; web shop" || !strings.HasPrefix(row.Description, "A small online shop") {
		t.Fatalf("inventory row not filled from AI: %+v", row)
	}
}

func TestDetailedGitHistory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := writeRepo(t)
	run := func(args ...string) {
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ann", "-c", "user.email=ann@example.com"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("add", "-A")
	run("commit", "-q", "-m", "Add shop for ann@example.com see https://secret.example.com/x?token=abc")
	run("checkout", "-q", "-b", "feature/cart")
	os.WriteFile(filepath.Join(dir, "src", "cart.js"), []byte("module.exports = 1;\n"), 0o644)
	run("add", "-A")
	run("commit", "-q", "-m", "Add cart")
	run("checkout", "-q", "main")

	gs, _ := ReadGit(dir, "salt", false, true)
	if gs == nil || len(gs.CommitList) != 1 || gs.CommitList[0].Files == 0 || gs.CommitList[0].Added == 0 {
		t.Fatalf("commit list: %+v", gs)
	}
	sub := gs.CommitList[0].Subject
	if strings.Contains(sub, "ann@") || strings.Contains(sub, "secret.example") || !strings.Contains(sub, "Add shop") {
		t.Fatalf("subject not cleaned: %q", sub)
	}
	if strings.Contains(gs.CommitList[0].Author, "ann") || !strings.HasPrefix(gs.CommitList[0].Author, "dev-") {
		t.Fatalf("author not anonymous: %q", gs.CommitList[0].Author)
	}
	var feat *BranchInfo
	for i := range gs.BranchList {
		if gs.BranchList[i].Name == "feature/cart" {
			feat = &gs.BranchList[i]
		}
	}
	if feat == nil || feat.Ahead != 1 || feat.Merged || gs.MainBranch != "main" {
		t.Fatalf("branches: %+v main %q", gs.BranchList, gs.MainBranch)
	}
	if g2, _ := ReadGit(dir, "salt", false, false); g2.CommitList[0].Subject != "" {
		t.Fatal("subject kept although messages are off")
	}
	if csv := string(gitHistoryCSV(gs)); strings.Contains(csv, "ann@example.com") || !strings.Contains(csv, "description") {
		t.Fatalf("csv: %s", csv)
	}
}

func TestManyRepos(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	parent := t.TempDir()
	mk := func(name, file, body string) {
		d := filepath.Join(parent, name)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, file), []byte(body), 0o644)
		for _, a := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=a", "-c", "user.email=a@b.c", "commit", "-q", "-m", "init"}} {
			if out, err := exec.Command("git", append([]string{"-C", d}, a...)...).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}
	}
	big := strings.Repeat("def f(x):\n    return x + 1\n", 200)
	for i := 0; i < 12; i++ {
		mk(fmt.Sprintf("py%02d", i), "a.py", big)
	}
	mk("notes", "a.txt", "just text\n")
	os.MkdirAll(filepath.Join(parent, "node_modules", "x", ".git"), 0o755)

	repos := findRepos(parent)
	if len(repos) != 13 {
		t.Fatalf("found %d repos: %v", len(repos), repos)
	}
	out := filepath.Join(t.TempDir(), "out")
	res, err := runMany(options{root: filepath.Join(t.TempDir(), "acme shop"), out: out, noAI: true, concurrency: 2, maxFileSize: 1 << 20, salt: "s"}, repos)
	if err != nil {
		t.Fatal(err)
	}
	samples := 0
	for _, r := range res {
		if r.Sample {
			samples++
			if !r.Meets {
				t.Fatalf("sample picked a repo that fails the 85%% rule: %+v", r)
			}
		}
	}
	if samples < 1 || samples > 3 {
		t.Fatalf("expected about 10%% of tokens in the sample, got %d repos", samples)
	}
	b, _ := os.ReadFile(filepath.Join(out, "manifest.csv"))
	if got := strings.Count(string(b), "\n"); got != 13 { // header + 12 repositories: the text-only "notes" repository has no source and is left out
		t.Fatalf("manifest has %d lines: %s", got, b)
	}
	for _, f := range []string{"acme-shop-codebase-report.zip", filepath.Join("py03", "report.md")} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Fatal(err)
		}
	}
	again := append([]RepoResult(nil), res...)
	for i := range again {
		again[i].Sample = false
	}
	pickSample(again)
	for i := range res {
		if res[i].Sample != again[i].Sample {
			t.Fatal("sample pick is not repeatable")
		}
	}
}
