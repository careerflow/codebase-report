# Run the report tool with your coding agent

Your coding agent (Claude Code, Codex, Cursor and similar) builds the tool for your
computer and starts it. **You** then use the page that opens: you pick your code folder
and fill in the details. The agent never touches your code or your answers.
The report has counts and names only. It has no code in it.

## What you do

1. **Clone the tool** (you need Git; the agent will help with Go if it is missing):
   ```
   git clone --branch v0.7.7 --depth 1 https://github.com/careerflow/codebase-report.git
   ```
2. **Open your coding agent inside the new `codebase-report` folder.**
3. **Paste this prompt:**
   ```
   Create a build of this tool for my system and run it for me.
   Do not open my code folder. I will fill in the page myself.
   ```
   Your agent also reads `AGENTS.md` in this folder, which holds the exact steps and rules.
4. **In the page that opens in your browser:** choose the folder that holds your
   repositories, fill in the details (company type, industry, region, rights basis), and
   press **Create my report**.
5. **Review the report** on the results page.
6. **Upload the zip** in our form: click **Open the upload form** in the page, add your
   details and upload it. You need a Google account. The form is at https://forms.gle/2joMcpBhyKBZxfG48

## Is it safe?

- The agent only builds the tool and starts it. It is told not to read your code folder,
  not to use the page, and not to handle keys.
- The tool reads your folder itself, on your computer. The report holds counts and names,
  never code.
- The AI description sends only names and counts to the AI provider you choose, and only if
  you paste a key in the page. Leave the key empty and it is skipped with a note. GitHub
  counts are read only if you sign in. You can turn either off in the page.
- You read the report before you send it. Nothing is sent for you.

## If something goes wrong

- **Go is missing:** install it from https://go.dev/dl (or `winget install GoLang.Go` on
  Windows, `brew install go` on Mac), then paste the prompt again.
- **The page did not open:** copy the address the agent shows you (it starts with
  `http://127.0.0.1`) into your browser.
- **The agent asks to read your code or fill in the page:** say no.
- **The build fails:** email the error text to sohan@careerflow.ai.
