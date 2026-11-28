import {fileFind} from "./find.mjs";
import {nativeExtensions} from "./lean-actions.mjs";
import {theoremInsertion} from "./theorem-import.mjs";
import {isolateHistory} from "@codemirror/commands";
import { argumentHelp } from "./typing.mjs";
import { Prec, Compartment } from "@codemirror/state";
import { EditorView, ViewPlugin, keymap } from "@codemirror/view";
import {
  autocompletion,
  completionKeymap,
  acceptCompletion,
  closeCompletion,
  startCompletion,
  closeBrackets,
  closeBracketsKeymap,
} from "@codemirror/autocomplete";
import { setDiagnostics, lintGutter } from "@codemirror/lint";
import { searchKeymap, highlightSelectionMatches } from "@codemirror/search";
import {
  bracketMatching,
  indentService,
  getIndentUnit,
} from "@codemirror/language";
import abbreviations from "./lean-abbreviations.json";

const unicodeEntries = Object.entries(abbreviations);
const prefixPattern = /\\[^\s\\]*$/u;
function replaceSymbol(view, from, to, value, space = false) {
  const marker = value.indexOf("$CURSOR");
  const text = value.replace("$CURSOR", "") + (space ? " " : "");
  view.dispatch({
    changes: { from, to, insert: text },
    selection: { anchor: from + (marker < 0 ? text.length : marker) },
    userEvent: "input.complete",
  });
  closeCompletion(view);
}
function commitSymbol(view, space) {
  const range = view.state.selection.main;
  if (!range.empty) return false;
  const { from } = view.state.doc.lineAt(range.head);
  const token = view.state.doc
    .sliceString(from, range.head)
    .match(prefixPattern)?.[0];
  if (!token || !Object.hasOwn(abbreviations, token.slice(1))) return false;
  replaceSymbol(
    view,
    range.head - token.length,
    range.head,
    abbreviations[token.slice(1)],
    space,
  );
  return true;
}
function symbols(ctx) {
  const m = ctx.matchBefore(prefixPattern);
  if (!m || (m.text.length === 1 && !ctx.explicit)) return null;
  const prefix = m.text.slice(1);
  const options = unicodeEntries
    .filter(([k]) => k.startsWith(prefix))
    .slice(0, 90)
    .map(([k, v]) => ({
      label: "\\" + k,
      detail: v.replace("$CURSOR", "▏"),
      type: "constant",
      apply: (view, _, from, to) => replaceSymbol(view, from, to, v),
      boost: k === prefix ? 90 : 0,
    }));
  return { from: m.from, options };
}
export function offsetAt(doc, pos, prefixLines = 0) {
  const n = pos?.line - prefixLines + 1;
  if (!Number.isInteger(n) || n < 1 || n > doc.lines) return null;
  const line = doc.line(n);
  return line.from + Math.max(0, Math.min(line.length, pos.character || 0));
}
export function showDiagnostics(view, rows, prefixLines) {
  const doc = view.state.doc,
    out = [];
  for (const d of rows || []) {
    const from = offsetAt(doc, d.range.start, prefixLines),
      to = offsetAt(doc, d.range.end, prefixLines);
    if (from == null) continue;
    out.push({
      from,
      to: Math.max(from, to ?? doc.length),
      severity: ({1:"error",2:"warning",3:"info",4:"hint"})[d.severity] || "info",
      message: d.message,
    });
  }
  view.dispatch(setDiagnostics(view.state, out));
}
export function importUnderCursor(line, col) {
  const head = line.match(/^\s*(?:(?:public|meta|private|all)\s+)*import\s+/u);
  if (!head) return null;
  const args = line.slice(head[0].length).split("--")[0];
  const names = [
    ...args.matchAll(
      /[\p{L}_][\p{L}\p{M}\p{N}_']*(?:\.[\p{L}_][\p{L}\p{M}\p{N}_']*)*/gu,
    ),
  ].filter((m) => m[0] !== "all");
  const current = names.find(
    (m) =>
      col >= head[0].length + m.index &&
      col <= head[0].length + m.index + m[0].length,
  );
  return current?.[0] ?? (names.length === 1 ? names[0][0] : null);
}
export function languageExtensions(tools) {
  async function leanCompletion(ctx) {
    if(ctx.matchBefore(prefixPattern)) return null;
    if(!tools.enabled()){
      const prefix=ctx.matchBefore(/[\p{L}_][\p{L}\p{M}\p{N}_']*$/u);
      if(!prefix||(!ctx.explicit&&prefix.text.length<2))return null;
      const options="theorem lemma example def namespace variable induction cases constructor intro intros exact apply simp rw rfl obtain refine have fun match true false Nat List Prop".split(" ").filter(w=>w.startsWith(prefix.text)).map(label=>({label,type:"keyword"}));
      return {from:prefix.from,options};
    }
    const word = ctx.matchBefore(/[\p{L}\p{M}\p{N}_'!?]*$/u);
    if (
      !ctx.explicit &&
      (!word ||
        (word.from === ctx.pos &&
          ctx.state.sliceDoc(Math.max(0, ctx.pos - 1), ctx.pos) !== "."))
    )
      return null;
    const items = await tools.query("complete", ctx.pos);
    if (ctx.aborted || !Array.isArray(items)) return null;
    const initial = ctx.state.doc,
      prefixLines = tools.prefixLines();
    const from = word?.from ?? ctx.pos;
    const options = items.map((item) => {
      const edit = item.textEdit,
        range = edit?.range ?? edit?.replace;
      return {
        label: item.label,
        detail: item.detail,
        type: ({3:"function",5:"property",6:"variable",7:"class",9:"namespace",14:"keyword",21:"constant"})[item.kind]||"variable",
        info:item.data ? async()=>{
          const detail=await tools.query("resolve",ctx.pos,{item});const dom=document.createElement("div");
          dom.className="lean-completion-info";
          for(const [tag,value] of [["code",detail?.detail],["p",detail?.documentation]])if(value){const part=document.createElement(tag);part.textContent=value;dom.append(part);}
          if(!dom.childElementCount)dom.textContent=item.detail || item.label;
          return dom;
        }:undefined,
        boost: item.label.startsWith(word?.text || "")
          ? Math.max(1, 75 - item.label.length)
          : 0,
        apply(view, _, start, end) {
          const value =
            item.insertTextFormat === 2
              ? item.label
              : (edit?.newText ?? item.insertText ?? item.label);
          let lo = start,
            hi = end;
          if (range && view.state.doc === initial) {
            lo = offsetAt(initial, range.start, prefixLines) ?? lo;
            hi = offsetAt(initial, range.end, prefixLines) ?? hi;
          }
          view.dispatch({
            changes: { from: lo, to: Math.max(lo, hi), insert: value },
            selection: { anchor: lo + value.length },
            userEvent: "input.complete",
          });
        },
      };
    });
    return { from, options };
  }
  const indentation = indentService.of((ctx, pos) => {
    if (!pos) return 0;
    const prev = ctx.state.doc.lineAt(pos - 1),
      unit = getIndentUnit(ctx.state);
    const indent = ctx.lineIndent(prev.from);
    const preceding = prev.text
      .slice(0, Math.min(prev.length, pos - prev.from))
      .trimEnd();
    if (/(?:\b(?:by|where|do|then|else|with)|=>|:=|·)\s*$/.test(preceding))
      return indent + unit;
    return indent;
  });
  const completionConfig=new Compartment();
  async function catalogCompletion(ctx) {
    if(!tools.catalog || !tools.suggestions() || ctx.matchBefore(prefixPattern)) return null;
    const token=ctx.matchBefore(/[\p{L}_][\p{L}\p{N}\p{M}_'.!?]*$/u);
    if(!token || token.text.length < (ctx.explicit ? 3 : 4)) return null;
    const line=ctx.state.doc.lineAt(ctx.pos);
    const left=ctx.state.sliceDoc(line.from,ctx.pos);
    if(/^\s*(?:(?:public|private|meta|all)\s+)*import\s/.test(left)||left.includes("--")||left.includes("/-")||left.includes('"'))return null;
    const rows=await tools.catalog(token.text).catch(()=>[]);
    if(ctx.aborted||!rows.length)return null;
    return {from:token.from,options:rows.map(t=>({
      label:t.name,displayLabel:t.name,detail:"Import "+t.module,type:"constant",boost:-8,
      apply(view,_,from,to){
        const changes=theoremInsertion(view.state.doc.toString(),from,to,t);
        const spec=view.state.changes(changes);
        view.dispatch({changes:spec,selection:{anchor:spec.mapPos(to,1)},annotations:isolateHistory.of("full"),userEvent:"input.complete"});
      }
    }))};
  }
  const completion = () => autocompletion({override:[symbols,leanCompletion,catalogCompletion],defaultKeymap:false,activateOnTyping:tools.suggestions(),activateOnTypingDelay:180,maxRenderedOptions:25});
  const followSetting=ViewPlugin.fromClass(class{
    constructor(view){this.reset=()=>{closeCompletion(view);view.dispatch({effects:completionConfig.reconfigure(completion())});};window.addEventListener("mira-typing",this.reset);}
    destroy(){window.removeEventListener("mira-typing",this.reset);}
  });
  return [
    fileFind,...nativeExtensions(tools),...argumentHelp(tools),followSetting,completionConfig.of(completion()),indentation,
    bracketMatching(),
    closeBrackets(),
    highlightSelectionMatches(),
    lintGutter(),
    Prec.highest(
      keymap.of([
        {
          key: "Tab",
          run: (v) => commitSymbol(v, false) || acceptCompletion(v),
        },
        { key: "Space", run: (v) => commitSymbol(v, true) },
        {key:"Shift-F12", run:()=>{tools.uses();return true;}},
        { key: "Ctrl-Space", run: startCompletion },
        {
          key: "F12",
          run: (v) => {
            tools.follow(v.state.selection.main.head);
            return true;
          },
        },
        {
          key: "Mod-s",
          run: () => {
            tools.save();
            return true;
          },
        },
        ...completionKeymap,
        ...closeBracketsKeymap,
        ...searchKeymap,
      ]),
    ),
    EditorView.domEventHandlers({
      mousedown(event, view) {
        if (!(event.ctrlKey || event.metaKey) || event.button !== 0)
          return false;
        const pos = view.posAtCoords({ x: event.clientX, y: event.clientY });
        if (pos == null) return false;
        event.preventDefault();
        tools.follow(pos);
        return true;
      },
    }),
    persistentHover(tools),
  ];
}

function persistentHover(tools) {
  return ViewPlugin.fromClass(class {
    constructor(view) {
      this.view = view;
      this.ticket = 0;
      this.move = e => {
        if (!tools.enabled()) { this.close(); return; }
        const at = view.posAtCoords({x:e.clientX,y:e.clientY}, false);
        if (at == null) {this.leave(); return;}
        if (this.panel && at >= this.from && at < this.to) { clearTimeout(this.hide); return; }
        if (this.at === at && this.timer) return;
        this.leave();
        this.at = at;
        const ticket = ++this.ticket;
        this.timer = setTimeout(() => this.show(at,ticket),360);
      };
      this.leave = () => {
        ++this.ticket; clearTimeout(this.timer); this.timer = null; clearTimeout(this.hide);
        if (this.panel) this.hide = setTimeout(() => {
          if (!this.panel?.contains(document.activeElement)) { this.panel?.remove(); this.panel=null; }
        },450);
      };
      this.escape = e => { if (e.key === "Escape" && this.panel) { e.preventDefault(); this.close(); } };
      view.contentDOM.addEventListener("pointermove",this.move);
      view.contentDOM.addEventListener("pointerleave",this.leave);
      view.dom.addEventListener("keydown",this.escape);
    }
    async show(pos,ticket) {
      const view = this.view, doc = view.state.doc;
      let at = Math.min(pos,doc.length-1);
      if (at < 0 || !doc.sliceString(at,at+1).trim()) return;
      if (/[\uDC00-\uDFFF]/.test(doc.sliceString(at,at+1))) at--;
      let result;
      try { result = await tools.query("hover",at); } catch { return; }
      if (this.ticket !== ticket || doc !== view.state.doc || !(result?.signature || result?.documentation)) return;
      const anchor = view.coordsAtPos(at);
      if (!anchor) return;
      clearTimeout(this.hide); this.panel?.remove();
      this.from = offsetAt(doc,result.range?.start,tools.prefixLines()) ?? at;
      this.to = offsetAt(doc,result.range?.end,tools.prefixLines()) ?? at+1;
      const panel = this.panel = hoverCard(result,tools.rich,view,() => this.close());
      panel.classList.add("popup-hover"); panel.tabIndex = -1;
      document.body.append(panel);
      panel.style.left = Math.max(8,Math.min(innerWidth-panel.offsetWidth-8,anchor.left))+"px";
      const above = anchor.top >= panel.offsetHeight+10;
      if (above) panel.style.bottom = (innerHeight-anchor.top+3)+"px";
      else panel.style.top = Math.min(innerHeight-80,anchor.bottom+3)+"px";
      panel.onpointerenter = () => { ++this.ticket; clearTimeout(this.timer); clearTimeout(this.hide); };
      panel.onpointerleave = this.leave;
      panel.onfocusin = () => clearTimeout(this.hide);
      panel.onfocusout = () => { if (!panel.matches(":hover")) this.leave(); };
    }
    close() { ++this.ticket; clearTimeout(this.timer); clearTimeout(this.hide); this.timer=null; this.at=null; this.panel?.remove(); this.panel=null; }
    update(update) { if (update.docChanged || update.viewportChanged) this.close(); }
    destroy() {
      this.close();
      this.view.contentDOM.removeEventListener("pointermove",this.move);
      this.view.contentDOM.removeEventListener("pointerleave",this.leave);
      this.view.dom.removeEventListener("keydown",this.escape);
    }
  });
}

function hoverCard(result, rich, view, dismissHover) {
  const dom = document.createElement("section");
  dom.className = "lean-hover";
  const add = (parent, tag, text) => {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    parent.append(node);
    return node;
  };
  function disclosure(label) {
    const details = add(dom,"details");
    add(details,"summary",label);

    return details;
  }
  function paragraphs(parent, text) {
    for (const block of text.split(/(```[^\n]*\n[\s\S]*?(?:```|$))/g)) {
      if (block.startsWith("```")) {
        add(parent,"pre",block.replace(/^```[^\n]*\n/,"").replace(/\n?```$/,""));
      } else {
        for (const para of block.trim().split(/\n\s*\n/)) {
          if (para && !/^(?:\*\*\*|---|___)$/.test(para)) rich(add(parent,"p"),para);
        }
      }
    }
  }
  add(dom,"h3",result.label || "Lean");
  const pin = add(dom,"button","Pin documentation");
  pin.type = "button"; pin.className = "hover-pin";
  pin.onclick = () => {
    document.getElementById("pinned-lean-doc")?.remove();
    const panel = document.createElement("aside");
    panel.id = "pinned-lean-doc"; panel.className = "lean-hover pinned-doc";
    panel.setAttribute("aria-label","Pinned Lean documentation");
    for (const child of dom.children) if (child !== pin) panel.append(child.cloneNode(true));
    const close = document.createElement("button");
    close.textContent = "Close"; close.type = "button"; close.className = "hover-pin";
    const dismiss = () => { panel.remove(); if (view.dom.isConnected) view.focus(); };
    close.onclick = dismiss;
    panel.onkeydown = e => { if (e.key === "Escape") {e.stopPropagation(); dismiss();} };
    panel.insertBefore(close,panel.children[1] || null); document.body.append(panel);
    dismissHover(); close.focus();
  };
  const docs = result.documentation || "", sig = result.signature || "";
  if (docs) {
    const first = docs.split(/\n\s*\n/)[0].replace(/\s+/g," ").trim();
    const codeFirst = first.startsWith("```");
    let preview = first;
    if (preview.length > 245) preview = preview.slice(0,235).replace(/\s+\S*$/,"") + "…";
    if (!codeFirst) rich(add(dom,"p"),preview);
    const remainder = docs.slice(docs.split(/\n\s*\n/)[0].length).trim();
    if (codeFirst || first !== preview || remainder) paragraphs(disclosure("Show more documentation"),codeFirst || first !== preview ? docs : remainder);
  }
  if (sig) {
    if (!docs && !sig.includes("\n") && sig.length <= 95) add(dom,"pre",sig);
    else {
      if (!docs && result.resultType) {
        const summary = result.resultType.replace(/\s+/g," ");
        add(dom,"pre",summary.length > 150 ? summary.slice(0,147)+"…" : summary);
      }
      add(disclosure("Lean signature"),"pre",sig);
    }
  }
  dom.addEventListener("keydown", e => {
    if (e.key === "Escape") {
      e.stopPropagation(); dismissHover(); view.focus();
    }
  });
  return dom;
}
