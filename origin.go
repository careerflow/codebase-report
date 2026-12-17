package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// RepoMeta is what GitHub says about the repository itself: who can see it, whether it
// is a fork of another project, whether it is archived and which licence it declares.
// Only these flags are read (never titles, comments or people). A parent repository is
// named only when it is public.
type RepoMeta struct {
	Repo       string `json:"repo"`
	Visibility string `json:"visibility"` // public, private or internal
	Fork       bool   `json:"fork"`
	ForkOf     string `json:"fork_of,omitempty"`
	Archived   bool   `json:"archived"`
	License    string `json:"licence,omitempty"`
}

const metaQuery = `query($owner:String!,$name:String!){repository(owner:$owner,name:$name){
isFork isPrivate visibility isArchived parent{nameWithOwner isPrivate} licenseInfo{spdxId}}}`

var metaCache = map[string]*RepoMeta{}

// ReadRepoMeta asks GitHub for the flags above. It returns nil, nil when GitHub's answer
// has no visibility (for example from a test server), so callers treat it as unknown.
func ReadRepoMeta(ctx context.Context, repo, token string) (*RepoMeta, error) {
	if c, ok := metaCache[repo]; ok {
		return c, nil
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" {
		return nil, fmt.Errorf("repository must look like owner/name")
	}
	if token == "" {
		return nil, fmt.Errorf("no GitHub login or token found")
	}
	body, _ := json.Marshal(map[string]any{"query": metaQuery, "variables": map[string]any{"owner": owner, "name": name}})
	req, _ := http.NewRequestWithContext(ctx, "POST", githubBase()+"/graphql", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "codebase-report")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var p struct {
		Data struct {
			Repository *struct {
				IsFork     bool   `json:"isFork"`
				IsPrivate  bool   `json:"isPrivate"`
				Visibility string `json:"visibility"`
				IsArchived bool   `json:"isArchived"`
				Parent     *struct {
					NameWithOwner string `json:"nameWithOwner"`
					IsPrivate     bool   `json:"isPrivate"`
				} `json:"parent"`
				LicenseInfo *struct {
					SpdxID string `json:"spdxId"`
				} `json:"licenseInfo"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("unreadable answer from GitHub")
	}
	if len(p.Errors) > 0 {
		return nil, fmt.Errorf("GitHub: %s", truncate(p.Errors[0].Message, 160))
	}
	rp := p.Data.Repository
	if rp == nil || rp.Visibility == "" {
		metaCache[repo] = nil
		return nil, nil
	}
	m := &RepoMeta{Repo: repo, Visibility: strings.ToLower(rp.Visibility), Fork: rp.IsFork, Archived: rp.IsArchived}
	if rp.Parent != nil && !rp.Parent.IsPrivate {
		m.ForkOf = rp.Parent.NameWithOwner
	}
	if rp.LicenseInfo != nil && rp.LicenseInfo.SpdxID != "" && rp.LicenseInfo.SpdxID != "NOASSERTION" {
		m.License = rp.LicenseInfo.SpdxID
	}
	metaCache[repo] = m
	return m, nil
}

// originLine is one plain sentence about where the repository comes from. It is used
// in the report, in the facts the AI sees and in the manifest.
func (m *RepoMeta) originLine() string {
	if m == nil {
		return ""
	}
	s := m.Visibility + " repository on GitHub"
	switch {
	case m.Fork && m.ForkOf != "":
		s += "; a fork of the public project " + m.ForkOf
	case m.Fork:
		s += "; a fork of another repository"
	}
	if m.License != "" {
		s += "; licence " + m.License
	}
	if m.Archived {
		s += "; archived (no longer developed)"
	}
	return s
}
