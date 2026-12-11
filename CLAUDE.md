# codebase-report

> If you were asked to build and run this tool for someone (not to change its code), follow `AGENTS.md` and do only that.

A Go command-line tool that data sellers run on their own machine. It writes a report (report.md + report.json) describing their codebase: size, languages, a purpose for each file, an AI overview, docs, libraries, external services, git history, quality signals and a secrets count. The report must never contain source code.

## Rules that must not break
- No source code, file contents, secret values or contributor emails in the report. `leak.go` checks every 20+ character source line against the report before writing.
- The only network calls are (1) to the AI provider the seller picks with `--llm` (anthropic, openai, gemini) using their own key (by default only names and counts are sent; file contents only with `--ai-files`), and (2) opt-in only (`--github` or the page toggle), to api.github.com to count pull requests (with average comments and reviews on closed ones) and issues with the seller's own login or token. Only the repository name and token are sent; only counts are read back, never titles, comment text or people. On the browser page both the AI description (names and counts only) and the GitHub pull request counts are on by default and skip themselves with a note when there is no key or login; on the command line both stay off unless `--ai` / `--github` is given, so a plain `scan` makes zero network calls. Coding-agent flow (terminal, `agentcli.go` + `agent.go`): `scan --agent --about about.txt` makes the reports with GitHub counts required (skipped only for folders with no .git or no GitHub remote), writes `ai-prompt.txt` (names and counts only); the seller's agent writes `ai-answer.txt`; `finish` re-scans, applies it, re-runs the leak check and rebuilds PDF/Excel/zip. `run.json` (holds the folder path), the prompt and the answer never go in a zip. The agent never reads the code folder or handles tokens. The seller uploads the finished zip themselves in a Google form that the page only links to; the tool never sends anything itself. The browser UI (`ui.go`, `ui.html`) listens on 127.0.0.1 only, needs a random token and checks the Host header.
- `.env` files are never opened.
- Standard library only, so it builds to one file per platform with no dependencies (`./build.sh`).

## Layout
- `main.go` CLI and run order · `scan.go` file walk, languages, line counts · `detect.go` services, hosts, env vars, quality, secrets · `deps.go` manifest parsers and repo licence · `gitinfo.go` history via the git command · `llm.go` providers · `ai.go` summaries, overview, cache · `leak.go` leak check · `report.go` report model and Markdown. · `pdf.go` + `exports.go` write report.pdf, report.xlsx and the zip from report.md · `tokenizer.go` + `o200k_base.tiktoken.gz` bundled buyer tokenizer · `qualify.go` buyer token count, 85% rule, payout · `github.go` opt-in pull request counts · `insights.go` analytics (tokens, activity, churn, coverage, CI-on-PRs) · `inventory.go` buyer inventory row + CSV · `multi.go` many repositories, manifest.csv and the 10% sample · `filesample.go` the ~10% representative file list (paths and counts only, never contents) · `gitdetail.go` commit list, branches, tags · `ui.go` + `ui.html` local browser page (default when run with no arguments) · `agentcli.go` `agent.go` terminal flow for coding agents (repos, about, scan --agent, finish) · `dotenv.go` reads the tool's own .env next to the program for the API key.

## Commands
- `go test ./...` (AI is tested against a mock server via CODEBASE_REPORT_API_BASE)
- `go run . scan <path>`

## Not done yet
Pull requests for GitLab/Bitbucket, library licences, lockfile versions, git without the git command, code signing, local model (Ollama), checking default model names are current.
