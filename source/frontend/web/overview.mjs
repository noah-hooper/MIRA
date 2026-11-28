const declaration =
  /^\s*(?:@\[[^\]]+\]\s*)*(?:(?:private|protected|noncomputable|public|nonrec|unsafe|partial)\s+)*(theorem|lemma|example|def|abbrev|instance|inductive|structure|class|axiom|opaque)\b\s*([^\s({:\[]*)/u;
function codeLines(source) {
  let depth = 0;
  return source.split("\n").map((line) => {
    let out = "",
      str = false;
    for (let i = 0; i < line.length; i++) {
      if (!str && line.startsWith("/-", i)) {
        depth++;
        i++;
        continue;
      }
      if (depth) {
        if (line.startsWith("-/", i)) {
          depth--;
          i++;
        }
        continue;
      }
      if (!str && line.startsWith("--", i)) break;
      if (line[i] === '"') {
        str = !str;
        out += " ";
        continue;
      }
      if (str && line[i] === "\\") {
        i++;
        continue;
      }
      out += str ? " " : line[i];
    }
    return out;
  });
}
function explain(line) {
  const s = line.trim().replace(/^[·|]\s*/u, ""),
    arg = s.split(/\s+/u).slice(1).join(" ").slice(0, 88);
  if (/^constructor\b/.test(s))
    return "Split the goal into the parts required by its constructor.";
  if (/^induction\b/.test(s))
    return (
      "Use induction on " +
      arg.replace(/\s+(?:with|generalizing).*$/u, "") +
      "."
    );
  if (/^(?:cases|by_cases|rcases)\b/.test(s))
    return "Separate the possible cases for " + arg + ".";
  if (/^intro(?:s)?\b/.test(s))
    return "Introduce " + arg + " into the assumptions.";
  if (/^have\b/.test(s))
    return (
      "Establish the intermediate claim " + arg.split(/\s*(?::=|:)/u)[0] + "."
    );
  if (/^obtain\b/.test(s))
    return (
      "Extract witnesses or hypotheses from " +
      (s.split(" := ")[1] || "the preceding result") +
      "."
    );
  if (/^exact\b/.test(s)) return "Close this goal with " + arg + ".";
  if (/^(?:apply|refine)\b/.test(s))
    return (
      "Reduce the goal to the premises of " +
      (arg.match(/^[^\s(]+/u)?.[0] || arg) +
      "."
    );
  if (/^rw\b/.test(s))
    return "Rewrite the goal or hypothesis using " + arg + ".";
  if (/^(?:simp|simpa)\b/.test(s))
    return arg
      ? "Simplify using " + arg + "."
      : "Simplify the goal using Lean’s simplification rules.";
  if (/^rfl\b/.test(s))
    return "Close the equality because both sides reduce to the same expression.";
  if (/^(?:omega|ring|linarith|nlinarith|decide|norm_num|positivity)\b/.test(s))
    return "Discharge this step with " + s.split(/\s/u)[0] + ".";
  if (/^(?:sorry|admit)\b/.test(s))
    return "This step has been left unfinished.";
  if (/^calc\b/.test(s))
    return "Connect the result through a chain of intermediate expressions.";
  if (/^\|/.test(line.trim()))
    return "Handle the " + s.split(/\s+/u)[0] + " case.";
  return null;
}
export function outline(source, caret) {
  const lines = codeLines(source),
    decls = [];
  for (let i = 0; i < lines.length; i++) {
    const m = lines[i].match(declaration);
    if (m)
      decls.push({
        kind: m[1],
        name: m[1] === "example" ? "Example" : m[2],
        i,
      });
  }
  const theorems = decls.filter((d) =>
    ["theorem", "lemma", "example"].includes(d.kind),
  );
  if (!theorems.length) {
    const imports = lines.flatMap((l, i) =>
      /^\s*(?:public\s+)?import\s/u.test(l)
        ? [
            {
              line: i,
              text: "Import " + l.replace(/^.*?import\s+/u, "").trim() + ".",
            },
          ]
        : [],
    );
    return {
      summary: decls.length
        ? "This file defines " +
          decls
            .map((d) => d.name)
            .slice(0, 12)
            .join(", ") +
          "."
        : imports.length
          ? "This file brings the following modules into scope."
          : "There are no theorem declarations in this file yet.",
      steps: imports,
    };
  }
  const active = theorems.filter((d) => d.i <= caret).at(-1) || theorems[0],
    next = decls.find((d) => d.i > active.i);
  const end = next?.i ?? lines.length,
    part = lines.slice(active.i, end),
    head = part
      .join("\n")
      .split(/:=|\bwhere\b/u)[0]
      .trim();
  let summary, steps;
    steps = part.flatMap((l, j) => {
      const text = explain(l);
      return text ? [{ line: active.i + j, text }] : [];
    });
    if (/Pairwise/u.test(head) && /\.Perm\b|List\.Perm/u.test(head))
      summary =
        "The result has two parts. The output is ordered, and it is a permutation of the input, so sorting preserves every element and its multiplicity.";
    else if (/\binduction\b/u.test(part.join("\n")))
      summary =
        "The proof uses induction. It establishes the starting case and uses results for smaller cases to reach the claimed result.";
    else if (/↔/u.test(head) && steps.some((s) => s.text.startsWith("Split")))
      summary =
        "The theorem states an equivalence. Its proof separates the two implications and proves each direction.";
    else if (steps.length)
      summary =
        steps.length === 1
          ? steps[0].text
          : "The first step is to " +
            steps[0].text[0].toLowerCase() +
            steps[0].text.slice(1);
    else
      summary =
        "Read the statement and the proof term that Lean checks for this declaration.";
    if (!steps.length)
      steps = [
        { line: active.i, text: "Go to the declaration and its proof term." },
      ];
  return { summary, steps, enclosing:active.i <= caret && caret < end ? {name:active.name,from:active.i,to:end} : null };
}
