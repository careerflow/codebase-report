# Run the report tool with your coding agent

Your coding agent (Claude Code, Codex, Cursor and similar) builds the tool, runs it in the
terminal, and writes the short description of your code. The report has counts and names
only. It has no code in it. You need no API key.

## What you do

1. **Clone the tool** (you need Git; the agent will help with Go if it is missing):
   ```
   git clone --branch v0.7.8 --depth 1 https://github.com/careerflow/codebase-report.git
   ```
2. **Open your coding agent inside the new `codebase-report` folder.**
3. **Paste this prompt:**
   ```
   Create a build of this tool for my system and run it for me. Follow AGENTS.md.
   Do not open my code folder.
   ```
4. **Answer the agent.** It asks which folder (and which repositories) to report, asks you
   to sign in to GitHub in your own terminal if needed (`gh auth login`), and asks you to
   answer four questions: company type, industry, region and the basis on which you can sell
   the code. Answer in your own words. The agent must not suggest answers. The last one goes
   into the report buyers read.
5. **Wait.** The tool makes the report, the agent writes the description from names and
   counts, and the tool adds it and rebuilds the PDF, Excel and zip.
6. **Review the report**, then **upload the zip** in our form: https://forms.gle/2joMcpBhyKBZxfG48
   (you need a Google account).

## Is it safe?

- The agent builds the tool and runs its commands. It is told not to read your code folder
  and not to handle tokens. Only the tool reads your folder, on your computer.
- The report holds counts and names, never code. The tool checks for leaks before writing it.
- The agent reads one file of names and counts (languages, folder and library names) to write
  the description. That text goes to the agent's AI provider, which is the service you are
  already using. It is saved in the report folder as `what-was-sent-to-ai.txt` so you can see it.
- GitHub pull request and issue counts are read with your own GitHub login. Folders with no
  `.git` folder skip this.
- You read the report before you send it. Nothing is sent for you.

## If something goes wrong

- **Go is missing:** install it from https://go.dev/dl (or `winget install GoLang.Go` on
  Windows, `brew install go` on Mac), then paste the prompt again.
- **GitHub login needed:** run `gh auth login` in your own terminal, then tell the agent.
- **The agent asks to read your code, or suggests what your answers should be:** say no.
- **The build fails:** email the error text to sohan@careerflow.ai.
