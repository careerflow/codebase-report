package main

import (
	"sort"
	"strings"
)

// FolderInfo is one folder of the codebase: its path and how many files sit directly in
// it. Empty folders are kept, so the report shows the whole structure.
type FolderInfo struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	Lines int    `json:"lines_of_code"`
}

// buildFolders lists every folder (those the walk entered, plus every parent of a
// counted file) with its direct file count and lines of code, in path order.
func buildFolders(dirs []string, files []*FileInfo) []FolderInfo {
	m := map[string]*FolderInfo{}
	get := func(p string) *FolderInfo {
		if f := m[p]; f != nil {
			return f
		}
		f := &FolderInfo{Path: p}
		m[p] = f
		return f
	}
	for _, d := range dirs {
		get(d)
	}
	for _, f := range files {
		dir := "."
		if i := strings.LastIndex(f.Path, "/"); i > 0 {
			dir = f.Path[:i]
		}
		for p := dir; p != "." && p != ""; {
			get(p)
			if i := strings.LastIndex(p, "/"); i > 0 {
				p = p[:i]
			} else {
				break
			}
		}
		x := get(dir)
		x.Files++
		x.Lines += f.Code
	}
	out := make([]FolderInfo, 0, len(m))
	for _, f := range m {
		if f.Path != "." {
			out = append(out, *f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

const maxFolderRows = 500

// renderFolders writes the folder structure as a table, so it shows in the report, the
// PDF and the Excel file. The full list is always in report.json.
func renderFolders(w func(string, ...any), r *Report) {
	w("## Folder structure\n\n")
	w("Every folder of the codebase, empty ones included, with the files that sit directly in it and their lines of code.\n\n")
	w("| Folder | Files | Lines of code |\n|---|---:|---:|\n")
	shown := r.Folders
	if len(shown) > maxFolderRows {
		shown = shown[:maxFolderRows]
	}
	for _, f := range shown {
		label := cell(f.Path) + "/"
		if f.Files == 0 {
			label += " (no files directly inside)"
		}
		w("| %s | %s | %s |\n", label, num(f.Files), num(f.Lines))
	}
	if len(r.Folders) > len(shown) {
		w("\n%s more folders are listed in report.json.\n", num(len(r.Folders)-len(shown)))
	}
	w("\n")
}
