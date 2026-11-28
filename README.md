# MIRA

MIRA is a desktop IDE for writing, checking, and studying mathematical proofs in Lean 4. You can build a project on your computer, find a lemma in mathlib, or open a theorem and follow the argument back to the lines of Lean that establish it. For help with a proof, you can connect OpenAI’s ChatGPT, Google Gemini through Antigravity, or a local model through Ollama.

[Build and run MIRA](#build-and-run) · [Connect an AI assistant](#connect-an-ai-assistant)

## Write and check a proof

Open **File → New project** to start a proof, or **File → Open project** to work on an existing one. Choose **Check in Lean**, then place the cursor on a proof step. Lean’s **Infoview** shows the hypotheses available at that point and the goal still to prove.

![The MIRA editor with a proof by induction on the left and the induction hypothesis and remaining goal in Lean’s Infoview on the right.](docs/images/lean-editor.png)

Here the theorem says that the first *n* odd numbers sum to *n*². At the highlighted rewrite, Lean has an induction hypothesis named `ih`. It lets us replace the sum of the first *n* odd numbers by *n*² before adding the next odd number.

## Find a theorem in the Proof Library

In **Library → Browse proofs**, select **Mathlib** and search for `irrational_sqrt`. Open `irrational_sqrt_two` to see how a general result about prime numbers proves that √2 is irrational. **Examples of use** shows where a result appears elsewhere, and **Use in editor** brings it into your own work.

![The Proof Library displays mathlib’s theorem that the square root of two is irrational and its one-line Lean proof.](docs/images/proof-library.png)

The library also indexes **Papers With Lean**, Lean community projects, and packages from **Reservoir**. Choose **Online repositories** to find a public GitHub project and add it to your library. Under **Books**, you can open a text such as Terence Tao’s *Analysis* in **Verso Preview** and read the exposition beside its Lean source.

## Follow a theorem through a project

In **Connections**, choose **Readable** under **Riemann Hypothesis**. It is one of two editions of a Lean project about the zeros of the Riemann zeta function and Dirichlet L-functions. The generalized Riemann hypothesis (GRH) for Dirichlet L-functions says that every nontrivial zero has real part ½. MIRA includes the Lean source and an index of which results use which others, so you can explore either edition without compiling the whole project. [Upstream Lean project](https://github.com/lsernau/grh-lean)

The **Module map** groups the readable edition’s 803 Lean files by directory. Each rectangle is a file. Its area reflects the file’s size, and its color indicates its mathematical field. Open a directory for a closer look, or choose **Areas of mathematics** for a breakdown by field.

![Connections overview for the Riemann Hypothesis project, above a module map colored by mathematical field.](docs/images/module-map.png)

To see which parts of the project depend on one another, open **Connection Graph**. Expand `Lib/` and `New/` to see their directories. Select the arrow from `Spanning/` to `DiscreteSeries/` to see which Lean files account for that connection.

![The Riemann Hypothesis Connection Graph with Lib and New expanded. Arrows run from each file or directory to the one it imports.](docs/images/connection-graph.png)

To follow one argument, open **Proof explorer** and choose `riemannHypothesis` from **Final theorems**. In **Dependencies**, the two arrows into the theorem correspond to the two names on line 5 of `Main.lean`. Select `New.grh` to read its statement and trace its own dependencies. **Source map** locates declarations in their files, and **Hierarchy** lets you zoom out to see how a branch fits into the larger proof.

![The Proof explorer shows New.grh and New.zeta_zeros_on_line feeding into riemannHypothesis, beside the line of Lean that uses both.](docs/images/proof-explorer.png)

Choose **Add to Notebook** to write about a step beside the proof and keep a link back to its source. When you have an argument you want someone else to follow, use **Add to Blueprint** to carry a note and its references into a proof sketch.

## Connect an AI assistant

Open **Settings → Assistant → Answer source** and choose a connection.

| Answer source | How to connect |
| --- | --- |
| **ChatGPT** (OpenAI) | Select **Continue with ChatGPT**, sign in with an eligible ChatGPT account, then choose an available model. |
| **Gemini (Google Antigravity)** | Select **Connect with Google** and sign in with your personal Google account. If the Antigravity CLI is missing, select **Install Antigravity CLI**, reopen MIRA, and connect. |
| **Local model (Ollama)** | Start Ollama on your computer and download a chat model. Select **Refresh connection** in MIRA, then choose the installed model. |

With the induction proof open, try asking *“Where does this proof use the induction hypothesis?”* To keep the explanation, choose a Notebook entry as the writing destination and ask Chat to add it. You can review proposed changes to Lean code, Notebook, or Blueprint before applying them. Cloud requests can include conversation history and relevant project excerpts. The Ollama option runs the model on your computer. [Security and privacy](SECURITY.md)

## Build and run

Install **Python 3.11+**, **Node.js 22+ with npm**, **Git**, and **Go 1.26.11+**. From the repository root, run the following command (use `python3` if needed).

```sh
python build.py
```

| Platform | Launch after the build |
| --- | --- |
| Windows x64 | Open `dist/MIRA/MIRA.exe`. The desktop window uses Microsoft Edge WebView2. |
| Linux or macOS, x64 or arm64 | Run `./dist/MIRA/MIRA`. The local editor opens in your default browser. |

Keep the `tools` directory beside the executable. The first build downloads dependencies, mathlib sources, and both editions of the example project, and verifies the proof data against pinned SHA-256 digests. Later builds reuse the cache in `.build/`. Use `--cache PATH` to choose another location or `--offline` once the build, Go, and npm caches are populated. To include the full Go test suite, run `python build.py --test`. Some integration tests use an installed Lean toolchain or a supplied test project.

## Acknowledgments

The visual design of the **Connections** tab draws on **Pengo Wray**’s Riemann Hypothesis treemap and import graph, and **Andrew V. Sutherland**’s GRH proof explorer. Sutherland’s explorer also provides the dependency indexes, source locations, and graph layouts that MIRA uses for the two Riemann Hypothesis editions. [Pengo Wray’s visualization](https://pengowray.github.io/riemann-zeta-proof-visualizer/) · [Andrew V. Sutherland’s proof explorer](https://math.mit.edu/~drew/grhexplorer/)

**Numberphile**’s mathematics videos inspired the creation of MIRA. [Numberphile](https://www.numberphile.com/)

## License

MIRA’s original code is licensed under Apache 2.0. Upstream Lean projects, proof data, fonts, and libraries retain their respective licenses and credits. [License](LICENSE) · [Third-party notices](THIRD_PARTY.md)

