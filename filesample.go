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
func BuildFileSample(r *Report, seed string) *FileSample {
	var pool []*FileInfo
	for _, f := range r.Files {
		if excludeReason(f) == "" {
			pool = append(pool, f)
		}
	}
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
	n := int(math.Ceil(float64(len(pool)) * sampleShare))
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
	fs := &FileSample{Eligible: len(pool), Picked: len(picked),
		Method: "Every tenth counted file from a list ordered by language, top folder and size, with a start point fixed by a seed, so the sample follows the mix of the whole codebase. Languages the spread missed get their middle-sized file."}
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
	w.Write([]string{"path", "language", "top_folder", "lines", "tokens", "is_test", "why_picked"})
	for _, f := range fs.Files {
		w.Write([]string{f.Path, f.Language, f.Folder, strconv.Itoa(f.Lines), strconv.Itoa(f.Tokens), strconv.FormatBool(f.IsTest), f.Why})
	}
	w.Flush()
	return b.Bytes()
}
