# Third-party materials

The root license covers MIRA’s original source. The following components have their own upstream notices.

| Material | Origin and license information |
| --- | --- |
| Lean, mathlib, and the Cauchy–Schwarz example | The build follows the revisions in [the Lake manifest](source/offline/lake-manifest.json). Every file of the mathlib source bundle is verified against the pinned tree. Upstream license files travel with it. The worked example has a [mathlib attribution](source/frontend/web/licenses/Mathlib-NOTICE.txt). |
| GRH Lean source editions | The compact and readable Lean sources come from [grh-lean](https://github.com/lsernau/grh-lean/tree/72fead102f663d5c7a407964a13dc0cf9d977207). The archives retain their attribution and license. See the two editions’ LICENSE, NOTICE and ATTRIBUTION files in [notices](source/notices). |
| GRH explorer data | Andrew V. Sutherland’s [GRH proof explorer](https://math.mit.edu/~drew/grhexplorer/) supplies the declaration indexes, layout, and source occurrences. The source checkout includes checksums and a build-time reader for those public inputs. MIRA renders and navigates them locally. This project grants no additional license to the upstream data. [Explorer credit](source/notices/grh-explorer-data.txt) |
| Other catalog indexes | The library indexes public declaration names, locations, package metadata and project listings. The in-app links identify individual repositories and revisions. Reading or downloading a project is subject to its own license. |
| Unicode abbreviations and the offline Lean Language Reference | The abbreviations originate in vscode-lean4. The reference text is adapted from the [Lean Language Reference](https://lean-lang.org/doc/reference/). Their notices are in [web licenses](source/frontend/web/licenses). |
| Lean Infoview | The bundled Infoview identifies its version, upstream source and included dependencies in its [distribution notice](source/frontend/web/vendor/lean-infoview/NOTICE.txt). |
| Editor, terminal and rendering | npm dependencies are pinned in [package-lock.json](source/frontend/package-lock.json). The build gathers their licenses. Marked, KaTeX, xterm.js and its fit addon, PDF-lib, fonts, and the desktop libraries have notices in [web licenses](source/frontend/web/licenses) and [desktop notices](source/notices). |
| MD4Lean and md4c | The starter project includes a pinned MD4Lean source tree and its native parser. See the [MD4Lean license](source/examples/MD4Lean/LICENSE) and [md4c license](source/examples/MD4Lean/md4c/LICENSE.md). |
| Elan | The build downloads the checksummed official [Elan 4.4.0 release](https://github.com/leanprover/elan/releases/tag/v4.4.0). The Apache-2.0 and MIT notices accompany the launcher. |
