package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Sharing a file sample. When the seller agrees (share_sample_files: yes), the tool also
// copies about 10% of the counted files into a "sample" folder in the zip, with the
// whole folder tree kept (empty folders included). The seller's coding agent chooses
// which files represent the repository; the tool checks every choice before copying.
// Files that may hold secrets, large files, binary files and .env files are never copied.
const (
	sampleDirName       = "sample"
	sampleMaxFiles      = 300       // per repository, even when 10% is more
	sampleMaxFileBytes  = 256 << 10 // per file
	sampleMaxTotalBytes = 8 << 20   // per repository
	sampleCandidatesTxt = "sample-candidates.txt"
)

// SampleShare says what was copied for a repository.
type SampleShare struct {
	Files    int `json:"files_copied"`
	Bytes    int `json:"bytes_copied"`
	LeftOut  int `json:"files_left_out"`
	ByAgent  int `json:"chosen_by_agent"`
	EntryPoints int `json:"entry_points_included"`
	DocFiles []string `json:"documentation_files_shared,omitempty"`
	DocsLeftOut int `json:"documentation_files_left_out,omitempty"`
	Fallback bool `json:"chosen_by_rule"`
}

var (
	sampleSecretNames = regexp.MustCompile(`(?i)(^|/)(\.env(\..*)?|.*\.(pem|key|p12|pfx|jks|keystore|crt|cer|kdbx)|id_(rsa|dsa|ecdsa|ed25519)|.*credentials.*|.*secrets?\.(json|ya?ml|toml|txt)|\.npmrc|\.pypirc|\.netrc|.*service[-_]?account.*\.json)$`)
	sampleEmail       = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

func sampleBudget(eligible int) int {
	n := (eligible + 9) / 10
	if min3 := min(eligible, 3); n < min3 { // a tiny repository still shares up to three files
		n = min3
	}
	if n < 1 {
		n = 1
	}
	if n > sampleMaxFiles {
		n = sampleMaxFiles
	}
	return n
}

// writeSampleCandidates writes the list the agent chooses from: about three times the
// number of files to keep, spread over languages, folders and sizes.
func writeSampleCandidates(dir string, r *Report, seed string) error {
	pool := samplePool(r)
	if len(pool) == 0 {
		return nil
	}
	budget := sampleBudget(len(pool))
	cand := BuildFileSample(r, seed, 3*sampleShare, 3*budget)
	if cand == nil {
		return nil
	}
	size := map[string]int64{}
	for _, f := range pool {
		size[f.Path] = f.Bytes
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Sample candidates for %s.\nChoose %d of these files (no more). First decide what kind of repository this is (web app, API service, library, data pipeline, infrastructure, ML or research code, CLI, and so on), then keep the files a buyer needs to understand that kind of repository.\nOpen the files you need to decide. Do not choose generated, vendored or data files, or files with passwords, keys or tokens.\nPath | language | lines | bytes\n\n", r.Repository, budget)
	for _, f := range cand.Files {
		fmt.Fprintf(&b, "%s | %s | %d | %d\n", f.Path, f.Language, f.Lines, size[f.Path])
	}
	if cfg := configPool(r); len(cfg) > 0 {
		b.WriteString("\nConfiguration files you may also choose (they count toward the same total):\n")
		for _, f := range cfg {
			fmt.Fprintf(&b, "%s | %s | %d | %d\n", f.Path, f.Language, f.Lines, f.Bytes)
		}
	}
	return writeFileAtomic(filepath.Join(dir, sampleCandidatesTxt), []byte(b.String()))
}

// sampleInstruction is the part of the agent prompt that asks for the file choice.
func sampleInstruction(r *Report) string {
	pool := samplePool(r)
	if len(pool) == 0 {
		return ""
	}
	return fmt.Sprintf(`
SAMPLE: the seller agreed to share a small sample of this repository's files. The code folder is %s. Read the list in %s. It is the one case where you may open the code folder, and only for the files in that list. First decide what kind of repository this is (web app, API service, library, data pipeline, mobile app, infrastructure, ML or research code, command-line tool, and so on). Then choose %d of them that a buyer needs to understand that kind of repository: for example the entry points and routing for an app or service, the core modules and public interface for a library, the DAG or job definitions for a pipeline, the main definitions for infrastructure, plus representative logic, models, a test or two, and the configuration files that show how it is built and run (the list has a configuration section; pick from it too). Add this field to your answer, one path per line exactly as listed:
SAMPLE:
- path/to/file
Skip anything that holds passwords, keys or tokens. The tool checks every file again before copying it.
`, r.codeRoot, filepath.Join(r.outDir, sampleCandidatesTxt), sampleBudget(len(pool)))
}

// sampleLooksSecret reports file content that holds a secret by the same rules the scan uses.
func sampleLooksSecret(data []byte) bool {
	for _, s := range secretRes {
		if s.re.Match(data) {
			return true
		}
	}
	return false
}

// chooseSample returns the paths to share: the agent's valid choices (up to the budget),
// or the rule-based picks when the agent gave none.
func chooseSample(r *Report, seed string) (paths []string, byAgent int) {
	pool := samplePool(r)
	if len(pool) == 0 {
		return nil, 0
	}
	budget := sampleBudget(len(pool))
	ok := map[string]bool{}
	for _, f := range pool {
		ok[f.Path] = true
	}
	for _, f := range configPool(r) {
		ok[f.Path] = true
	}
	seen := map[string]bool{}
	for _, p := range r.samplePicks {
		p = strings.TrimPrefix(path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")), "./")
		if ok[p] && !seen[p] && len(paths) < budget {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	if len(paths) > 0 {
		return paths, len(paths)
	}
	if fs := BuildFileSample(r, seed, sampleShare, budget); fs != nil {
		for _, f := range fs.Files {
			paths = append(paths, f.Path)
		}
	}
	return paths, 0
}

// shareSample picks the files, copies them under outDir/sample with the whole folder
// tree, and records what happened in r.FileSample and r.SampleShare. It returns an
// error only when the folder cannot be written.
func shareSample(root, outDir string, r *Report, seed string) error {
	paths, byAgent := chooseSample(r, seed)
	if len(paths) == 0 {
		return nil
	}
	method := "The files were chosen by rule: every tenth counted file from a list ordered by language, top folder and size."
	why := "rule pick"
	if byAgent > 0 {
		method = "The seller's coding agent chose the files a buyer needs for this kind of repository from a candidate list, and the tool checked every choice."
		why = "agent pick"
	}
	if fs := SampleFromPaths(r, paths, why, method); fs != nil {
		r.FileSample = fs
	}
	sampleRoot := filepath.Join(outDir, sampleDirName)
	os.RemoveAll(sampleRoot)
	if err := os.MkdirAll(sampleRoot, 0o755); err != nil {
		return err
	}
	for _, f := range r.Folders { // the whole tree, even folders that end up with no file
		os.MkdirAll(filepath.Join(sampleRoot, filepath.FromSlash(f.Path)), 0o755)
	}
	res := &SampleShare{ByAgent: byAgent, Fallback: byAgent == 0}
	total := 0
	for i := range r.FileSample.Files {
		f := &r.FileSample.Files[i]
		reason := copySampleFile(root, sampleRoot, f.Path, &total)
		if reason == "" {
			f.Copied = "yes"
			res.Files++
		} else if strings.HasPrefix(reason, "yes") {
			f.Copied = reason
			res.Files++
		} else {
			f.Copied = "left out: " + reason
			res.LeftOut++
		}
	}
	res.Bytes = total
	r.SampleShare = res
	return nil
}

func copySampleFile(root, sampleRoot, rel string, total *int) string {
	return copySampleFileTo(root, sampleRoot, rel, total, sampleMaxTotalBytes)
}

func copySampleFileTo(root, sampleRoot, rel string, total *int, limit int) string {
	if sampleSecretNames.MatchString(strings.ToLower(rel)) {
		return "name suggests it may hold secrets"
	}
	src := filepath.Join(root, filepath.FromSlash(rel))
	st, err := os.Lstat(src)
	if err != nil || !st.Mode().IsRegular() {
		return "not readable"
	}
	if st.Size() > sampleMaxFileBytes {
		return "larger than the per-file limit"
	}
	if *total+int(st.Size()) > limit {
		return "sample size limit reached"
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "not readable"
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "binary file"
	}
	if sampleLooksSecret(data) {
		return "looks like it holds a secret"
	}
	note := ""
	if sampleEmail.Match(data) {
		data = sampleEmail.ReplaceAll(data, []byte("[email removed]"))
		note = "yes (email addresses removed)"
	}
	dst := filepath.Join(sampleRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "could not be written"
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return "could not be written"
	}
	*total += len(data)
	return note
}

// sampleFolderNames lists the folders inside outDir/sample, for tests and the zip.
func sampleFolderNames(outDir string) []string {
	var out []string
	root := filepath.Join(outDir, sampleDirName)
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// sampleSentence says plainly whether file contents are included.
func sampleSentence(r *Report) string {
	if s := r.SampleShare; s != nil && s.Files+len(s.DocFiles) > 0 {
		docs := ""
		if len(s.DocFiles) > 0 {
			docs = fmt.Sprintf(" All %d documentation files (READMEs, markdown and docs folders) are copied too; they are listed in report.json and do not count toward the 10%%.", len(s.DocFiles))
		}
		return fmt.Sprintf("The seller agreed to share these files: %d are copied into the sample folder of the zip with the full folder structure (%d left out because of the safety rules below).", s.Files, s.LeftOut) +
			" Files that may hold secrets, .env files, binary files and files over 256 KB are never copied, and email addresses inside copied files are replaced by [email removed]." + docs
	}
	return "It lists paths and counts only, never file contents; the buyer can ask for these files."
}

// addSampleToZip adds the sample folder (files and empty folders) to a single-repository zip.
func addSampleToZip(zw *zip.Writer, dir string) error {
	root := filepath.Join(dir, sampleDirName)
	if _, err := os.Stat(root); err != nil {
		return nil
	}
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		name := filepath.ToSlash(rel)
		if d.IsDir() {
			_, err := zw.Create(name + "/")
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
}

const (
	docsMaxFiles      = 500
	docsMaxTotalBytes = 8 << 20
)

// shareDocs copies the documentation files (READMEs, markdown, rst, docs folders) into the
// sample tree under their own paths. They do not count toward the 10% budget and use the
// same safety checks as the sample files.
func shareDocs(root, outDir string, r *Report) {
	if r.SampleShare == nil {
		r.SampleShare = &SampleShare{}
	}
	sampleRoot := filepath.Join(outDir, sampleDirName)
	if err := os.MkdirAll(sampleRoot, 0o755); err != nil {
		return
	}
	total := 0
	var paths []string
	for _, f := range r.Files {
		if f.Kind == kindDocs && isRealDoc(f.Path) {
			paths = append(paths, f.Path)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		if len(r.SampleShare.DocFiles) >= docsMaxFiles {
			r.SampleShare.DocsLeftOut++
			continue
		}
		if strings.HasPrefix(copySampleFileTo(root, sampleRoot, p, &total, docsMaxTotalBytes)+"yes", "yes") {
			r.SampleShare.DocFiles = append(r.SampleShare.DocFiles, p)
		} else {
			r.SampleShare.DocsLeftOut++
		}
	}
}

// aiNote says truthfully what the seller's agent saw.
func aiNote(r *Report) string {
	if r.inputs.ShareSample {
		return "The description was written by the seller's own coding agent from names and counts (see what-was-sent-to-ai.txt); the agent also opened the sample candidate files to choose the sample."
	}
	return "The description was written by the seller's own coding agent from names and counts only (see what-was-sent-to-ai.txt)."
}
