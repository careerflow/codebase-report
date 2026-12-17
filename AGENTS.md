# Instructions for an AI coding agent

A person asked you to build this tool, run it on their computer, and finish their report.
The tool writes a report about their code: counts and names only, **never source code**.
You drive it in the terminal. You do not use the browser page.

## Rules

- **Never open, read, list, search or print anything in the person's code folder.** Only the
  tool reads it. The only files you read are the ones named in the steps below.
- Never ask for, read, print or handle a token, password or API key. If GitHub needs a
  login, the person does it in their own terminal (step 4).
- The four details (step 5) are the person's own statements, and the last one is a claim
  about who owns the code that buyers will read. Ask them in chat, in plain words, and use
  exactly what the person types. Never suggest, give examples of, fill in, correct, reword
  or infer an answer, even from what you know about them or their company.
- Do not upload, email or send anything. The person uploads the zip themselves.
- **Never set a timeout on `scan` or `finish`**, and never stop them early. Big code can take
  many minutes. If your shell tool has a time limit, run the command in the background and
  wait until it exits (watch its output for `NEXT:` or `DONE`). A killed scan has to start over.
- **One step at a time.** Run each command alone and wait for it to finish before starting the
  next one or writing the next file. Never run two steps in the same call.
- Run only the commands below. If one fails, show the person the message and follow what
  it says. If it does not say what to do, stop.

## Steps

1. **Check Go.** Run `go version`. If Go is missing or older than 1.24, tell the person to
   install it (https://go.dev/dl, `winget install GoLang.Go` on Windows, `brew install go`
   on Mac) and stop.
2. **Build.** In this folder run `go build -o codebase-report .` (Windows:
   `go build -o codebase-report.exe .`). Use `./codebase-report` (Windows `.\codebase-report.exe`)
   below.
3. **Ask the person for the folder** that holds the code to report: one repository, or a
   folder with many. Do not look inside it. Run `codebase-report repos "<folder>"`. It
   prints only repository names. If there are several, ask which ones to include (all is
   fine) and remember the names for `--only name1,name2`.
4. **GitHub login.** Pull request and issue counts are required for repositories that have a
   GitHub remote. Ask the person to run `gh auth login` in their own terminal (or set
   `GITHUB_TOKEN` there) if they have not. Folders with no `.git` folder skip this
   automatically. The tool tells you if a login is missing.
5. **The person's details.** Ask these four questions, one message, no examples and no
   suggestions: (1) company type, (2) industry, (3) region, (4) on what basis do they have the
   right to sell this code. Wait for their answers. If one is empty, ask again. Then save
   exactly their words:
   `codebase-report about --company-type "<their words>" --industry "<their words>" --region "<their words>" --rights "<their words>"`
   It writes `about.txt`. (They can also run `codebase-report about` with no options and fill
   in the file themselves if they prefer.)
6. **Make the report.** Run
   `codebase-report scan "<folder>" --agent --about about.txt` (add `--only name1,name2` if
   they picked some). It runs on its own, takes a while on big code, and prints
   `NEXT: read ONLY .../ai-prompt.txt`. Exit code 3 means GitHub counts failed or a login
   is missing: tell the person what it printed and run the same command again after they
   fix it.
7. **Write the descriptions.** Read only `codebase-report-out/ai-prompt.txt`. It has names
   and counts, no code. For each repository write the answer in the format it asks for into
   `codebase-report-out/ai-answer.txt`. Describe only what the names and counts support.
   Do not invent products or customers. Fill in every field a section asks for: a detailed
   DESCRIPTION, ORIGIN (public or private, fork or open source, from the origin line), BUILT WITH AI (from the AI coding assistance line), SUBPROJECTS (name each child of a monorepo or linked repository and say what
   it probably does, using your own answers for those repositories), AI USE, DOMAIN and
   COMPONENTS. Write plain, confident statements: never "probably", "likely", "appears" or "may", and never cite the source ("per the README"). If README excerpts are given, use them but paraphrase; never copy sentences. If a section has a SAMPLE field, open only the files in the candidate list it names (this is the one time you may open the code folder), choose the number of files it asks for, and add `SAMPLE:` with one path per line. Never choose files with passwords, keys or tokens. Read it and write the answers straight away. Do not
   ask the person for permission first: the file holds only names and counts, and the
   person has already agreed to this by choosing the agent route.
8. **Finish.** Run `codebase-report finish --out codebase-report-out`. It adds your text to the
   scan that was already saved (it does not read the code folder again, so it is quick),
   checks the report for leaks, and rebuilds the PDF, Excel and zip. Never open
   `scan-state.json`, and never upload it: it is a working file like `run.json`. If it says an answer is
   unusable, fix `ai-answer.txt` as it says and run it again.
9. **Hand over.** Tell the person the zip path it printed and that they should look the
   report over, then upload the zip in the form at https://forms.gle/2joMcpBhyKBZxfG48
   (they need a Google account). Then stop.

The browser page (`codebase-report ui`, or double-clicking the app) is for people with no
agent. You do not need it.
