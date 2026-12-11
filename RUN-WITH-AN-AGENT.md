# Run it with your own AI agent (no exe)

For sellers who would rather not run an exe. You paste one prompt into the coding
agent you already use (Claude Code, Codex, Cursor, Copilot agent and similar). The
agent downloads the tool's source, builds it on your machine, runs it on your
code and gives you a zip to email. The prompt tells the agent not to open your
code, so only command output passes through it.

## What the seller does

1. Open your agent in an empty working folder (not inside your code).
2. Paste the prompt below. Change `<YOUR CODE FOLDER>` to the folder that holds your
   repositories (one repository, or a folder of many).
3. When it finishes, email the zip it names to sohan@careerflow.ai.

## The prompt

```
I want to create a codebase report with an open-source command line tool. The report
describes my code (size, languages, libraries, git history) and contains no source code.

IMPORTANT RULES, follow them exactly:
- Do NOT open, read, list, search, summarise or print any file inside my code folder
  yourself. Only the tool may read it. My code must not pass through you.
- Do NOT ask for, read or handle any API keys, tokens or passwords. Do not turn on
  AI or GitHub features. Run the tool with its defaults.
- Run only the commands below. If one fails, show me the error message and stop.
  Do not try to fix it by looking inside my code folder.
- Do not upload or send anything anywhere, and do not send email for me.

My code folder: <YOUR CODE FOLDER>

Steps:
1. Check Go 1.24 or newer is installed (go version). If it is not, tell me to install
   it from https://go.dev/dl and stop.
2. In a NEW empty folder that is not inside my code folder, download the tool's source
   from https://github.com/careerflow/codebase-report (tag v0.7.5), for example:
   git clone --branch v0.7.5 --depth 1 https://github.com/careerflow/codebase-report.git codebase-report-src
3. cd codebase-report-src, then build it: go build -o codebase-report .
   (It has no dependencies, so nothing else is downloaded.)
4. Run it on my folder and write the output next to the tool, for example:
   ./codebase-report scan "<YOUR CODE FOLDER>" --out ../codebase-report-out
   (On Windows the program is codebase-report.exe.)
   If my folder holds several git repositories it makes one report for each plus a
   manifest.csv.
5. When it finishes, tell me the full path of the zip (named <folder>-codebase-report.zip) inside the output
   folder, and how many repositories it reported on. Nothing else.

Then I will look at the report myself and email the zip to sohan@careerflow.ai.
```

## What the agent sees and what it doesn't

- It sees the commands it runs and their output (progress lines, the output folder).
- It is told not to open your code, and the tool reads your folder itself on your
  machine. The report contains counts and names, never code.
- The prompt leaves AI and GitHub off, so the tool makes no network calls. Only the
  agent's own download of the tool's source goes over the network.

## If something goes wrong

- *Go is missing:* install it from https://go.dev/dl and run the prompt again.
- *Build fails:* send the error text to sohan@careerflow.ai.
- *Your agent asks to read your code:* say no. The tool does not need it to.
