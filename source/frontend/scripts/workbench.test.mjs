import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { EditorState } from "@codemirror/state";
import { history, historyField, undo, redo } from "@codemirror/commands";
import {
  changedLines,
  restoreHunk,
  compactEdit,
  tokenAt,
} from "../web/changes.mjs";
const read = (n) =>
  JSON.parse(readFileSync(new URL("../web/" + n, import.meta.url), "utf8"));
const p = read("proof.json"),
  s = read("states.json");
test("line changes map additions, deletions, replacements and trailing line endings to their original", () => {
  for (const [a, b] of [
    ["a\nb\nc\nd", "x\na\nB\nc"],
    ["a\n\nb\n", "a\nb"],
    ["", "x\n"],
    ["A\nB\nA", "A\nA\nZ"],
    ["abc", ""],
    ["A\nB\nC\n", "A\nB\n"],
    ["x", "x\n"],
  ]) {
    const hunks = changedLines(a, b);
    let current = b;
    for (const h of [...hunks].reverse()) current = restoreHunk(current, h);
    assert.equal(current, a);
    const edit = compactEdit(a, b);
    assert.equal(a.slice(0, edit.from) + edit.insert + a.slice(edit.to), b);
  }
  const h = changedLines(
    p.source,
    p.source.replace(
      "  refine discrim_le_zero fun t ↦ ?_",
      "  exact True.intro",
    ),
  );
  assert.equal(h.length, 1);
  assert.equal(h[0].newAt + 355, 360);
  assert.deepEqual(h[0].added, ["  exact True.intro"]);
  assert.deepEqual(changedLines("a", "a"), []);
  assert.equal(
    tokenAt("  refine discrim_le_zero fun", 10).word,
    "discrim_le_zero",
  );
});
test("undo and redo survive serializing a saved draft and a restore", () => {
  const ex = [history()],
    fields = { history: historyField };
  const a = p.source,
    b = a.replace("linarith", "exact True.intro");
  let state = EditorState.create({ doc: a, extensions: ex });
  state = state.update({ changes: compactEdit(a, b) }).state;
  const data = JSON.parse(JSON.stringify(state.toJSON(fields)));
  state = EditorState.fromJSON(data, { extensions: ex }, fields);
  const view = {
    get state() {
      return state;
    },
    dispatch: (tr) => {
      state = tr.state;
    },
  };
  assert(undo(view));
  assert.equal(state.doc.toString(), a);
  assert(redo(view));
  assert.equal(state.doc.toString(), b);
});
test("chat distinguishes direct edit requests from questions and explicit Ask only", async () => {
  const { requestedAction } = await import("../web/chat-edits.mjs");
  for (const q of ["Replace 2 with 3", "Could you rewrite this proof?", "Please simplify this line", "I want you to rename x"]) {
    assert.equal(requestedAction(q, "auto"), "edit");
    assert.equal(requestedAction(q, "ask"), "ask");
  }
  for (const q of ["What if I replace 2 with 3?", "Explain how the proof changes", "Would this compile?"])
    assert.equal(requestedAction(q, "auto"), "ask");
  assert.equal(requestedAction("Use induction here", "edit"), "edit");
});

test("assistant edits use exact disjoint ranges and preserve Unicode and undo grouping", async () => {
  const { editPlan } = await import("../web/chat-edits.mjs");
  const source = "let α := 1\nexact α";
  const proposed = [{old:"exact α",new:"exact β"}, {old:"let α",new:"let β"}];
  let state = EditorState.create({ doc: source, extensions:[history()] });
  state = state.update({changes:editPlan(source, proposed)}).state;
  assert.equal(state.doc.toString(), "let β := 1\nexact β");
  const view = { get state() { return state; }, dispatch(tr) { state = tr.state; } };
  assert(undo(view));
  assert.equal(state.doc.toString(), source);
  assert.throws(() => editPlan(source, [{old:"α",new:"β"}]), /unique/);
  assert.throws(() => editPlan(source, [{old:"17",new:"3"}]), /unique/);
  assert.throws(() => editPlan(source, [{old:"let α",new:"x"}, {old:"let",new:"y"}]), /overlap/);
  assert.deepEqual(editPlan("", [{old:"",new:"example : True := trivial"}]), [{from:0,to:0,insert:"example : True := trivial"}]);
  assert.deepEqual(editPlan("test", [{old:"test",new:"test"}]), []);
});

test("direct writing, confirmations and ordinary conversation take distinct paths", async () => {
  const {requestedAction} = await import("../web/chat-edits.mjs");
  for (const q of ["Generate lead code of Fermats last theorm in the text editor", "Write Lean code for the binomial theorem", "Prove this in Lean", "Create a lemma in Fermat.lean", "Insert a theorem at the cursor", "Write a Lean proof in the editor and explain it in plain English", "Explain the idea, then write the code in the editor"]) {
    assert.equal(requestedAction(q, "auto"), "write", q);
    assert.equal(requestedAction(q, "ask"), "ask", q);
  }
  for (const q of ["You can edit the code", "you can edit it", "Put that in the editor", "Apply these changes."])
    assert.equal(requestedAction(q, "auto"), "apply", q);
  for (const q of ["Give me an example of a prime", "Why did you choose that argument?", "What if I rename n?", "Write a short explanation of the proof", "Generate Lean code in chat only", "Show me how to prove this in Lean"])
    assert.equal(requestedAction(q, "auto"), "ask", q);
});

test("only complete Lean snippets from a mixed reply can enter the editor", async () => {
  const {leanSnippets,writeCommentary} = await import("../web/chat-edits.mjs");
  const fence = (body,lang="") => "```"+lang+"\n"+body+"\n```";
  const lean = "/-- Fermat's Last Theorem. -/\ntheorem fermatLastTheorem (n : Nat) : n = n := by\n  rfl";
  const toml = '[[lean_lib]]\nname = "Fermat"';
  const answer = ["Paste this Lean statement into Fermat.lean:", fence(lean), fence('defaultTargets = ["Fermat"]'), fence(toml,"toml")].join("\n\n");
  assert.deepEqual(leanSnippets(answer), [lean]);
  assert.deepEqual(leanSnippets([fence(toml),fence("42","lean4"),fence("exact h","lean")].join("\n\n")), ["42","exact h"]);
  assert.deepEqual(leanSnippets("Use this:\n\n```lean\ntheorem unfinished : True :="), []);
  assert.deepEqual(leanSnippets("Please open a file."), []);
  const reason="Since addition recurses on the second argument, the goal reduces to reflexivity.";
  assert.equal(writeCommentary(answer+"\n\n"+reason,"Fermat.lean"),reason);
  assert.equal(writeCommentary(fence(lean),"Fermat.lean"),"Generated Lean code for Fermat.lean.");
});

test("writes insert into an empty draft, preserve adjacent declarations, and replace exact characters", async () => {
  const {editorTarget,writeSnippet,editPlan} = await import("../web/chat-edits.mjs");
  const before = "def α := 2", newCode = "example : True := trivial";
  for (const [doc,anchor,head,code,want,kind] of [
    ["",0,0,newCode,newCode,"file"],
    [before,before.length,before.length,newCode,before+"\n\n"+newCode,"cursor"],
    [before,0,0,newCode,newCode+"\n\n"+before,"cursor"],
    [before,4,5,"β","def β := 2","selection"],
    [before,before.length-1,before.length,"17","def α := 17","selection"]
  ]) {
    let state=EditorState.create({doc,selection:{anchor,head},extensions:[history()]});
    const target=editorTarget(state,"write"), edits=writeSnippet(target,code);
    assert.equal(target.location.kind,kind);
    const changes=editPlan(target.text,edits).map(c=>({...c,from:c.from+target.from,to:c.to+target.from}));
    state=state.update({changes}).state;
    assert.equal(state.doc.toString(),want);
    const view={get state(){return state;},dispatch(tr){state=tr.state;}};
    assert(undo(view));
    assert.equal(state.doc.toString(),doc);
  }
});

test("proof write-ups preserve selection, math and literal source text", async () => {
  globalThis.location = {hash: ""};
  globalThis.sessionStorage = {getItem: () => null};
  const {proofDocument, proofLatex} = await import("../web/proof-export.mjs");

  const {requestedAction}=await import("../web/chat-edits.mjs");
  assert.equal(requestedAction("Draft a Lean proof that addition is commutative", "auto"), "write");
  assert.equal(requestedAction("Write a summary of these tactics", "auto"), "ask");
  const doc = proofDocument(String.raw`# Euclid's argument

If \(p \mid n!\) and \(p \mid (n!+1)\), their difference is one.

The symbol is \`x_1\`. Literal input \(\input{extra}\) stays text.`.replaceAll("\\\`", "\u0060"),
    {file:"Infinite.lean", range:"Lines 41–43 · 144 chars", exact:true});
  assert.equal(doc.title, "Euclid's argument");
  assert.equal(doc.source, "Infinite.lean · Lines 41–43");
  const tex = proofLatex(doc);
  assert.ok(tex.includes(String.raw`\(p \mid n!\)`));
  assert.ok(tex.includes(String.raw`\texttt{x\_1}`));
  assert.ok(!tex.includes(String.raw`\input{extra}`));
  assert.ok(tex.endsWith("\\end{document}\n"));
});

test("chat offers precisely the requested proof files", async () => {
  const {requestedProofFiles: files, alsoShowInChat} = await import("../web/proof-requests.mjs");
  for (const question of [
    "Explain why this proof works.", "Why must p divide 1?", "Write a human-readable proof.",
    "What is LaTeX?", "Explain this identity in LaTeX.", "How do I export as a PDF?",
    "Show me how to generate a PDF.", "Do you support PDF export?", "Rename the Lean variable pdf to weight",
    "Explain in chat; no downloads.", "Can you explain the previous PDF?", "Do I need to download Lean?", "Download mathlib into this project.",
    "I need help understanding this LaTeX proof.", "Can you give me an explanation of this PDF?",
    "I need a PDF reader for this file.", "Save this Lean file.", "Please don’t export the previous answer."
  ]) assert.deepEqual(files(question), [], question);
  for (const [question, expected] of [
    ["Generate a formal proof in LaTeX", ["tex"]], ["Please give me a .tex file.", ["tex"]],
    ["Why is this true? Write up those lines as a PDF.", ["pdf"]], ["PDF too, please.", ["pdf"]],
    ["Write this argument as a PDF and LaTeX.", ["pdf","tex"]],
    ["Write a proof in LaTeX but no PDF.", ["tex"]], ["Export the previous answer.", ["pdf"]],
    ["Convert this PDF to LaTeX.", ["tex"]], ["Save this LaTeX proof as a PDF.", ["pdf"]],
    ["Write a proof that there are no solutions in LaTeX.", ["tex"]],
    ["Generate a PDF but not LaTeX.", ["pdf"]], ["Give me a downloadable version of this proof.", ["pdf"]],
    ["Give me a download link for this proof.", ["pdf"]], ["Provide a LaTeX file and a PDF.", ["tex","pdf"]]
  ]) assert.deepEqual(files(question), expected, question);
  assert.equal(alsoShowInChat("Generate a formal proof in LaTeX"),false);
  assert.equal(alsoShowInChat("Show it here and export a PDF."),true);
});

test("chat and exports preserve headings, math, code and proof endings", async () => {
  const {documentBlocks}=await import("../web/proof-markdown.mjs");
  const answer="### Euclidean division\n\n"+String.raw`For $ + cash and \(m,k\in\mathbb{N}\), the result follows. □`+
    "\n\n"+String.raw`\[\begin{aligned} x_1 &= a \\ &= b \end{aligned}\]`+
    "\n\n### Cantor’s diagonal argument\n\nThis is impossible. "+String.raw`\(\square\)`+
    "\n\n"+String.raw`The operator \(A\square B\) is written`+" `□`."+
    "\n\n```lean\n-- ### literal □\n```";
  const blocks=documentBlocks(answer),runs=blocks.flatMap(b=>b.runs);
  assert.deepEqual(blocks.filter(b=>b.kind==="heading").map(b=>b.runs[0].text),["Euclidean division","Cantor’s diagonal argument"]);
  assert.equal(runs.filter(r=>r.text==="Q.E.D.").length,2);
  assert(runs.some(r=>r.kind==="math" && r.text===String.raw`A\square B`));
  assert(runs.some(r=>r.display && r.text.includes(String.raw`x_1 &= a \\ &= b`)));
  assert(runs.some(r=>r.kind==="code" && r.text==="-- ### literal □"));
});

import {leanHeader, theoremInsertion} from "../web/theorem-import.mjs";
import {unfinishedEdit,requestsScaffold} from "../web/chat-edits.mjs";
test("theorem reuse preserves the header and replaces the selected expression in one undo", () => {
  const hit={module:"Archive.Sensitivity",name:"Sensitivity.huang_degree_theorem"};
  const header="/- license /- nested -/ end -/\nmodule\npublic import Mathlib.Data.Nat.Basic\n";
  const code=header+"\n/-! File notes. -/\nexample : True := by exact sorry";
  assert.equal(leanHeader(code).insert,header.length);
  const pos=code.lastIndexOf("sorry");
  let state=EditorState.create({doc:code,extensions:[history()]});
  const view={get state(){return state;},dispatch(tr){state=tr.state;}};
  state=state.update({changes:theoremInsertion(code,pos,pos+5,hit)}).state;
  assert.equal(state.doc.toString(),header+"import Archive.Sensitivity\n\n/-! File notes. -/\nexample : True := by exact "+hit.name);
  assert(undo(view));assert.equal(state.doc.toString(),code);
  assert(redo(view));assert.equal((state.doc.toString().match(/import Archive/g)||[]).length,1);
  const already="import Archive.Sensitivity\n\nexample := by exact ";
  assert.equal(theoremInsertion(already,already.length,already.length,hit).length,1);
  assert.equal(theoremInsertion("",0,0,hit)[0].insert,"import Archive.Sensitivity\n\n#check "+hit.name);
});
test("unfinished proof detection ignores comments and strings and respects explicit scaffold requests",()=>{
  assert(unfinishedEdit([{new:"theorem fail : False := by exact sorry"}]));
  assert(unfinishedEdit([{new:"example : False := by admit"}]));
  assert(!unfinishedEdit([{new:'/- outer /- sorry -/ inner admit -/\n#check "sorry" -- sorryAx\ntheorem yes : True := True.intro'}]));
  assert(requestsScaffold("Please give a scaffold"));
  assert(!requestsScaffold("Please remove the placeholder and complete the proof"));
});

test("restore a deleted header import without altering edits or importing commented examples", async () => {
  const {missingImports}=await import("../web/import-repair.mjs");
  const orig="module\n/- import Wrong -/\npublic import A\nimport Mathlib.Tactic\nimport Z\n\nexample : True := trivial\n";
  const draft=orig.replace("import Mathlib.Tactic\n","").replace("True","False");
  const [fix]=missingImports(orig,draft);
  assert.equal(fix.title,"Restore import Mathlib.Tactic");
  const [e]=fix.changes;
  assert.equal(draft.slice(0,e.from)+e.insert+draft.slice(e.to),orig.replace("True","False"));
  assert.deepEqual(missingImports(orig,orig+"-- edit"),[]);
});
