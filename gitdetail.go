package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxCommitsListed  = 20000
	maxBranchesListed = 300
	maxTagsListed     = 200
)

// CommitInfo is one commit on the checked-out branch. The author is an anonymous ID.
type CommitInfo struct {
	Date    string `json:"date"`
	Hash    string `json:"commit"`
	Author  string `json:"author"`
	Subject string `json:"description,omitempty"`
	Files   int    `json:"files_changed"`
	Added   int    `json:"lines_added"`
	Deleted int    `json:"lines_deleted"`
	Merge   bool   `json:"merge,omitempty"`
}

type BranchInfo struct {
	Name       string `json:"name"`
	LastCommit string `json:"last_commit"`
	Author     string `json:"last_author"`
	Ahead      int    `json:"ahead_of_main"`
	Behind     int    `json:"behind_main"`
	Merged     bool   `json:"merged_into_main"`
	Main       bool   `json:"is_main,omitempty"`
}

type TagInfo struct {
	Name string `json:"name"`
	Date string `json:"date"`
}

var (
	emailRe  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	linkRe   = regexp.MustCompile(`https?://\S+`)
	tokenRe  = regexp.MustCompile(`\b[A-Za-z0-9_\-]{28,}\b`)
	subjectN = 200
)

// cleanSubject removes anything in a commit message that could identify a person
// or carry a credential: emails, links and long token-like strings.
func cleanSubject(s string) string {
	s = emailRe.ReplaceAllString(s, "[email]")
	s = linkRe.ReplaceAllString(s, "[link]")
	s = tokenRe.ReplaceAllString(s, "[token]")
	for _, sp := range secretRes {
		s = sp.re.ReplaceAllString(s, "[secret]")
	}
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, subjectN)
}

func anonID(salt, email string) string {
	h := sha256.Sum256([]byte(salt + strings.ToLower(strings.TrimSpace(email))))
	return "dev-" + hex.EncodeToString(h[:])[:8]
}

// readGitDetail adds the commit list, branches and tags. It only uses the git command.
func readGitDetail(root, salt string, withMessages bool, gs *GitStats) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "-C", root, "log", "--no-color", "--numstat", "--no-renames",
		"--format=%x1e%h%x1f%at%x1f%ae%x1f%P%x1f%s")
	if out, err := cmd.StdoutPipe(); err == nil && cmd.Start() == nil {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		var cur *CommitInfo
		total := 0
		flush := func() {
			if cur == nil {
				return
			}
			total++
			if len(gs.CommitList) < maxCommitsListed {
				gs.CommitList = append(gs.CommitList, *cur)
			}
			cur = nil
		}
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "\x1e") {
				flush()
				f := strings.SplitN(line[1:], "\x1f", 5)
				if len(f) < 5 {
					continue
				}
				ts, _ := strconv.ParseInt(f[1], 10, 64)
				c := &CommitInfo{Date: time.Unix(ts, 0).UTC().Format("2006-01-02"), Hash: f[0],
					Author: anonID(salt, f[2]), Merge: strings.Contains(strings.TrimSpace(f[3]), " ")}
				if withMessages {
					c.Subject = cleanSubject(f[4])
				}
				cur = c
				continue
			}
			if cur == nil || line == "" {
				continue
			}
			t := strings.SplitN(line, "\t", 3)
			if len(t) == 3 {
				cur.Files++
				a, _ := strconv.Atoi(t[0])
				d, _ := strconv.Atoi(t[1])
				cur.Added += a
				cur.Deleted += d
			}
		}
		flush()
		cmd.Wait()
		gs.CommitListTruncated = total > len(gs.CommitList)
	}

	git := func(args ...string) string {
		out, _ := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...).Output()
		return string(out)
	}
	base := strings.TrimSpace(git("rev-parse", "--abbrev-ref", "HEAD"))
	if ref := strings.TrimSpace(git("symbolic-ref", "--short", "refs/remotes/origin/HEAD")); ref != "" {
		base = ref
	}
	gs.MainBranch = base
	seen := map[string]bool{}
	for _, line := range strings.Split(git("for-each-ref", "--sort=-committerdate",
		"--format=%(refname:short)\t%(committerdate:unix)\t%(authoremail)", "refs/heads", "refs/remotes"), "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 || f[0] == "" || strings.HasSuffix(f[0], "/HEAD") {
			continue
		}
		name := strings.TrimPrefix(f[0], "origin/")
		if seen[name] {
			continue
		}
		seen[name] = true
		if len(gs.BranchList) >= maxBranchesListed {
			gs.BranchListTruncated = true
			continue
		}
		ts, _ := strconv.ParseInt(f[1], 10, 64)
		b := BranchInfo{Name: name, LastCommit: time.Unix(ts, 0).UTC().Format("2006-01-02"),
			Author: anonID(salt, strings.Trim(f[2], "<>")), Main: f[0] == base || name == base}
		if counts := strings.Fields(git("rev-list", "--left-right", "--count", base+"..."+f[0])); len(counts) == 2 {
			b.Behind, _ = strconv.Atoi(counts[0])
			b.Ahead, _ = strconv.Atoi(counts[1])
			b.Merged = b.Ahead == 0
		}
		gs.BranchList = append(gs.BranchList, b)
	}
	for _, line := range strings.Split(git("for-each-ref", "--sort=-creatordate",
		"--format=%(refname:short)\t%(creatordate:unix)", "refs/tags"), "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 2 || f[0] == "" || len(gs.TagList) >= maxTagsListed {
			continue
		}
		ts, _ := strconv.ParseInt(f[1], 10, 64)
		gs.TagList = append(gs.TagList, TagInfo{f[0], time.Unix(ts, 0).UTC().Format("2006-01-02")})
	}
}

// gitHistoryCSV lists every commit the report knows about, newest first.
func gitHistoryCSV(g *GitStats) []byte {
	var sb strings.Builder
	w := csv.NewWriter(&sb)
	w.Write([]string{"date", "commit", "author", "description", "files_changed", "lines_added", "lines_deleted", "merge"})
	for _, c := range g.CommitList {
		w.Write([]string{c.Date, c.Hash, c.Author, c.Subject, strconv.Itoa(c.Files), strconv.Itoa(c.Added), strconv.Itoa(c.Deleted), strconv.FormatBool(c.Merge)})
	}
	w.Flush()
	return []byte(sb.String())
}
