package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Kinds of file. Only "code" files get AI summaries; "docs" get doc summaries.
const (
	kindCode   = "code"
	kindMarkup = "markup"
	kindDocs   = "docs"
	kindConfig = "config"
	kindData   = "data"
	kindOther  = "other"
)

type langDef struct {
	Name       string
	Kind       string
	Line       []string
	BlockStart string
	BlockEnd   string
}

var (
	cLike   = langDef{Line: []string{"//"}, BlockStart: "/*", BlockEnd: "*/"}
	hashCom = langDef{Line: []string{"#"}}
	// COBOL, RPG and DDS mark a comment with * (in column 7) or *>.
	cobolCom = langDef{Line: []string{"*>", "*"}}
)

func ld(name, kind string, base langDef) langDef {
	base.Name, base.Kind = name, kind
	return base
}

var langByExt = map[string]langDef{
	".go": ld("Go", kindCode, cLike), ".js": ld("JavaScript", kindCode, cLike), ".mjs": ld("JavaScript", kindCode, cLike),
	".cjs": ld("JavaScript", kindCode, cLike), ".jsx": ld("JavaScript (JSX)", kindCode, cLike), ".ts": ld("TypeScript", kindCode, cLike),
	".tsx": ld("TypeScript (TSX)", kindCode, cLike), ".java": ld("Java", kindCode, cLike), ".kt": ld("Kotlin", kindCode, cLike),
	".kts": ld("Kotlin", kindCode, cLike), ".scala": ld("Scala", kindCode, cLike), ".c": ld("C", kindCode, cLike),
	".h": ld("C/C++ header", kindCode, cLike), ".cc": ld("C++", kindCode, cLike), ".cpp": ld("C++", kindCode, cLike),
	".cxx": ld("C++", kindCode, cLike), ".hpp": ld("C/C++ header", kindCode, cLike), ".cs": ld("C#", kindCode, cLike),
	".swift": ld("Swift", kindCode, cLike), ".m": ld("Objective-C", kindCode, cLike), ".mm": ld("Objective-C", kindCode, cLike),
	".rs": ld("Rust", kindCode, cLike), ".dart": ld("Dart", kindCode, cLike), ".php": ld("PHP", kindCode, langDef{Line: []string{"//", "#"}, BlockStart: "/*", BlockEnd: "*/"}),
	".py": ld("Python", kindCode, langDef{Line: []string{"#"}, BlockStart: `"""`, BlockEnd: `"""`}),
	".rb": ld("Ruby", kindCode, langDef{Line: []string{"#"}, BlockStart: "=begin", BlockEnd: "=end"}),
	".sh": ld("Shell", kindCode, hashCom), ".bash": ld("Shell", kindCode, hashCom), ".zsh": ld("Shell", kindCode, hashCom),
	".ps1": ld("PowerShell", kindCode, langDef{Line: []string{"#"}, BlockStart: "<#", BlockEnd: "#>"}),
	".pl":  ld("Perl", kindCode, hashCom), ".r": ld("R", kindCode, hashCom), ".jl": ld("Julia", kindCode, hashCom),
	".ex": ld("Elixir", kindCode, hashCom), ".exs": ld("Elixir", kindCode, hashCom), ".erl": ld("Erlang", kindCode, langDef{Line: []string{"%"}}),
	".hs":     ld("Haskell", kindCode, langDef{Line: []string{"--"}, BlockStart: "{-", BlockEnd: "-}"}),
	".lua":    ld("Lua", kindCode, langDef{Line: []string{"--"}, BlockStart: "--[[", BlockEnd: "]]"}),
	".sql":    ld("SQL", kindCode, langDef{Line: []string{"--"}, BlockStart: "/*", BlockEnd: "*/"}),
	".vue":    ld("Vue", kindCode, langDef{Line: []string{"//"}, BlockStart: "<!--", BlockEnd: "-->"}),
	".svelte": ld("Svelte", kindCode, langDef{Line: []string{"//"}, BlockStart: "<!--", BlockEnd: "-->"}),
	".groovy": ld("Groovy", kindCode, cLike), ".gradle": ld("Gradle", kindConfig, cLike), ".tf": ld("Terraform", kindCode, langDef{Line: []string{"#", "//"}, BlockStart: "/*", BlockEnd: "*/"}),
	".proto": ld("Protocol Buffers", kindCode, cLike), ".graphql": ld("GraphQL", kindCode, hashCom), ".gql": ld("GraphQL", kindCode, hashCom),
	".sol": ld("Solidity", kindCode, cLike), ".zig": ld("Zig", kindCode, langDef{Line: []string{"//"}}), ".nim": ld("Nim", kindCode, hashCom),
	".html": ld("HTML", kindMarkup, langDef{BlockStart: "<!--", BlockEnd: "-->"}), ".htm": ld("HTML", kindMarkup, langDef{BlockStart: "<!--", BlockEnd: "-->"}),
	".css": ld("CSS", kindMarkup, langDef{BlockStart: "/*", BlockEnd: "*/"}), ".scss": ld("SCSS", kindMarkup, cLike), ".sass": ld("Sass", kindMarkup, cLike),
	".less": ld("Less", kindMarkup, cLike),
	".md":   ld("Markdown", kindDocs, langDef{}), ".mdx": ld("Markdown", kindDocs, langDef{}), ".rst": ld("reStructuredText", kindDocs, langDef{}),
	".txt": ld("Text", kindDocs, langDef{}), ".adoc": ld("AsciiDoc", kindDocs, langDef{}),
	".json": ld("JSON", kindConfig, langDef{}), ".yaml": ld("YAML", kindConfig, hashCom), ".yml": ld("YAML", kindConfig, hashCom),
	".toml": ld("TOML", kindConfig, hashCom), ".xml": ld("XML", kindConfig, langDef{BlockStart: "<!--", BlockEnd: "-->"}),
	".ini": ld("INI", kindConfig, langDef{Line: []string{";", "#"}}), ".cfg": ld("INI", kindConfig, langDef{Line: []string{";", "#"}}),
	".properties": ld("Properties", kindConfig, langDef{Line: []string{"#", "!"}}), ".env.example": ld("Env template", kindConfig, hashCom),
	".csv": ld("CSV", kindData, langDef{}), ".tsv": ld("TSV", kindData, langDef{}), ".lock": ld("Lockfile", kindData, langDef{}),
	".svg": ld("SVG", kindData, langDef{}),
	".cu":  ld("CUDA", kindCode, cLike), ".cuh": ld("CUDA header", kindCode, cLike), ".hip": ld("HIP", kindCode, cLike),
	".cl": ld("OpenCL", kindCode, cLike),
	// Legacy and IBM i source. Comment rules are the usual ones for each language.
	".cbl": ld("COBOL", kindCode, cobolCom), ".cob": ld("COBOL", kindCode, cobolCom), ".cobol": ld("COBOL", kindCode, cobolCom),
	".cpy": ld("COBOL copybook", kindCode, cobolCom), ".pco": ld("COBOL", kindCode, cobolCom),
	".rpg": ld("RPG", kindCode, cobolCom), ".rpgle": ld("RPG", kindCode, langDef{Line: []string{"//", "*"}}),
	".sqlrpgle": ld("RPG", kindCode, langDef{Line: []string{"//", "*"}}), ".clle": ld("CL", kindCode, langDef{BlockStart: "/*", BlockEnd: "*/"}),
	".clp": ld("CL", kindCode, langDef{BlockStart: "/*", BlockEnd: "*/"}), ".dspf": ld("IBM i display file", kindCode, cobolCom),
	".prtf": ld("IBM i print file", kindCode, cobolCom), ".pf": ld("IBM i file definition", kindCode, cobolCom),
	".lf": ld("IBM i file definition", kindCode, cobolCom), ".jcl": ld("JCL", kindCode, langDef{Line: []string{"//*"}}),
	".pli": ld("PL/I", kindCode, langDef{BlockStart: "/*", BlockEnd: "*/"}), ".f90": ld("Fortran", kindCode, langDef{Line: []string{"!"}}),
	".for": ld("Fortran", kindCode, langDef{Line: []string{"!", "C "}}), ".pas": ld("Pascal", kindCode, langDef{Line: []string{"//"}, BlockStart: "{", BlockEnd: "}"}),
	".vb": ld("Visual Basic", kindCode, langDef{Line: []string{"'"}}), ".asm": ld("Assembly", kindCode, langDef{Line: []string{";"}}),
}

var langByName = map[string]langDef{
	"dockerfile": ld("Dockerfile", kindCode, hashCom), "makefile": ld("Makefile", kindCode, hashCom),
	"jenkinsfile": ld("Groovy", kindCode, cLike), "gemfile": ld("Ruby", kindConfig, hashCom),
	"rakefile": ld("Ruby", kindCode, hashCom), "procfile": ld("Procfile", kindConfig, hashCom),
	"package-lock.json": ld("Lockfile", kindData, langDef{}), "yarn.lock": ld("Lockfile", kindData, langDef{}),
	"pnpm-lock.yaml": ld("Lockfile", kindData, langDef{}), "go.sum": ld("Lockfile", kindData, langDef{}),
	"poetry.lock": ld("Lockfile", kindData, langDef{}), "cargo.lock": ld("Lockfile", kindData, langDef{}),
	"composer.lock": ld("Lockfile", kindData, langDef{}), "gemfile.lock": ld("Lockfile", kindData, langDef{}),
	"go.mod": ld("Go module", kindConfig, cLike), "license": ld("Licence", kindDocs, langDef{}),
	"licence": ld("Licence", kindDocs, langDef{}), "copying": ld("Licence", kindDocs, langDef{}),
}

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, "target": true,
	".venv": true, "venv": true, "env": true, "__pycache__": true, ".next": true, ".nuxt": true, ".idea": true,
	".vscode": true, ".gradle": true, "bin": true, "obj": true, "coverage": true, ".pytest_cache": true,
	".mypy_cache": true, ".tox": true, "bower_components": true, ".terraform": true, "Pods": true,
	".dart_tool": true, ".cache": true, "out": true, ".svelte-kit": true, ".turbo": true,
}

// Hidden folders that matter for the report.
var keepHidden = map[string]bool{".github": true, ".circleci": true, ".gitlab": true, ".husky": true, ".devcontainer": true}

var manifestNames = map[string]bool{
	"package.json": true, "requirements.txt": true, "pyproject.toml": true, "pipfile": true, "go.mod": true,
	"cargo.toml": true, "pom.xml": true, "build.gradle": true, "build.gradle.kts": true, "gemfile": true,
	"composer.json": true, "setup.py": true,
}

type FileInfo struct {
	Path        string `json:"path"`
	Language    string `json:"language"`
	Kind        string `json:"kind"`
	Lines       int    `json:"lines"`
	Code        int    `json:"code"`
	Comment     int    `json:"comment"`
	Blank       int    `json:"blank"`
	Bytes       int64  `json:"bytes"`
	IsTest      bool   `json:"is_test,omitempty"`
	Tokens      int    `json:"tokens,omitempty"`
	TokensExact bool   `json:"tokens_exact,omitempty"`
	Generated   bool   `json:"generated,omitempty"`
	Purpose     string `json:"purpose,omitempty"`

	abs  string
	hash string
}

type Totals struct {
	Files           int   `json:"files"`
	Folders         int   `json:"folders"`
	Bytes           int64 `json:"bytes"`
	Lines           int   `json:"lines"`
	Code            int   `json:"code_lines"`
	Comment         int   `json:"comment_lines"`
	Blank           int   `json:"blank_lines"`
	SkippedBinary   int   `json:"skipped_binary"`
	SkippedLarge    int   `json:"skipped_large"`
	EnvFilesNotRead int   `json:"env_files_not_read"`
}

type Scanner struct {
	Root          string
	MaxSize       int64
	Files         []*FileInfo
	Totals        Totals
	ManifestPaths []string
	Det           *Detector
	Leak          *LeakIndex
	ignore        []ignorePattern

	// sink, when set, makes Walk a quick pass for the leak check: it applies the same file
	// rules but only hands each code, document and markup file to sink (no detection).
	sink func(data []byte)
	// Dirs lists every folder the walk entered (relative paths), empty ones included.
	Dirs []string
}

func NewScanner(root string, maxSize int64) *Scanner {
	s := &Scanner{Root: root, MaxSize: maxSize, Det: NewDetector(), Leak: NewLeakIndex()}
	s.ignore = loadGitignore(filepath.Join(root, ".gitignore"))
	return s
}

func (s *Scanner) Walk() error {
	return filepath.WalkDir(s.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped, not fatal
		}
		rel, _ := filepath.Rel(s.Root, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if skipDirs[name] || (strings.HasPrefix(name, ".") && !keepHidden[name]) || s.ignored(rel, true) {
				return filepath.SkipDir
			}
			s.Totals.Folders++
			s.Dirs = append(s.Dirs, rel)
			return nil
		}
		if !d.Type().IsRegular() || s.ignored(rel, false) {
			return nil
		}
		lower := strings.ToLower(name)
		if lower == ".env" || (strings.HasPrefix(lower, ".env.") && !isEnvTemplate(lower)) {
			s.Totals.EnvFilesNotRead++ // may hold real secrets: never opened
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		s.Totals.Bytes += info.Size()
		if info.Size() > s.MaxSize {
			s.Totals.SkippedLarge++
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		if isBinary(data) {
			s.Totals.SkippedBinary++
			return nil
		}
		if s.sink != nil {
			if k := detectLang(name).Kind; k == kindCode || k == kindDocs || k == kindMarkup {
				s.sink(data)
			}
			return nil
		}
		lang := detectLang(name)
		fi := &FileInfo{Path: rel, Language: lang.Name, Kind: lang.Kind, Bytes: info.Size(), abs: p}
		sum := sha256.Sum256(data)
		fi.hash = hex.EncodeToString(sum[:])
		countLines(fi, data, lang)
		fi.IsTest = isTestPath(rel)
		fi.Tokens = estimateTokens(data)
		fi.Generated = looksGenerated(name, data)
		s.Files = append(s.Files, fi)

		s.Totals.Files++
		s.Totals.Lines += fi.Lines
		s.Totals.Code += fi.Code
		s.Totals.Comment += fi.Comment
		s.Totals.Blank += fi.Blank

		if manifestNames[lower] || strings.HasPrefix(lower, "requirements") && strings.HasSuffix(lower, ".txt") {
			s.ManifestPaths = append(s.ManifestPaths, p)
		}
		s.Det.ScanFile(fi, data)
		if fi.Kind == kindCode || fi.Kind == kindDocs || fi.Kind == kindMarkup {
			s.Leak.AddSource(data)
		}
		return nil
	})
}

func isEnvTemplate(lower string) bool {
	for _, t := range []string{"example", "sample", "template", "dist"} {
		if strings.Contains(lower, t) {
			return true
		}
	}
	return false
}

func detectLang(name string) langDef {
	lower := strings.ToLower(name)
	if l, ok := langByName[lower]; ok {
		return l
	}
	if strings.HasPrefix(lower, "dockerfile") {
		return langByName["dockerfile"]
	}
	if strings.HasPrefix(lower, "license") || strings.HasPrefix(lower, "licence") {
		return langByName["license"]
	}
	if strings.HasPrefix(lower, ".env") {
		return langByExt[".env.example"]
	}
	if l, ok := langByExt[strings.ToLower(path.Ext(lower))]; ok {
		return l
	}
	return langDef{Name: "Other", Kind: kindOther}
}

func isBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

func countLines(fi *FileInfo, data []byte, l langDef) {
	if len(data) == 0 {
		return
	}
	inBlock := false
	for _, raw := range strings.Split(string(data), "\n") {
		fi.Lines++
		t := strings.TrimSpace(raw)
		if t == "" {
			fi.Blank++
			continue
		}
		if inBlock {
			fi.Comment++
			if l.BlockEnd != "" && strings.Contains(t, l.BlockEnd) {
				inBlock = false
			}
			continue
		}
		isComment := false
		for _, c := range l.Line {
			if strings.HasPrefix(t, c) {
				isComment = true
				break
			}
		}
		if !isComment && l.BlockStart != "" && strings.HasPrefix(t, l.BlockStart) {
			isComment = true
			rest := t[len(l.BlockStart):]
			if !strings.Contains(rest, l.BlockEnd) {
				inBlock = true
			}
		}
		if isComment {
			fi.Comment++
		} else {
			fi.Code++
		}
	}
	// A trailing newline produces one empty "line" that isn't really there.
	if strings.HasSuffix(string(data), "\n") {
		fi.Lines--
		fi.Blank--
	}
}

func isTestPath(rel string) bool {
	l := strings.ToLower(rel)
	base := path.Base(l)
	for _, seg := range []string{"/test/", "/tests/", "/__tests__/", "/spec/", "/specs/", "/e2e/"} {
		if strings.Contains("/"+l, seg) {
			return true
		}
	}
	switch {
	case strings.HasSuffix(base, "_test.go"), strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py"),
		strings.HasSuffix(base, "_test.py"), strings.Contains(base, ".test."), strings.Contains(base, ".spec."),
		strings.HasSuffix(base, "test.java"), strings.HasSuffix(base, "tests.cs"), strings.HasSuffix(base, "_spec.rb"):
		return true
	}
	return false
}

// --- minimal .gitignore support (root file only) ---

type ignorePattern struct {
	pat     string
	dirOnly bool
	hasPath bool
}

func loadGitignore(p string) []ignorePattern {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var out []ignorePattern
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		ip := ignorePattern{}
		if strings.HasSuffix(line, "/") {
			ip.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		line = strings.TrimPrefix(line, "**/")
		if strings.Contains(line, "/") {
			ip.hasPath = true
			line = strings.TrimPrefix(line, "/")
		}
		ip.pat = line
		out = append(out, ip)
	}
	return out
}

func (s *Scanner) ignored(rel string, isDir bool) bool {
	base := path.Base(rel)
	for _, ip := range s.ignore {
		if ip.dirOnly && !isDir {
			continue
		}
		target := base
		if ip.hasPath {
			target = rel
		}
		if ok, _ := path.Match(ip.pat, target); ok {
			return true
		}
	}
	return false
}

// LangStat is one row of the language table.
type LangStat struct {
	Language string  `json:"language"`
	Files    int     `json:"files"`
	Code     int     `json:"code_lines"`
	Share    float64 `json:"share_of_code"`
}

func languageStats(files []*FileInfo) []LangStat {
	m := map[string]*LangStat{}
	total := 0
	for _, f := range files {
		if f.Kind != kindCode && f.Kind != kindMarkup {
			continue
		}
		ls := m[f.Language]
		if ls == nil {
			ls = &LangStat{Language: f.Language}
			m[f.Language] = ls
		}
		ls.Files++
		ls.Code += f.Code
		total += f.Code
	}
	var out []LangStat
	for _, ls := range m {
		if total > 0 {
			ls.Share = float64(ls.Code) / float64(total)
		}
		out = append(out, *ls)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code > out[j].Code })
	return out
}
