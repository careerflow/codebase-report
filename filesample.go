package main

import (
	"bytes"
	"encoding/csv"
	"hash/fnv"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

// A file sample is a "mini version" of the codebase: about 10% of the counted
// files, picked so the mix of languages, folders and file sizes matches the whole.
// It lists paths and counts only. The buyer asks for these files afterwards; this
// tool never copies a file's contents.

const sampleShare = 0.10

type SampleFile struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Folder   string `json:"top_folder"`
	Lines    int    `json:"lines"`
	Tokens   int    `json:"tokens"`
	IsTest   bool   `json:"is_test,omitempty"`
	Why      string `json:"why"`
	// Copied says whether the file itself is in the sample folder: "yes", or the reason it
	// was left out. Empty when the seller did not agree to share file contents.
	Copied string `json:"copied,omitempty"`
}

type SampleLang struct {
	Language     string `json:"language"`
	Files        int    `json:"files"`
	SampleFiles  int    `json:"sample_files"`
	Tokens       int    `json:"tokens"`
	SampleTokens int    `json:"sample_tokens"`
}

type FileSample struct {
	Eligible     int          `json:"eligible_files"`
	Picked       int          `json:"sample_files"`
	FilePct      float64      `json:"sample_file_pct"`
	Tokens       int          `json:"eligible_tokens"`
	SampleTokens int          `json:"sample_tokens"`
	TokenPct     float64      `json:"sample_token_pct"`
	ByLanguage   []SampleLang `json:"by_language"`
	Files        []SampleFile `json:"files"`
	Method       string       `json:"method"`
}

func topFolder(p string) string {
	p = strings.TrimPrefix(path.Clean(strings.ReplaceAll(p, "\\", "/")), "./")
	if i := strings.Index(p, "/"); i > 0 {
		return p[:i]
	}
	return "(root)"
}

// BuildFileSample picks every tenth counted file from a list ordered by language,
// then top folder, then size (systematic sampling with a seeded start), so each
// language, folder and size band is represented in proportion. A language that
// still has no file gets its middle-sized one. Same input and seed give the same list.
func BuildFileSample(r *Report, seed string, share float64, limit int) *FileSample {
	pool := samplePool(r)
	if len(pool) == 0 {
		return nil
	}
	sort.Slice(pool, func(i, j int) bool {
		a, b := pool[i], pool[j]
		if a.Language != b.Language {
			return a.Language < b.Language
		}
		if fa, fb := topFolder(a.Path), topFolder(b.Path); fa != fb {
			return fa < fb
		}
		if a.Tokens != b.Tokens {
			return a.Tokens < b.Tokens
		}
		return a.Path < b.Path
	})
	n := int(math.Ceil(float64(len(pool)) * share))
	if limit > 0 && n > limit {
		n = limit
	}
	if n < 1 {
		n = 1
	}
	h := fnv.New32a()
	h.Write([]byte(seed))
	step := float64(len(pool)) / float64(n)
	start := float64(h.Sum32()%1000) / 1000 * step
	picked := map[int]string{}
	for i := 0; i < n; i++ {
		k := int(start + float64(i)*step)
		if k >= len(pool) {
			k = len(pool) - 1
		}
		picked[k] = "spread pick"
	}
	// Make sure no language is missing.
	have := map[string]bool{}
	for k := range picked {
		have[pool[k].Language] = true
	}
	for lo := 0; lo < len(pool); {
		hi := lo
		for hi < len(pool) && pool[hi].Language == pool[lo].Language {
			hi++
		}
		if !have[pool[lo].Language] {
			grp := make([]int, 0, hi-lo)
			for k := lo; k < hi; k++ {
				grp = append(grp, k)
			}
			sort.Slice(grp, func(a, b int) bool { return pool[grp[a]].Tokens < pool[grp[b]].Tokens })
			picked[grp[len(grp)/2]] = "language coverage"
		}
		lo = hi
	}
	return summariseSample(pool, picked, "Every tenth counted file from a list ordered by language, top folder and size, with a start point fixed by a seed, so the sample follows the mix of the whole codebase. Languages the spread missed get their middle-sized file.")
}

// samplePool is the counted files a sample can be drawn from.
func samplePool(r *Report) []*FileInfo {
	var pool []*FileInfo
	for _, f := range r.Files {
		if excludeReason(f) == "" {
			pool = append(pool, f)
		}
	}
	return pool
}

// SampleFromPaths builds the sample from a list of chosen paths (for example the files
// the seller's agent picked). Paths that are not counted files are ignored. It returns
// nil when none is usable.
func SampleFromPaths(r *Report, paths []string, why, method string) *FileSample {
	pool := samplePool(r)
	sort.Slice(pool, func(i, j int) bool { return pool[i].Path < pool[j].Path })
	want := map[string]bool{}
	for _, p := range paths {
		want[strings.TrimPrefix(path.Clean(strings.ReplaceAll(p, "\\", "/")), "./")] = true
	}
	picked := map[int]string{}
	for k, f := range pool {
		if want[f.Path] {
			picked[k] = why
		}
	}
	var cfg []*FileInfo
	for _, f := range configPool(r) {
		if want[f.Path] {
			cfg = append(cfg, f)
		}
	}
	if len(picked) == 0 && len(cfg) == 0 {
		return nil
	}
	fs := summariseSample(pool, picked, method)
	for _, f := range cfg { // configuration files are shared but are not part of the counted pool
		fs.Files = append(fs.Files, SampleFile{Path: f.Path, Language: f.Language, Folder: topFolder(f.Path), Lines: f.Lines, Tokens: f.Tokens, Why: why + " (config)"})
		fs.Picked++
	}
	if fs.Eligible > 0 {
		fs.FilePct = 100 * float64(fs.Picked) / float64(fs.Eligible)
	}
	return fs
}

var lockNames = map[string]bool{"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "go.sum": true, "composer.lock": true, "poetry.lock": true, "cargo.lock": true, "gemfile.lock": true, "pipfile.lock": true, "npm-shrinkwrap.json": true}

// configPool lists configuration files the agent may also choose (package.json, go.mod,
// docker-compose.yml, yaml and toml settings). Lockfiles, generated, vendored and large
// files are left out; the shallowest come first and the list is capped.
func configPool(r *Report) []*FileInfo {
	var out []*FileInfo
	for _, f := range r.Files {
		base := strings.ToLower(path.Base(f.Path))
		if f.Kind != kindConfig || f.Generated || isVendored(f.Path) || lockNames[base] || strings.HasSuffix(base, ".lock") ||
			strings.Contains(base, ".min.") || f.Bytes > sampleMaxFileBytes || f.Bytes == 0 {
			continue
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := strings.Count(out[i].Path, "/"), strings.Count(out[j].Path, "/")
		if di != dj {
			return di < dj
		}
		return out[i].Path < out[j].Path
	})
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

func summariseSample(pool []*FileInfo, picked map[int]string, method string) *FileSample {
	fs := &FileSample{Eligible: len(pool), Picked: len(picked), Method: method}
	langs := map[string]*SampleLang{}
	for k, f := range pool {
		l := langs[f.Language]
		if l == nil {
			l = &SampleLang{Language: f.Language}
			langs[f.Language] = l
		}
		l.Files++
		l.Tokens += f.Tokens
		fs.Tokens += f.Tokens
		if why, ok := picked[k]; ok {
			l.SampleFiles++
			l.SampleTokens += f.Tokens
			fs.SampleTokens += f.Tokens
			fs.Files = append(fs.Files, SampleFile{Path: f.Path, Language: f.Language, Folder: topFolder(f.Path),
				Lines: f.Lines, Tokens: f.Tokens, IsTest: f.IsTest, Why: why})
		}
	}
	fs.FilePct = 100 * float64(fs.Picked) / float64(fs.Eligible)
	if fs.Tokens > 0 {
		fs.TokenPct = 100 * float64(fs.SampleTokens) / float64(fs.Tokens)
	}
	for _, l := range langs {
		fs.ByLanguage = append(fs.ByLanguage, *l)
	}
	sort.Slice(fs.ByLanguage, func(i, j int) bool {
		if fs.ByLanguage[i].Tokens != fs.ByLanguage[j].Tokens {
			return fs.ByLanguage[i].Tokens > fs.ByLanguage[j].Tokens
		}
		return fs.ByLanguage[i].Language < fs.ByLanguage[j].Language
	})
	return fs
}

// fileSampleCSV lists the picked files: paths and counts only.
func fileSampleCSV(fs *FileSample) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"path", "language", "top_folder", "lines", "tokens", "is_test", "why_picked", "file_included"})
	for _, f := range fs.Files {
		w.Write([]string{f.Path, f.Language, f.Folder, strconv.Itoa(f.Lines), strconv.Itoa(f.Tokens), strconv.FormatBool(f.IsTest), f.Why, f.Copied})
	}
	w.Flush()
	return b.Bytes()
}
