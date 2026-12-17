package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func commitWith(t *testing.T, dir, author, msg string) {
	t.Helper()
	f := filepath.Join(dir, fmt.Sprintf("f%d.txt", len(msg)+len(author)))
	os.WriteFile(f, []byte(msg+author), 0o644)
	for _, a := range [][]string{{"add", "-A"}, {"-c", "user.name=" + author, "-c", "user.email=a@b.c", "commit", "-q", "-m", msg}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
}

func TestAgentEvidenceCountsTrailersOnly(t *testing.T) {
	parent := t.TempDir()
	d := gitRepo(t, parent, "r", "") // one plain commit
	commitWith(t, d, "Dev One", "add checkout\n\nCo-Authored-By: Claude <noreply@anthropic.com>")
	commitWith(t, d, "Dev Two", "fix bug\n\nGenerated with Claude Code")
	commitWith(t, d, "Dev Three", "tweak\n\nCo-authored-by: Copilot <copilot@github.com>")
	commitWith(t, d, "dependabot[bot]", "bump lodash")
	commitWith(t, d, "Dev Four", "plain human commit mentioning claude in passing")
	gs, _ := ReadGit(d, "salt", false, false)
	if gs == nil || gs.Commits != 6 {
		t.Fatalf("git read failed: %+v", gs)
	}
	if gs.AgentCommits != 3 {
		t.Errorf("AgentCommits = %d, want 3", gs.AgentCommits)
	}
	if gs.AutomationCommits != 1 {
		t.Errorf("AutomationCommits = %d, want 1", gs.AutomationCommits)
	}
	if len(gs.AgentTools) != 2 || gs.AgentTools[0].Name != "Claude" || gs.AgentTools[0].Count != 2 {
		t.Errorf("AgentTools = %+v", gs.AgentTools)
	}
	if l := gs.agentLine(); !strings.Contains(l, "3 of 6 commits (50%)") || strings.Contains(l, "@") {
		t.Errorf("agentLine = %q", l)
	}
	js := fmt.Sprintf("%+v", gs)
	if strings.Contains(js, "anthropic.com") || strings.Contains(js, "copilot@github") {
		t.Error("a trailer address was kept in the git stats")
	}
}

func TestRepoMetaFromGitHub(t *testing.T) {
	answer := `{"data":{"repository":{"isFork":true,"isPrivate":false,"visibility":"PUBLIC","isArchived":false,"parent":{"nameWithOwner":"upstream/proj","isPrivate":false},"licenseInfo":{"spdxId":"MIT"}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, answer) }))
	defer srv.Close()
	t.Setenv("CODEBASE_REPORT_GITHUB_API_BASE", srv.URL)
	m, err := ReadRepoMeta(context.Background(), "acme/proj-fork", "tok")
	if err != nil || m == nil {
		t.Fatalf("meta: %v %v", m, err)
	}
	if m.Visibility != "public" || !m.Fork || m.ForkOf != "upstream/proj" || m.License != "MIT" {
		t.Errorf("meta = %+v", m)
	}
	if l := m.originLine(); !strings.Contains(l, "public repository") || !strings.Contains(l, "fork of the public project upstream/proj") || !strings.Contains(l, "MIT") {
		t.Errorf("originLine = %q", l)
	}
	// a private parent is never named
	answer = `{"data":{"repository":{"isFork":true,"isPrivate":true,"visibility":"PRIVATE","isArchived":true,"parent":{"nameWithOwner":"secret/inner","isPrivate":true},"licenseInfo":null}}}`
	m2, err := ReadRepoMeta(context.Background(), "acme/other", "tok")
	if err != nil || m2 == nil || m2.ForkOf != "" || !m2.Archived || strings.Contains(m2.originLine(), "secret/inner") {
		t.Errorf("private parent: %+v %v", m2, err)
	}
	// an answer without visibility (a test server) is unknown, not an error
	answer = `{"data":{"repository":{"pullRequests":{}}}}`
	if m3, err := ReadRepoMeta(context.Background(), "acme/none", "tok"); err != nil || m3 != nil {
		t.Errorf("unknown answer should be nil, nil: %v %v", m3, err)
	}
}

func TestCleanDocRemovesLinksCodeAndSecrets(t *testing.T) {
	in := "# Title\n\nA jobs site. Docs at https://x.example.com/a and ops@example.com.\n\n```\nsecret code\n```\n![badge](http://b/img.svg)\nAPI_KEY=abc123abc123\nToken abcdefghijklmnopqrstuvwxyz0123 end\n[readme link](http://y) stays as text."
	out := cleanDoc(in, 500)
	for _, bad := range []string{"https", "example.com", "ops@", "secret code", "badge", "API_KEY", "abcdefghijklmnopqrstuvwxyz0123"} {
		if strings.Contains(out, bad) {
			t.Errorf("cleanDoc kept %q: %q", bad, out)
		}
	}
	for _, want := range []string{"Title", "A jobs site", "readme link stays as text"} {
		if !strings.Contains(out, want) {
			t.Errorf("cleanDoc lost %q: %q", want, out)
		}
	}
}

func TestExcerptCopyIsFlagged(t *testing.T) {
	r := &Report{Repository: "demo", excerpts: []DocExcerpt{{Path: "README.md", Text: "This service handles every cart and payment request for the online shop and its staff."}}}
	if w := excerptCopyWarnings(r, "It handles every cart and payment request for the online shop and its staff, probably."); len(w) != 1 {
		t.Errorf("a copied README run was not flagged: %v", w)
	}
	if w := excerptCopyWarnings(r, "A checkout back end for a shop; it processes baskets and takes card payments."); len(w) != 0 {
		t.Errorf("a paraphrase was flagged: %v", w)
	}
}

func TestHedgingIsFlagged(t *testing.T) {
	r := &Report{Repository: "demo"}
	for _, bad := range []string{"This is probably a shop.", "Per the README it syncs jobs.", "The README says it is a CLI.", "It appears to be an API."} {
		if len(hedgeWarnings(r, bad)) != 1 {
			t.Errorf("not flagged: %q", bad)
		}
	}
	if w := hedgeWarnings(r, "A checkout service for an online shop, written in Go."); len(w) != 0 {
		t.Errorf("a plain statement was flagged: %v", w)
	}
}
