# Instructions for an AI coding agent

A person asked you to build and start this tool on their computer. The tool writes a
report about their code (counts and names only, no source code). **Your job is only to
build it and start it.** The person does everything else themselves, in the page the
tool opens.

## Rules

- Do not open, read, list, search or print anything in the person's code folder. You do
  not even need to know where it is. The tool reads it, on their computer.
- Do not fill in, click or submit anything in the page. Do not answer its questions for
  the person. They choose the folder and type the details themselves.
- Do not ask for, read or handle any API keys, tokens or passwords.
- Do not run `scan`, and do not upload, send or email anything.
- Run only the steps below. If a step fails, show the person the error and stop.

## Steps

1. Run `go version`. If Go is missing or older than 1.24, tell the person to install it
   (https://go.dev/dl, or `winget install GoLang.Go` on Windows, `brew install go` on
   Mac) and stop.
2. In this folder, build for this computer: `go build -o codebase-report .`
   (on Windows: `go build -o codebase-report.exe .`). Nothing else is downloaded.
3. Start it: `./codebase-report ui` (on Windows: `.\codebase-report.exe ui`). Start it in
   the background so you can keep talking. It opens the page in the person's browser and
   prints an address that starts with `http://127.0.0.1`. If you cannot run a background
   process, give the person the command and let them run it in a terminal.
4. Tell the person, in a few words: the page is open (or give them the address), they
   should choose their code folder and fill in the details there, review the report, and
   upload the zip it makes in the form the page links to. Then stop.
