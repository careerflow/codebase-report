package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// sourceFigures returns the line and file counts the manifest shows: code lines
// in source, markup and config files only (no docs, data or lockfiles). The AI
// prompt uses the same two numbers so a description never quotes another size.
func sourceFigures(r *Report) (lines, files int) {
	for _, f := range r.Files {
		if isSourceKind(f.Kind) {
			lines += f.Code
			files++
		}
	}
	return lines, files
}

var figureRe = regexp.MustCompile(`(?i)(\d[\d,]*(?:\.\d+)?)\s*(million|thousand|k)?\s+(lines|commits|contributors)\b`)

// descriptionFigureWarnings finds size and history figures in an AI description
// that do not match the report (and so the manifest). A line figure may match the
// manifest total or one language's line count; commits and contributors must match
// the git numbers. A figure counts as matching within 8%, because descriptions round.
func descriptionFigureWarnings(r *Report, text string) []string {
	total, _ := sourceFigures(r)
	allowed := map[string][]int{"lines": {total}}
	for _, l := range r.Languages {
		allowed["lines"] = append(allowed["lines"], l.Code)
	}
	if g := r.Git; g != nil {
		allowed["commits"] = []int{g.Commits}
		allowed["contributors"] = []int{g.Contributors}
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range figureRe.FindAllStringSubmatch(text, -1) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(m[2]) {
		case "million":
			v *= 1e6
		case "thousand", "k":
			v *= 1e3
		}
		kind := strings.ToLower(m[3])
		ok := false
		for _, a := range allowed[kind] {
			if a == int(v) || (a > 0 && abs(v-float64(a))/float64(a) <= 0.08) {
				ok = true
				break
			}
		}
		key := kind + m[1]
		if !ok && !seen[key] && (kind == "lines" || r.Git != nil) {
			seen[key] = true
			want := ""
			switch kind {
			case "lines":
				want = fmt.Sprintf("the manifest shows %d lines of code", total)
			case "commits":
				want = fmt.Sprintf("git shows %d commits", r.Git.Commits)
			case "contributors":
				want = fmt.Sprintf("git shows %d contributors", r.Git.Contributors)
			}
			out = append(out, fmt.Sprintf("%s says %s %s but %s", r.Repository, strings.TrimSpace(m[1]+" "+m[2]), kind, want))
		}
	}
	return out
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// warnDescriptionFigures logs one line per mismatch. It never stops the run: the
// person (or their agent) can fix ai-answer.txt and run finish again.
func warnDescriptionFigures(r *Report, text string) {
	for _, w := range descriptionFigureWarnings(r, text) {
		logf("      CHECK: %s", w)
	}
}
