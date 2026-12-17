package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleRepo(t *testing.T) (string, *Report) {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"src/app/main.go":      "package main\n// contact: dev@example.com\nfunc main() {}\n",
		"src/app/util.go":      "package main\nfunc helper() int { return 1 }\n",
		"src/db/store.go":      "package db\nfunc Open() {}\n",
		"src/config/keys.go":   "package config\nconst password = \"hunter2hunter2hunter2\"\n",
		"src/config/token.pem": "-----BEGIN PRIVATE KEY-----\nabc\n",
		"web/page.js":          "console.log('hi')\n",
	}
	var infos []*FileInfo
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(c), 0o644)
		lang := "Go"
		if strings.HasSuffix(p, ".js") {
			lang = "JavaScript"
		}
		infos = append(infos, &FileInfo{Path: p, Language: lang, Kind: kindCode, Lines: 3, Code: 3, Bytes: int64(len(c)), Tokens: 10})
	}
	os.MkdirAll(filepath.Join(root, "docs", "empty"), 0o755) // a folder with no file in it
	r := &Report{Repository: "demo", Files: infos}
	r.Folders = buildFolders([]string{"src", "src/app", "src/db", "src/config", "web", "docs", "docs/empty"}, infos)
	return root, r
}

func TestFoldersKeepEmptyOnes(t *testing.T) {
	_, r := sampleRepo(t)
	have := map[string]FolderInfo{}
	for _, f := range r.Folders {
		have[f.Path] = f
	}
	for _, want := range []string{"src", "src/app", "docs", "docs/empty", "web"} {
		if _, ok := have[want]; !ok {
			t.Errorf("folder %q missing from the structure", want)
		}
	}
	if have["docs/empty"].Files != 0 || have["src/app"].Files != 2 {
		t.Errorf("file counts wrong: %+v %+v", have["docs/empty"], have["src/app"])
	}
}

func TestSampleSharesOnlySafeFilesAndKeepsTree(t *testing.T) {
	root, r := sampleRepo(t)
	out := t.TempDir()
	r.samplePicks = []string{"src/app/main.go", "src/config/keys.go", "src/config/token.pem", "not/in/repo.go", "web/page.js"}
	if err := shareSample(root, out, r, "seed"); err != nil {
		t.Fatal(err)
	}
	read := func(p string) (string, error) {
		b, err := os.ReadFile(filepath.Join(out, sampleDirName, filepath.FromSlash(p)))
		return string(b), err
	}
	got, err := read("src/app/main.go")
	if err != nil {
		t.Fatalf("a normal picked file was not copied: %v", err)
	}
	if strings.Contains(got, "dev@example.com") || !strings.Contains(got, "[email removed]") {
		t.Errorf("email address not removed: %q", got)
	}
	if _, err := read("src/config/keys.go"); err == nil {
		t.Error("a file holding a hard-coded password was copied")
	}
	if _, err := read("src/config/token.pem"); err == nil {
		t.Error("a key file was copied")
	}
	if _, err := read("not/in/repo.go"); err == nil {
		t.Error("a path outside the counted files was copied")
	}
	if _, err := read("web/page.js"); err == nil {
		t.Error("web/page.js is the fourth pick and should be over the budget of three files")
	}
	folders := strings.Join(sampleFolderNames(out), ",")
	for _, want := range []string{"docs/empty", "src/db", "src/config"} {
		if !strings.Contains(folders, want) {
			t.Errorf("the sample tree lacks the folder %q: %s", want, folders)
		}
	}
	s := r.SampleShare
	if s == nil || s.Files != 1 || s.LeftOut != 2 || s.ByAgent != 3 {
		t.Errorf("SampleShare = %+v", s)
	}
	status := map[string]string{}
	for _, f := range r.FileSample.Files {
		status[f.Path] = f.Copied
	}
	if status["src/config/keys.go"] != "left out: looks like it holds a secret" || status["src/config/token.pem"] == "yes" {
		t.Errorf("statuses: %v", status)
	}
	// the zip keeps the empty folder as an entry
	os.WriteFile(filepath.Join(out, sampleCandidatesTxt), []byte("a.go | Go | 1 | 1\n"), 0o644)
	zp := filepath.Join(t.TempDir(), "z.zip")
	if err := zipFolder(out, zp, nil); err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.OpenReader(zp)
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if names[sampleCandidatesTxt] {
		t.Error("the candidate list is a working file and must not be in the zip")
	}
	if !names["sample/docs/empty/"] || !names["sample/src/app/main.go"] {
		t.Errorf("zip entries: %v", names)
	}
}

func TestSampleFallsBackToRulePicks(t *testing.T) {
	root, r := sampleRepo(t)
	out := t.TempDir()
	if err := shareSample(root, out, r, "seed"); err != nil { // the agent chose nothing
		t.Fatal(err)
	}
	if s := r.SampleShare; s == nil || !s.Fallback || s.Files == 0 {
		t.Errorf("fallback share = %+v", s)
	}
}

func TestAnswerSampleField(t *testing.T) {
	m := parseMetaAnswer("DESCRIPTION: A shop.\nSAMPLE:\n- a/b.go\n- c/d.go\nCOMPONENTS:\n- x")
	if len(m.Sample) != 2 || m.Sample[0] != "a/b.go" || len(m.Comps) != 1 {
		t.Errorf("parsed %+v", m)
	}
}

func TestFolderSectionInReport(t *testing.T) {
	_, r := sampleRepo(t)
	var b strings.Builder
	w := func(f string, a ...any) { b.WriteString(fmt.Sprintf(f, a...)) }
	renderFolders(w, r)
	out := b.String()
	if !strings.Contains(out, "Folder structure") || !strings.Contains(out, "empty/") || !strings.Contains(out, "no files directly inside") {
		t.Errorf("folder section: %s", out)
	}
}

func TestDocsAreShared(t *testing.T) {
	root := t.TempDir()
	write := func(p, c string) {
		full := filepath.Join(root, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(c), 0o644)
	}
	write("README.md", "# Demo\nContact me@example.com\n")
	write("docs/guide.md", "# Guide\n")
	write("docs/secrets.md", "api_key = \"abcdefghijklmnopqrstuvwx1234\"\n")
	write("src/a.go", "package a\n")
	r := &Report{Repository: "demo", Files: []*FileInfo{
		{Path: "README.md", Kind: kindDocs, Language: "Markdown"},
		{Path: "docs/guide.md", Kind: kindDocs, Language: "Markdown"},
		{Path: "docs/secrets.md", Kind: kindDocs, Language: "Markdown"},
		{Path: "src/a.go", Kind: kindCode, Language: "Go", Code: 1, Lines: 1},
	}}
	out := t.TempDir()
	shareDocs(root, out, r)
	got := strings.Join(r.SampleShare.DocFiles, ",")
	if got != "README.md,docs/guide.md" || r.SampleShare.DocsLeftOut != 1 {
		t.Fatalf("docs shared = %q, left out %d", got, r.SampleShare.DocsLeftOut)
	}
	b, _ := os.ReadFile(filepath.Join(out, "sample", "README.md"))
	if strings.Contains(string(b), "me@example.com") {
		t.Error("email left in a shared doc")
	}
	if _, err := os.Stat(filepath.Join(out, "sample", "docs", "secrets.md")); err == nil {
		t.Error("a doc holding a secret was copied")
	}
}

func TestConfigFilesCanBePickedButLockfilesNot(t *testing.T) {
	root := t.TempDir()
	for p, c := range map[string]string{"package.json": "{\"name\":\"x\"}\n", "package-lock.json": "{}\n", "main.go": "package main\n"} {
		os.WriteFile(filepath.Join(root, p), []byte(c), 0o644)
	}
	r := &Report{Repository: "demo", Files: []*FileInfo{
		{Path: "package.json", Kind: kindConfig, Language: "JSON", Bytes: 14, Lines: 1},
		{Path: "package-lock.json", Kind: kindConfig, Language: "JSON", Bytes: 3, Lines: 1},
		{Path: "main.go", Kind: kindCode, Language: "Go", Bytes: 13, Lines: 1, Code: 1},
	}}
	r.Folders = buildFolders(nil, r.Files)
	r.samplePicks = []string{"package.json", "package-lock.json", "main.go"}
	out := t.TempDir()
	if err := shareSample(root, out, r, "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "sample", "package.json")); err != nil {
		t.Errorf("config pick not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "sample", "package-lock.json")); err == nil {
		t.Error("lockfile was copied")
	}
}
