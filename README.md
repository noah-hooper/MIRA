# MIRA

MIRA is a desktop environment for writing, checking, and studying mathematics in Lean 4. Work on a local project, open a theorem from the Proof Library, or follow a proof back to the lemmas it uses.

## Explore a proof

1. Open **Library → Browse proofs** to search mathlib, Papers With Lean, community projects, and Lean packages. You can also search for a public GitHub repository and add it to your library.
2. Choose **Connections** to see a project’s module map, areas of mathematics, and import graph. A label ending in `.lean` is a source file. A label ending in `/` is a directory you can expand.
3. In the bundled GRH editions, open **Proof Explorer** to trace dependencies or zoom from the Source map to a specific declaration. The inspector links to the Lean source.
4. Use **Add to Notebook** to keep a line with your observations. **Blueprint** turns those notes into a mathematical explanation and keeps the links to Lean.

The editor offers Lean’s Infoview, a project terminal, and Verso Preview for supported projects. Chat can discuss a proof or propose edits to the editor, Notebook, and Blueprint. You choose the provider and review proposed changes.

## Build from source

Install **Python 3.11 or later**, **Node.js 22 or later with npm**, **Git**, and **Go 1.26.11 or later**. On Windows, the native window uses Microsoft Edge WebView2. Linux and macOS open the local editor in the system browser. The build supports Windows x64 and Linux and macOS on x64 or arm64.

From the repository root, run:

```sh
python build.py
```

On systems that name Python 3 `python3`, use `python3 build.py`. The build prepares the proof data, tests the editor, compiles MIRA, and puts the application, Lean launcher, pinned mathlib sources, and notices in `dist/MIRA/`. Open `MIRA.exe` on Windows or `./dist/MIRA/MIRA` on Linux and macOS. Keep the `tools` directory beside the executable.

For the complete Go test suite, run `python build.py --test`. Some integration tests use an installed Lean toolchain or an explicitly supplied test project.

The first build downloads public dependencies and two GRH explorer editions. Their source maps contain 1,597 files. The build verifies the published data against pinned SHA-256 digests and caches it in `.build/`. Later builds reuse those downloads. Use `--cache PATH` to choose a cache or `--offline` after populating the build, Go, and npm caches. Lean can download additional toolchains and packages when you check your own projects.

## Privacy and security

Editing, proof navigation, and notes run on your computer. Asking a cloud assistant can send your question, conversation, and relevant project excerpts to that provider. MIRA’s Ollama integration uses downloaded models through the local Ollama service. The security guide describes data storage, network use, and the project trust boundary. [Security and privacy](SECURITY.md)

## License

MIRA’s original code is available under Apache License 2.0. Upstream Lean projects, proof data, fonts, and libraries retain their own terms and credits. [License](LICENSE) · [Third-party notices](THIRD_PARTY.md)
