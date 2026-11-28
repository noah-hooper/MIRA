# Security and privacy

## What stays on your computer

MIRA starts a loopback HTTP service on a randomly assigned port. Desktop API calls require a per-launch session token. The API checks the request host and origin. Keep the launch URL printed by the optional headless mode private.

Projects, saved drafts, reading caches, bookmarks, and conversation history live on disk. A project notebook is saved as `MIRA-notebook.json` in that project. Blueprint saves Lean files in the project. The standard platform configuration directory holds the MIRA profile and also supports older ProofLens profiles. These files share the protection of the operating-system account. A synced project folder can also be visible to its sync provider. Local chat history and notes are ordinary user data.

For a saved ChatGPT connection, MIRA encrypts the token set with a key held in the operating system’s credential store. When storage is unavailable, a new connection can be session-only. The Google Antigravity CLI manages its own sign-in.

## When information leaves the computer

- **Assistant.** Sending a chat message can include previous messages, selected or relevant Lean code, a file list, diagnostics, and the note or Blueprint passage being discussed. The context chip in Chat shows the current context. A cloud provider receives the request you send. The local Ollama option connects to loopback and requires local model weights.
- **Proof Library and previews.** Searches, updates, repository downloads, and published books contact their respective hosts. Search services receive the search terms. An external book or blueprint can load resources from its publisher. Following a source can enable background update checks when you opt in.
- **Lean and Lake.** Toolchains and dependencies are downloaded from their configured sources. Building a project can run the project’s Lean and Lake code with your account’s filesystem and network permissions. Review unfamiliar projects before trusting them or using their terminal.
- **Source build.** Building this repository fetches public code, package metadata, mathlib sources, Elan, and pinned GRH data. The build can use local caches for repeat builds.

## Reporting a vulnerability

Use the repository’s **Security → Report a vulnerability** option if its maintainers have enabled private reporting. Keep credentials, chat transcripts, personal source files, and session URLs out of public issues. A minimal example with synthetic data is sufficient.
