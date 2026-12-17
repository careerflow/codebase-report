package main

import (
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// DocExcerpt is a short, cleaned piece of a README or documentation file. It exists only
// when the seller chose to share README text with their coding agent. It is shown to the
// agent in ai-prompt.txt and kept in the working file scan-state.json; it never goes in
// the report or the zip, and the agent is told to paraphrase it.
type DocExcerpt struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

var (
	reFence   = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	reHTML    = regexp.MustCompile(`(?s)<!--.*?-->|<[^>]+>`)
	reImage   = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	reLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reURL     = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)
	reEmail   = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reSecret  = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|private[_-]?key|credential)\s*[:=]`)
	reLongTok = regexp.MustCompile(`\b[A-Za-z0-9+/_\-]{24,}\b`)
)

// cleanDoc removes everything from README text that is not plain prose: code blocks,
// markup, images, web addresses, email addresses, and anything that looks like a secret.
func cleanDoc(s string, max int) string {
	s = reFence.ReplaceAllString(s, " ")
	s = reHTML.ReplaceAllString(s, " ")
	s = reImage.ReplaceAllString(s, " ")
	s = reLink.ReplaceAllString(s, "$1")
	s = reURL.ReplaceAllString(s, " ")
	s = reEmail.ReplaceAllString(s, " ")
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || reSecret.MatchString(l) || strings.HasPrefix(l, "|") || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "===") {
			continue
		}
		l = strings.TrimLeft(l, "#>*- \t")
		l = reLongTok.ReplaceAllStringFunc(l, func(w string) string {
			if strings.ContainsAny(w, "0123456789") { // a long word with digits is probably a key or hash
				return ""
			}
			return w
		})
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	out := strings.Join(lines, " ")
	if len(out) > max {
		out = out[:max]
		if i := strings.LastIndexByte(out, ' '); i > max/2 {
			out = out[:i]
		}
		out += " ..."
	}
	return out
}

func headingsOf(s string, n int) string {
	s = reFence.ReplaceAllString(s, " ")
	var hs []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "#") {
			if h := cleanDoc(strings.TrimLeft(t, "# "), 90); h != "" {
				hs = append(hs, h)
			}
			if len(hs) >= n {
				break
			}
		}
	}
	return strings.Join(hs, "; ")
}

func readHead(p string, max int64) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, max))
	return string(b)
}

// buildExcerpts picks the root README, the README of each part of a monorepo (up to
// eight in all) and the headings of a few files under docs/. It never opens any other
// file, and never a .env file.
func buildExcerpts(root string, files []*FileInfo) []DocExcerpt {
	type cand struct {
		p     string
		depth int
	}
	var readmes, docs []cand
	for _, f := range files {
		if f.Kind != kindDocs {
			continue
		}
		p := f.Path
		base := strings.ToLower(path.Base(p))
		depth := strings.Count(p, "/")
		switch {
		case strings.HasPrefix(base, "readme") && depth <= 3 && !strings.Contains(strings.ToLower(p), "node_modules/"):
			readmes = append(readmes, cand{p, depth})
		case strings.HasPrefix(strings.ToLower(p), "docs/") && depth <= 2 && strings.HasSuffix(base, ".md") && !strings.HasPrefix(base, "readme"):
			docs = append(docs, cand{p, depth})
		}
	}
	sort.Slice(readmes, func(i, j int) bool {
		if readmes[i].depth != readmes[j].depth {
			return readmes[i].depth < readmes[j].depth
		}
		return readmes[i].p < readmes[j].p
	})
	sort.Slice(docs, func(i, j int) bool { return docs[i].p < docs[j].p })
	var out []DocExcerpt
	for i, c := range readmes {
		if i >= 8 {
			break
		}
		max := 700
		if c.depth == 0 {
			max = 2200
		}
		if t := cleanDoc(readHead(filepath.Join(root, filepath.FromSlash(c.p)), 48<<10), max); len(t) > 20 {
			out = append(out, DocExcerpt{Path: c.p, Text: t})
		}
	}
	var hs []string
	for i, c := range docs {
		if i >= 8 {
			break
		}
		if h := headingsOf(readHead(filepath.Join(root, filepath.FromSlash(c.p)), 32<<10), 6); h != "" {
			hs = append(hs, c.p+": "+h)
		}
	}
	if len(hs) > 0 {
		out = append(out, DocExcerpt{Path: "docs/ (headings only)", Text: strings.Join(hs, " | ")})
	}
	return out
}
