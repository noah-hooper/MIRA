import { proofTokens } from "./proof-markdown.mjs";
import { asksForProse } from "./proof-requests.mjs";

const polite = /^(?:(?:hey|hi|please|kindly|now|also)[,\s]+|(?:can|could|would|will) you (?:please )?|(?:i (?:want|need)(?: you)? to |let['’]?s |go ahead and ))+/i;
const change = /^(?:edit|rewrite|refactor|replace|remove|delete|fix|correct|change|update|modify|insert|append|add|rename|simplify|implement|make|swap|convert|apply)\b/i;
const generate = /^(?:write|draft|generate|create|produce|type|code|implement|formali[sz]e|state|prove|put|insert|add|give me)\b/i;
const compose = /^(?:write|draft|generate|create|produce|type|formali[sz]e)\b/i;
const leanSubject = /\b(?:lean(?:\s*4)?|code|theorem|lemma|tactic|proof|example|definition|function|inductive|structure|instance)\b/i;
const editorDestination = /\b(?:in(?:to)?|to|at|inside)\s+(?:(?:the|this|my|current|active|text|code|empty|new|open)\s+)*(?:editor|file|buffer|cursor|caret|[\w./-]+\.lean)\b/i;
const proseRequest = /^(?:write|draft|generate|create|give me)\s+(?:(?:me|a|an|the|short|brief|detailed)\s+)*(?:summary|explanation|description|outline|overview|walkthrough|hint)\b/i;
const confirmPrior = /^(?:you can (?:edit|write|insert|apply|add)|(?:yes[, ]+)?(?:apply|insert|paste|put|use|write|do))\s+(?:(?:the|that|this|these|your|previous)\s+)?(?:it|that|this|code|edits?|changes?|snippet|suggestion|proof|version)(?:\s+(?:directly|please|now|for me|in(?:to)? (?:the |my |this )?(?:text )?(?:editor|file)|to (?:the |my |this )?file))*[.!?]*$/i;
const chatOnly = /\b(?:don['’]t|do not|without)\s+(?:actually\s+)?(?:edit(?:ing)?|chang(?:e|ing)|writ(?:e|ing)|apply(?:ing)?)\s+(?:the |my |this )?(?:file|code|editor|draft)\b|\b(?:in chat only|only in chat|just show me|show me how to)\b/i;

export function requestedAction(question, mode) {
  const full = question.trim().replace(polite, "");
  if (mode === "ask" || chatOnly.test(full)) return "ask";
  // “Write it in Lean and explain it in plain English” asks for both outputs.
  const clauses = full.split(/(?:\s+(?:and(?: then)?|then)\s+|[,;]\s*(?:(?:and|then)\s+)?)(?=(?:write|generate|insert|explain|describe|tell|show|give|summari[sz]e)\b)/i);
  const request = clauses.find(c => generate.test(c) && editorDestination.test(c)) || clauses[0];
  if (asksForProse(request) || proseRequest.test(request)) return "ask";
  if (confirmPrior.test(full)) return "apply";
  if (generate.test(request) && /\b(?:lines?\s+\d+|L\d+)\b|\.lean:\d+/i.test(request)) return "write";
  if (generate.test(request) && (editorDestination.test(request) ||
      (compose.test(request) && leanSubject.test(request)) ||
      /^(?:prove|state|implement|give me)\b.*\b(?:in lean|lean (?:code|4|theorem|proof))\b/i.test(request))) return "write";
  if (mode === "edit" || change.test(request)) return "edit";
  if (/^(?:what|which|how|why|when|where|who|explain|compare|review|summari[sz]e|show me|give me|would this|does|is|are)\b/i.test(request)) return "ask";
  return "auto";
}

// Unlabelled snippets from chat can include both Lean source and a Lake configuration.
const leanStart = /^(?:(?:private|protected|noncomputable|unsafe|partial|scoped|local)\s+)*(?:import|open|namespace|section|variable|universe|theorem|lemma|example|def|abbrev|axiom|inductive|structure|class|instance|notation|end|by|exact|apply|intro|have|let|show|calc|simp|rfl|rw|omega|decide|sorry|admit)\b|^#(?:check|eval|print|reduce)\b/;
function looksLikeLean(text) {
  const body = text.trimStart().replace(/^(?:(?:\/\-[\s\S]*?\-\/|--[^\n]*|@\[[^\n]*?\])\s*)*/, "");
  return leanStart.test(body);
}
export function leanSnippets(answer) {
  const snippets = [];
  for (const token of proofTokens(answer)) {
    if (token.type !== "code" || !token.text.trim()) continue;
    const language = (token.lang || "").trim().toLowerCase();
    if (language ? !/^(?:lean|lean4)$/.test(language) : !looksLikeLean(token.text)) continue;
    const lines = token.raw.trimEnd().split("\n");
    const fence = lines[0].trimStart().match(/^(`{3,}|~{3,})/);
    if (!fence || lines.length < 3) continue;
    const closing = lines.at(-1).trim();
    if (closing.length >= fence[1].length && [...closing].every(c => c === fence[1][0])) snippets.push(token.text);
  }
  return snippets;
}

// Keep the mathematical commentary that accompanies a write. Old provider replies may also include
// copy/paste instructions or unrelated Lake configuration for a second file.
export function writeCommentary(answer, file) {
  const directions = /^(?:(?:please\s+)?(?:paste|copy|add this to)\b|i (?:can(?:not|[’']t) (?:apply|edit|write directly|access your)|can (?:only )?propose (?:an? |the |these )?edits?)\b)|\b(?:lakefile\.(?:lean|toml)|defaultTargets)\b/i;
  const parts = proofTokens(answer).filter(t => t.type !== "code" &&
    !(t.type === "paragraph" && (directions.test(t.text) || /^(?:here(?:[’']s| is)|use this)\b[^\n]*:\s*$/i.test(t.text))));
  return parts.map(t => t.raw).join("").trim() || "Generated Lean code for " + file + ".";
}

export function requestedLines(question) {
  const matches = [...question.matchAll(/(?:\b(?:lines?\s+|L(?=\d))|\.lean:)(\d+)(?:\s*(?:[-–—]|through\b|to\b)\s*(?:L|line\s+)?(\d+))?\b/gi)];
  if (!matches.length) return null;
  if (matches.length > 1) throw Error("Specify one destination line or one continuous range per edit.");
  const [, start, stop] = matches[0];
  const prefix = question.slice(0, matches[0].index).trimEnd();
  const edge = /\bbefore$/i.test(prefix) ? "before" : /\bafter$/i.test(prefix) ? "after" : "";
  return {start:Number(start), end:Number(stop || start), edge};
}

export function requestedFile(question) {
  const names = [...question.matchAll(/(?:`([^`\n]+\.lean)`|"([^"\n]+\.lean)"|(?:^|[\s(])([\p{L}\p{N}_./\\'-]+\.lean))(?=[:\s,.)?!`]|$)/giu)]
    .map(m => (m[1] || m[2] || m[3]).replaceAll("\\","/").replace(/^\.\//,""));
  const distinct = [...new Set(names)];
  if (distinct.length > 1) throw Error("Name one destination file per edit. You can refer to other project code by declaration name.");
  return distinct[0] || "";
}

export function resolveProjectPath(name, manifest) {
  if (manifest.includes(name)) return name;
  const matches = manifest.filter(path => path.endsWith("/"+name));
  if (matches.length === 1) return matches[0];
  throw Error(matches.length ? "Several project files match " + name + ". Use its project-relative path." : "No project file matches " + name + ".");
}

export function editorTarget(state, action, firstLine = 1, question = "") {
  const {doc, selection} = state;
  const selected = selection.main;
  const named = requestedLines(question);
  const whole = !named && selected.empty && (action === "edit" || !doc.length);
  let from = whole ? 0 : selected.from, to = whole ? doc.length : selected.to;
  if (named) {
    if (named.start < firstLine || named.end < named.start || named.end >= firstLine + doc.lines)
      throw Error("The requested line range is outside the open editor (" + firstLine + "–" + (firstLine + doc.lines - 1) + ").");
    from = doc.line(named.start - firstLine + 1).from;
    to = doc.line(named.end - firstLine + 1).to;
    if (named.edge === "before") to = from;
    if (named.edge === "after") from = to;
  }
  const line = doc.lineAt(from);
  return {from, to, text:doc.sliceString(from,to), named, location:{
    kind:whole ? "file" : from === to ? "cursor" : "selection",
    line:firstLine + line.number - 1, column:from - line.from + 1,
    before:doc.sliceString(Math.max(0,from-500),from),
    after:doc.sliceString(to,Math.min(doc.length,to+500))
  }};
}

const declaration = /^(?:\/[-]|--|@\[|(?:theorem|lemma|example|def|abbrev|inductive|structure|class|instance|import|open|namespace|private|noncomputable)\b)/;
export function writeSnippet(target, code) {
  if (new TextEncoder().encode(code).length > 65536) throw Error("The generated code exceeds the 64 KiB edit limit.");
  const {kind, before, after} = target.location;
  if (target.named?.edge === "before") code = code.replace(/\n$/, "") + "\n";
  else if (target.named?.edge === "after") code = "\n" + code.replace(/^\n/, "");
  else if (kind === "cursor" && declaration.test(code)) {
    // Keep an adjacent declaration or import on its own line at a line boundary.
    const left = before.split("\n").at(-1), right = after.split("\n")[0];
    if (left.trim() && !right.trim()) code = "\n\n" + code;
    if (!left.trim() && right.trim()) code += "\n\n";
  }
  return [{old:target.text, new:code}];
}

export function editPlan(target, edits) {
  if (!Array.isArray(edits) || !edits.length || edits.length > 32) throw Error("The assistant returned an incomplete edit.");
  const changes = edits.map(({ old, new: replacement }) => {
    if (typeof old !== "string" || typeof replacement !== "string" || (!old && target))
      throw Error("The response did not identify an exact piece of the draft.");
    const from = target.indexOf(old);
    if (from < 0 || (old && target.indexOf(old, from + 1) !== -1))
      throw Error("The edit does not identify a unique match. Select a smaller passage and ask again.");
    return {from, to: from + old.length, insert: replacement.replace(/\r\n?/g, "\n")};
  }).sort((a,b) => a.from-b.from);
  for (let i=1; i<changes.length; i++) {
    if (changes[i].from < changes[i-1].to || changes[i].from === changes[i-1].from)
      throw Error("The proposed edits overlap. Ask for one change at a time.");
  }
  return changes.filter(c => target.slice(c.from,c.to) !== c.insert);
}

export function unfinishedEdit(edits) {
  for(const edit of edits) {
    const text=edit.new;let i=0,depth=0,quoted=false;
    while(i<text.length) {
      if(depth){if(text.startsWith("/-",i)){depth++;i+=2;}else if(text.startsWith("-/",i)){depth--;i+=2;}else i++;continue;}
      if(quoted){if(text[i]==="\\")i+=2;else{if(text[i]==='"')quoted=false;i++;}continue;}
      if(text.startsWith("--",i)){const end=text.indexOf("\n",i);i=end<0?text.length:end+1;continue;}
      if(text.startsWith("/-",i)){depth++;i+=2;continue;}
      if(text[i]==='"'){quoted=true;i++;continue;}
      const part=text.slice(i).match(/^[\p{L}\p{M}\p{N}_'!?]+/u);
      if(part){if(["sorry","admit","sorryAx"].includes(part[0]))return true;i+=part[0].length;}else i++;
    }
  }
  return false;
}
export function requestsScaffold(question) {
  if(/\b(?:no|without|avoid|remove|replace|fill|eliminate|finish|complete)\b/i.test(question))return false;
  return /\b(?:scaffold|skeleton|placeholder|statement only|just (?:give |write )?the statement|with (?:a )?sorry)\b/i.test(question);
}
