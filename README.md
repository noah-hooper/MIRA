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

### Browse Papers With Lean

In **Library → Browse proofs**, choose **Papers With Lean** and select a paper. **Paper** opens the article, **Author’s source** opens the authors’ repository, and **Read proof** lets you explore the formalization in MIRA.

![Papers With Lean results with Maria Teresa Arias’s paper on cellular automata selected. The detail pane shows the author, subject tags, article, and Lean source.](docs/images/papers-with-lean.png)

### Browse Lean community projects

In **Library → Browse proofs**, choose **Lean community projects** and select **Tao’s Analysis I**. The listing gives you two ways into the same work. **Open companion book** opens the published text, and **Open as project** brings the Lean files into the editor.

![Lean community projects in the Proof Library with Tao’s Analysis I selected and its Open companion book and Open as project actions visible.](docs/images/community-projects.png)

### Browse books and blueprints

Open **Library → Books** to find companion texts, mathlib documentation, and project blueprints. Choose **Open in Verso Preview** beside **Analysis** to read the Lean companion to Terence Tao’s *Analysis I*. The same tab includes *Mathematics in Lean* and the blueprint for *Fermat’s Last Theorem*.

![The Books tab lists mathlib documentation, Mathematics in Lean, Tao’s Analysis, and the Fermat’s Last Theorem blueprint, each with an Open in Verso Preview button.](docs/images/library-books.png)

### Read the Peano axioms beside the Lean code

To read the source alongside the book, return to **Tao’s Analysis I** under **Lean community projects** and choose **Open as project**. Open `Analysis/Section_2_1.lean` and select **Verso Preview**. For the side-by-side layout, set **Settings → Appearance → Proof tools** to **Right of the editor**. Section 2.1 introduces the Peano axioms. In the companion’s Lean source, you can see exactly how `zero` and the successor operation `succ` construct the chapter’s natural numbers. [Companion chapter](https://teorth.github.io/analysis/Analysis/Section_2_1/) · [Lean source](https://github.com/teorth/analysis/blob/main/Analysis/Section_2_1.lean)

![Section_2_1.lean open at the definition of the natural numbers on the left, with the matching Peano Axioms chapter open in Verso Preview on the right.](docs/images/tao-peano.png)

Under **Browse proofs**, choose **Lean packages (Reservoir)** to find reusable Lean packages or **Online repositories** to add a public GitHub project to your library.

## Follow a theorem through a project

In **Connections**, choose **Readable** under **Riemann Hypothesis**. It is one of two editions of a Lean project about the zeros of the Riemann zeta function and Dirichlet L-functions. The generalized Riemann hypothesis (GRH) for Dirichlet L-functions says that every nontrivial zero has real part ½. MIRA includes the Lean source and an index of which results use which others, so you can explore either edition without compiling the whole project. [Upstream Lean project](https://github.com/lsernau/grh-lean)

The **Module map** groups the readable edition’s 803 Lean files by directory. Each rectangle is a file. Its area reflects the file’s size, and its color indicates its mathematical field. Open a directory for a closer look, or choose **Areas of mathematics** for a breakdown by field.

![Connections overview for the Riemann Hypothesis project, above a module map colored by mathematical field.](docs/images/module-map.png)

To see which parts of the project depend on one another, open **Connection Graph**. Expand `Lib/` and `New/` to see their directories. Select the arrow from `Spanning/` to `DiscreteSeries/` to see which Lean files account for that connection.

![The Riemann Hypothesis Connection Graph with Lib and New expanded. Arrows run from each file or directory to the one it imports.](docs/images/connection-graph.png)

### Trace a lemma in the Proof Explorer

Open **Proof explorer → Source map** and search for `New.Exchange.seesaw_periods`. Select the lemma to see its Lean statement on line 653 of `src/Lib/Weil/Seesaw.lean`. With the map focused, press **Home** to see where its connections fall across the project. Blue paths mark the lemma’s prerequisites and orange paths mark the results that use it.

![Zoomed-out Source map for New.Exchange.seesaw_periods with connections spanning several directories and its declaration highlighted on line 653 in the inspector.](docs/images/proof-source-map.png)

Switch to **Hierarchy** and choose **Parent graph**. The same lemma stays selected while the graph shows how its branch fits into the proof of `New.Data.exists_transfersPeriods_of_turn`. Zoom into a box to follow that part of the argument.

![Hierarchy view with the branch containing New.Exchange.seesaw_periods nested inside the argument for New.Data.exists_transfersPeriods_of_turn. The inspector shows the same Lean declaration.](docs/images/proof-hierarchy.png)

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
