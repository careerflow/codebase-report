# codebase-report

A tool a data seller runs on their own machine. It describes their codebase in
a report they can check before sending, and the report never includes any of
the source code.

## Run it

**Easiest:** double-click the program. A page opens in your browser. Pick the
folder and press Create my report. If the folder holds many repositories, you get
one report for each, a combined `manifest.csv` (one row per repository) and a
suggested sample of about 10% of the tokens, spread across languages. The page adds
an AI description (names and counts only) and GitHub pull request and issue counts by
default; each skips itself with a note when there is no key or GitHub login. When
it is done, download the zip (named after your folder, for example `payments-api-codebase-report.zip`) and click **Open the upload form** to upload it with your details. The form address is built in;
change it when building with `UPLOAD_URL=https://... sh build.sh`. The page only runs on your computer (127.0.0.1) and needs a private
token, so no website can use it. Or run `codebase-report ui`.

Command line, for people who prefer it:

Put your key in a file named `.env` in the same folder as the program:

```
OPENAI_API_KEY=your-key-here
```

Then run:

```
# Windows
.\codebase-report.exe scan C:\path\to\repo

# macOS / Linux
./codebase-report scan /path/to/repo
```

The tool reads only this `.env`, never one inside the repo it scans. Setting the
key variable in your environment also works.

Choose the AI provider with `--llm`:

| Flag | Key variable | Default model |
|---|---|---|
| `--llm anthropic` | `ANTHROPIC_API_KEY` | `claude-haiku-4-5` |
| `--llm openai` (default) | `OPENAI_API_KEY` | `gpt-5-mini` |
| `--llm gemini` | `GEMINI_API_KEY` | `gemini-2.5-flash` |

Use `--model` to pick another model, and check the provider's model list
before you ship, because model names change often.

Other flags: `--out DIR`, `--ai` (add an AI description from names and counts only; off by default, so a plain scan makes no network calls), `--ai-files` (also send file contents for per-file summaries), `--yes` (skip the
confirmation prompt), `--include-names` (real contributor names instead of
anonymous IDs), `--max-ai-files N` (default 500), `--concurrency N` (default 4),
`--max-file-size MB` (default 1).

The output is `report.pdf` (the one to read and send), `report.md` (the same report
as text), `report.xlsx` (one Excel sheet per table), `report.json` (the same
data in machine-readable form), `inventory-row.csv` (one row in the buyer's
inventory layout) and `<folder>-codebase-report.zip` (all of them).

The report also has charts (languages, folders, file sizes, commits per month, most
changed files), an analytics section (token estimates, activity trend, maintenance
status, test coverage when the project already has a coverage report, CI on pull
requests, whether git history is complete) and the inventory row. Pull request counts
come from GitHub only when asked for (`--github`, or the toggle on the page); it uses your
GitHub CLI login or `GITHUB_TOKEN`, sends only the repository name and token to GitHub, and
reads back counts. AI is off unless you pass `--ai` or turn the toggle on, and then it sends names and counts only. Token
counts for the buyer use the bundled `o200k_base` tokenizer. Facts only the seller knows can
be typed on the page or passed as `--description`, `--domain`, `--exclusivity`, `--price`, `--repos`, `--scope`, `--notes`.

Git history is detailed: every commit on the checked-out branch (date, short hash,
anonymous author ID, description, files changed, lines added and removed), all
branches (last commit, commits ahead of and behind the main branch, merged or not)
and tags. The full list is in `git-history.csv` and `report.json`; `report.md` shows
the newest 100. Commit descriptions have emails, links and token-like text removed
and are leak-checked. Use `--no-commit-messages` to leave descriptions out.

### File sample

Each report also lists a representative sample: about 10% of the counted files,
picked evenly across languages, top folders and file sizes, so it is a mini version
of the codebase. It is saved as `file-sample.csv` (path, language, lines, tokens) and
summarised in `report.md`. It holds paths and counts only, never file contents; the
buyer can ask for those files afterwards. The pick is repeatable for the same code.

## Prefer not to run an exe?

Paste the prompt in [RUN-WITH-AN-AGENT.md](RUN-WITH-AN-AGENT.md) into your coding
agent. It builds the tool, runs it in the terminal and writes the short description for
you (no API key needed). It is told not to open your code. The exe and the browser page
work exactly as before.

## Build it yourself (to check the code first)

The source is plain Go with no dependencies, about 6,000 lines. Install Go 1.24 or
newer from go.dev/dl, then in the project folder:

```
go build -o codebase-report .
./codebase-report
```

On Windows use `go build -o codebase-report.exe .` and run `.\codebase-report.exe`.
No other tools or packages are needed. `sh build.sh` builds every platform and
writes SHA256SUMS.

## What is and isn't shared

- **Sent to the AI provider the seller picked (only if AI is turned on):** by
  default, only names and counts: languages, folder names, library and service
  names. No source code and no file contents. The exact text is saved as
  `what-was-sent-to-ai.txt`. Only with `--ai-files` (or the page's file-summary
  checkbox) are the largest source files (up to `--max-ai-files`) and the docs
  sent too, for a summary of each file. The tool asks before sending anything.
- **Sent anywhere else:** nothing. The tool never uploads the report.
- **Never read:** `.env` files and folders such as `node_modules`, `vendor`
  and `build`.
- **In the report:** counts, lists, names of libraries, services, hostnames
  and environment variables, and summaries in plain English.
- **Never in the report:** code, file contents, secret values, contributor
  emails, and contributor names unless the seller asks for them.
- **Leak check:** before anything is written, every line of 20 or more
  characters from the source is checked against the report. Any match is
  removed, and the report says how many were removed.

## Build

```
./build.sh   # builds dist/ for Windows, macOS (Intel + Apple Silicon) and Linux
go test ./...
```

The tool uses only Go's standard library. Git history is read with the `git`
command if it's installed on the machine; if it isn't, that section is skipped.
