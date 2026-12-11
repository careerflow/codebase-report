package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

//go:embed ui.html
var uiPage string

// The page is served only on this computer (127.0.0.1) and every request must
// carry a random token, so no other website or program can use it.
type uiServer struct {
	token  string
	host   string
	outDir string

	mu       sync.Mutex
	state    string // idle, running, done, error
	lines    []string
	progress string
	last     string
	errMsg   string
	warn     string
	aiState  string // "", running, done, error
	note     string
	multi    bool
	zip      string // name of this run's zip, from the folder the seller picked
	repos    []RepoResult
	aiErr    string
}

func runtimeUI() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	b := make([]byte, 16)
	rand.Read(b)
	s := &uiServer{token: hex.EncodeToString(b), host: ln.Addr().String(), state: "idle", outDir: defaultOutDir()}
	logHook = s.addLine
	progressHook = func(p string) { s.mu.Lock(); s.progress = p; s.mu.Unlock() }

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.guard(s.page))
	mux.HandleFunc("/api/browse", s.guard(s.browse))
	mux.HandleFunc("/api/start", s.guard(s.start))
	mux.HandleFunc("/api/status", s.guard(s.status))
	mux.HandleFunc("/api/file", s.guard(s.file))
	mux.HandleFunc("/api/githubcheck", s.guard(s.githubCheck))
	mux.HandleFunc("/api/config", s.guard(s.config))
	mux.HandleFunc("/api/repos", s.guard(s.reposFound))

	url := "http://" + s.host + "/?t=" + s.token
	fmt.Println("codebase-report is open in your browser.")
	fmt.Println("If it did not open, copy this address into your browser:")
	fmt.Println(" ", url)
	fmt.Println("Keep this window open while you use it. Close it when you are done.")
	openURL(url)
	if err := http.Serve(ln, mux); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
}

func defaultOutDir() string {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if !strings.HasPrefix(strings.ToLower(dir), strings.ToLower(os.TempDir())) {
			return filepath.Join(dir, "codebase-report-out")
		}
	}
	return "codebase-report-out"
}

func (s *uiServer) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		tok := r.URL.Query().Get("t")
		if tok == "" {
			tok = r.Header.Get("X-Token")
		}
		if tok != s.token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	}
}

func (s *uiServer) page(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, strings.ReplaceAll(uiPage, "__TOKEN__", s.token))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// browse lists sub-folders so the page can offer a folder picker.
func (s *uiServer) browse(w http.ResponseWriter, r *http.Request) {
	type entry struct{ Name, Path string }
	out := struct {
		Path    string  `json:"path"`
		Parent  string  `json:"parent"`
		Dirs    []entry `json:"dirs"`
		Roots   []entry `json:"roots"`
		IsRepo  bool    `json:"isRepo"`
		Message string  `json:"message"`
	}{}
	home, _ := os.UserHomeDir()
	out.Roots = append(out.Roots, entry{"Home", home})
	for _, d := range []string{"Desktop", "Documents", "Downloads"} {
		if p := filepath.Join(home, d); isDir(p) {
			out.Roots = append(out.Roots, entry{d, p})
		}
	}
	if runtime.GOOS == "windows" {
		for c := 'C'; c <= 'Z'; c++ {
			if p := string(c) + `:\`; isDir(p) {
				out.Roots = append(out.Roots, entry{string(c) + ": drive", p})
			}
		}
	}
	p := r.URL.Query().Get("path")
	if p == "" {
		p = home
	}
	p = filepath.Clean(p)
	out.Path = p
	if par := filepath.Dir(p); par != p {
		out.Parent = par
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		out.Message = "Cannot open this folder."
	}
	for _, e := range ents {
		if e.Name() == ".git" {
			out.IsRepo = true
		}
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out.Dirs = append(out.Dirs, entry{e.Name(), filepath.Join(p, e.Name())})
		}
	}
	sort.Slice(out.Dirs, func(i, j int) bool { return strings.ToLower(out.Dirs[i].Name) < strings.ToLower(out.Dirs[j].Name) })
	writeJSON(w, out)
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

// githubCheck tells the page which GitHub repository the folder belongs to and
// whether a login is already available, so the seller rarely has to type anything.
func (s *uiServer) githubCheck(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	repo := ""
	if isDir(p) {
		repo = detectGitHubRepo(p)
	}
	writeJSON(w, map[string]any{"repo": repo, "haveLogin": githubToken("") != ""})
}

// config tells the page whether an AI key is already saved and where to email the zip.
func (s *uiServer) config(w http.ResponseWriter, r *http.Request) {
	_, err := NewProvider(strings.ToLower(r.URL.Query().Get("provider")), "")
	writeJSON(w, map[string]any{"haveKey": err == nil, "sendTo": defaultSendTo, "uploadUrl": defaultUploadURL})
}

// reposFound tells the page how many repositories sit under the chosen folder.
func (s *uiServer) reposFound(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	var names []string
	count := 0
	if isDir(p) {
		repos := findRepos(p)
		if !(len(repos) == 1 && repos[0] == p) {
			count = len(repos)
			for i, d := range repos {
				if i < 6 {
					names = append(names, filepath.Base(d))
				}
			}
		}
	}
	writeJSON(w, map[string]any{"count": count, "names": names})
}

type startReq struct {
	Path         string `json:"path"`
	UseAI        bool   `json:"useAI"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	Key          string `json:"key"`
	RememberKey  bool   `json:"rememberKey"`
	IncludeNames bool   `json:"includeNames"`
	MaxAIFiles   int    `json:"maxAIFiles"`
	Concurrency  int    `json:"concurrency"`
	MaxFileMB    int    `json:"maxFileMB"`
	Inputs       Inputs `json:"inputs"`
	AIFiles      bool   `json:"aiFiles"`
	NoMessages   bool   `json:"noCommitMessages"`
	GitHub       bool   `json:"github"`
	GitHubRepo   string `json:"githubRepo"`
	GitHubToken  string `json:"githubToken"`
}

func (s *uiServer) start(w http.ResponseWriter, r *http.Request) {
	var q startReq
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	fail := func(msg string) { w.WriteHeader(http.StatusBadRequest); writeJSON(w, map[string]string{"error": msg}) }
	if !isDir(q.Path) {
		fail("Please choose the folder that holds your code.")
		return
	}
	prov := strings.ToLower(q.Provider)
	env, ok := keyEnv[prov]
	if q.UseAI && !ok {
		fail("Please choose an AI provider.")
		return
	}
	if q.UseAI && strings.TrimSpace(q.Key) != "" {
		key := strings.TrimSpace(q.Key)
		os.Setenv(env, key) // in memory only, unless "remember" is ticked
		if q.RememberKey {
			if err := saveKeyToDotEnv(env, key); err != nil {
				fail("Could not save the key: " + err.Error())
				return
			}
		}
	}
	aiSkipped := ""
	if q.UseAI {
		if _, err := NewProvider(prov, q.Model); err != nil {
			q.UseAI = false // no key: carry on without the AI description and say so
			aiSkipped = "The AI description was skipped because no AI key was given."
		}
	}
	s.mu.Lock()
	if s.state == "running" || s.aiState == "running" {
		s.mu.Unlock()
		fail("A report is already being made.")
		return
	}
	s.state, s.lines, s.progress, s.errMsg, s.warn, s.last = "running", nil, "", "", "", ""
	s.aiState, s.aiErr = "", ""
	s.multi, s.repos = false, nil
	s.zip = zipFileName(q.Path)
	s.note = aiSkipped
	s.mu.Unlock()
	for _, n := range []string{"report.pdf", "report.md", "report.xlsx", "report.json", "inventory-row.csv", "git-history.csv", "file-sample.csv", "what-was-sent-to-ai.txt", "manifest.csv"} {
		os.Remove(filepath.Join(s.outDir, n))
	}
	if old, _ := filepath.Glob(filepath.Join(s.outDir, "*"+zipSuffix)); len(old) > 0 {
		for _, f := range old {
			os.Remove(f)
		}
	}

	pos := func(v, def int) int {
		if v > 0 {
			return v
		}
		return def
	}
	o := options{
		inputs: q.Inputs, aiFiles: q.AIFiles, noCommitMessages: q.NoMessages, github: q.GitHub, githubRepo: q.GitHubRepo, githubToken: q.GitHubToken,
		root: q.Path, out: s.outDir, llm: prov, model: strings.TrimSpace(q.Model),
		noAI: !q.UseAI, yes: true, includeNames: q.IncludeNames,
		maxAIFiles: pos(q.MaxAIFiles, 500), concurrency: pos(q.Concurrency, 4),
		maxFileSize: int64(pos(q.MaxFileMB, 1)) << 20,
	}
	if repos := findRepos(q.Path); !(len(repos) == 1 && repos[0] == q.Path) && len(repos) > 0 {
		go func() {
			res, err := runMany(o, repos)
			s.mu.Lock()
			defer s.mu.Unlock()
			if err != nil {
				s.state, s.errMsg = "error", err.Error()
				return
			}
			s.state, s.multi, s.repos = "done", true, res
		}()
		writeJSON(w, map[string]string{"ok": "started"})
		return
	}
	go func() {
		first := o
		first.noAI = true // the report is ready in seconds; AI is added afterwards
		err := run(first)
		s.mu.Lock()
		if err != nil {
			s.state, s.errMsg = "error", err.Error()
			s.mu.Unlock()
			return
		}
		s.state = "done"
		if !o.noAI {
			s.aiState = "running"
			s.last = "Starting AI summaries"
		}
		s.mu.Unlock()
		if o.noAI {
			return
		}
		err = run(o)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.aiState, s.aiErr = "error", err.Error()
			return
		}
		s.aiState = "done"
	}()
	writeJSON(w, map[string]string{"ok": "started"})
}

func (s *uiServer) addLine(l string) {
	s.mu.Lock()
	s.lines = append(s.lines, l)
	s.last = l
	s.progress = ""
	if _, w, ok := strings.Cut(l, "WARNING:"); ok {
		if t := strings.TrimSpace(w); !strings.Contains(s.warn, t) {
			s.warn = strings.TrimSpace(s.warn + " " + t)
		}
	}
	s.mu.Unlock()
}

func (s *uiServer) status(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := map[string]int64{}
	for _, n := range []string{"report.pdf", "report.md", "report.xlsx", "report.json", "inventory-row.csv", "git-history.csv", "file-sample.csv", "what-was-sent-to-ai.txt", "manifest.csv", s.zip} {
		if n == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(s.outDir, n)); err == nil {
			sizes[n] = st.Size()
		}
	}
	writeJSON(w, map[string]any{"state": s.state, "lines": s.lines, "progress": s.progress, "last": s.last, "error": s.errMsg,
		"warn": s.warn, "note": s.note, "aiState": s.aiState, "aiError": s.aiErr, "sizes": sizes, "zip": s.zip, "outDir": s.outDir, "multi": s.multi, "repos": s.repos, "sample": sampleSummary(s.repos)})
}

// file serves report.md or report.json from the output folder.
func (s *uiServer) file(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	types := map[string]string{"report.pdf": "application/pdf", "report.md": "text/markdown; charset=utf-8", "report.json": "application/json",
		"report.xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "inventory-row.csv": "text/csv; charset=utf-8", "git-history.csv": "text/csv; charset=utf-8", "file-sample.csv": "text/csv; charset=utf-8", "manifest.csv": "text/csv; charset=utf-8", "what-was-sent-to-ai.txt": "text/plain; charset=utf-8"}
	s.mu.Lock()
	zip := s.zip
	s.mu.Unlock()
	if zip != "" {
		types[zip] = "application/zip"
	}
	ct, ok := types[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	data, err := readFileRetry(filepath.Join(s.outDir, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("dl") == "1" {
		w.Header().Set("Content-Disposition", "attachment; filename="+name)
	}
	w.Header().Set("Content-Type", ct)
	w.Write(data)
}

func openURL(target string) {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		if isDir(target) {
			c = exec.Command("explorer", target)
		} else {
			c = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
		}
	case "darwin":
		c = exec.Command("open", target)
	default:
		c = exec.Command("xdg-open", target)
	}
	c.Start()
}

// saveKeyToDotEnv stores the key in .env next to the program (opt-in only).
func saveKeyToDotEnv(name, key string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(exe), ".env")
	var keep []string
	if data, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(strings.TrimRight(string(data), "\r\n"), "\n") {
			if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); !ok || strings.TrimSpace(k) != name {
				keep = append(keep, strings.TrimRight(l, "\r"))
			}
		}
	}
	keep = append(keep, name+"="+key)
	return os.WriteFile(path, []byte(strings.Join(keep, "\n")+"\n"), 0o600)
}
