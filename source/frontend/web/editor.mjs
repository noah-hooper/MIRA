import { EditorState, Transaction, StateEffect, StateField } from "@codemirror/state";
import {
  EditorView,
  Decoration,
  ViewPlugin,
  WidgetType,
  drawSelection,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
} from "@codemirror/view";
import {
  defaultKeymap,
  history,
  historyField,
  historyKeymap,
  isolateHistory,
  undo,
  redo,
  undoDepth,
  redoDepth,
  indentWithTab,
} from "@codemirror/commands";
import {
  HighlightStyle,
  StreamLanguage,
  syntaxHighlighting,
  indentUnit,
} from "@codemirror/language";
import { tags } from "@lezer/highlight";
import { languageExtensions } from "./lean-editor.mjs";
import { changedLines, compactEdit } from "./changes.mjs";

const commands = new Set(
  "suffices rw rwa linarith refine by_cases simp only positivity convert field_simp ring nth_rw exact apply rfl intro intros induction cases constructor trivial simpa nlinarith have obtain aesop omega decide norm_num calc simp_all ext funext contradiction assumption rcases rintro specialize subst generalize ring_nf norm_cast norm_num change congr norm_num push_neg dsimp exact_mod_cast by_contra use split classical unfold".split(
    " ",
  ),
);
const keywords = new Set(
  "theorem example lemma fun by def at let in with import namespace end section variable instance where show from open scoped private protected public noncomputable section variable variables universe universes class structure inductive deriving axiom constant partial opaque if then else match do forall exists Type Prop Sort return export attribute notation macro syntax elab set_option mutual nonrec include omit as alias let rec".split(
    " ",
  ),
);
const lean = StreamLanguage.define({
  startState() {
    return { comment: 0 };
  },
  token(s, st) {
    if (st.comment || s.match("/-")) {
      if (!st.comment) st.comment = 1;
      while (!s.eol() && st.comment) {
        if (s.match("-/")) st.comment--;
        else if (s.match("/-")) st.comment++;
        else s.next();
      }
      return "comment";
    }
    if (s.eatSpace()) return null;
    if (s.match("--")) {
      s.skipToEnd();
      return "comment";
    }
    if (s.match(/"(?:[^"\\]|\\.)*"?/)) return "string";
    if (s.match(/^\d+(?:\.\d+)?/)) return "number";
    if (s.match(/^[\p{L}_][\p{L}\p{N}\p{M}_'!?]*/u)) {
      const word = s.current();
      return commands.has(word)
        ? "operatorKeyword"
        : keywords.has(word)
          ? "keyword"
          : null;
    }
    s.next();
    return null;
  },
});
const colors = HighlightStyle.define([
  { tag: tags.keyword, color: "var(--kw)" },
  { tag: tags.operatorKeyword, color: "var(--op)" },
  { tag: tags.number, color: "var(--num)" },
  { tag: tags.string, color: "var(--str)" },
  { tag: tags.comment, color: "var(--comment)", fontStyle: "italic" },
]);

const replaceNoteMarks=StateEffect.define();
class ProofNoteMark extends WidgetType {
  constructor(note){super();this.note=note;}
  eq(other){return this.note.id===other.note.id && this.note.label===other.note.label;}
  toDOM(){const b=document.createElement("button");b.type="button";b.className="cm-proof-note";
    b.textContent=this.note.label;b.title="Open notebook entry";b.onclick=this.note.open;return b;}
}
const noteMarks=StateField.define({
  create:()=>Decoration.none,
  update(value,tr){
    for(const effect of tr.effects)if(effect.is(replaceNoteMarks)){
      return Decoration.set(effect.value.filter(n=>n.line>0&&n.line<=tr.state.doc.lines).map(n=>
        Decoration.widget({widget:new ProofNoteMark(n),side:1}).range(tr.state.doc.line(n.line).to)),true);
    }
    return value.map(tr.changes);
  },
  provide:field=>EditorView.decorations.from(field),
});

export function createProofEditor({
  parent,
  original,
  draft,
  saved,
  firstLine,
  initialPosition,
  onUpdate,
  tools,
}) {
  const cache = new WeakMap();
  function differences(doc) {
    if (!cache.has(doc)) cache.set(doc, changedLines(original, doc.toString()));
    return cache.get(doc);
  }
  function markers(view) {
    const { doc } = view.state,
      result = [];
    const hunks = differences(doc);
    for (const { from, to } of view.visibleRanges) {
      const lo = doc.lineAt(from).number - 1,
        hi = doc.lineAt(to).number - 1;
      for (const h of hunks) {
        const final = h.newAt + h.added.length;
        if (h.added.length) {
          for (
            let i = Math.max(h.newAt, lo);
            i <= Math.min(final - 1, hi);
            i++
          ) {
            result.push(
              Decoration.line({ class: "cm-edited" }).range(
                doc.line(i + 1).from,
              ),
            );
          }
        } else {
          const i = Math.min(h.newAt, doc.lines - 1);
          if (i >= lo && i <= hi)
            result.push(
              Decoration.line({ class: "cm-deletion" }).range(
                doc.line(i + 1).from,
              ),
            );
        }
      }
    }
    const sel = view.state.selection.main;
    if (!sel.empty) {
      // A real mark stays visible when the chat composer takes keyboard focus.
      for (const {from, to} of view.visibleRanges) {
        const lo = Math.max(from, sel.from), hi = Math.min(to, sel.to);
        if (hi > lo) result.push(Decoration.mark({class:"cm-passage"}).range(lo, hi));
      }
    }
    return Decoration.set(result, true);
  }
  const markChanges = ViewPlugin.fromClass(
    class {
      constructor(view) {
        this.decorations = markers(view);
      }
      update(update) {
        if (update.docChanged || update.selectionSet || update.viewportChanged)
          this.decorations = markers(update.view);
      }
    },
    { decorations: (p) => p.decorations },
  );
  const extensions = [
    history(),
    ...languageExtensions(tools),
    lineNumbers({
      formatNumber: (n) => String(n + firstLine - 1),
      domEventHandlers: {
        mousedown(view, line) {
          const l = view.state.doc.lineAt(line.from);
          view.dispatch({ selection: { anchor: l.from, head: l.to } });
          view.focus();
          return true;
        },
      },
    }),
    highlightActiveLineGutter(),
    highlightActiveLine(),
    drawSelection(),
    indentUnit.of("  "),
    EditorState.tabSize.of(2),
    keymap.of([...historyKeymap, ...defaultKeymap, indentWithTab]),
    lean,
    syntaxHighlighting(colors),
    EditorView.lineWrapping,
    markChanges,
    noteMarks,
    EditorView.contentAttributes.of({
      "aria-label": "Lean proof code",
      "aria-multiline": "true",
      spellcheck: "false",
      autocapitalize: "off",
      autocorrect: "off",
      "data-gramm": "false",
    }),
    EditorView.updateListener.of((u) => {
      if (u.docChanged || u.selectionSet) onUpdate(u);
    }),
  ];
  let state;
  if (saved?.doc === draft && saved.history) {
    try {
      state = EditorState.fromJSON(
        saved,
        { extensions },
        { history: historyField },
      );
    } catch {
      /* older history */
    }
  }
  if (!state) {
    state = EditorState.create({ doc: original, extensions });
    if (draft !== original)
      state = state.update({
        changes: compactEdit(original, draft),
        annotations: isolateHistory.of("full"),
      }).state;
    const pos = Math.min(initialPosition ?? 0, state.doc.length);
    state = state.update({
      selection: { anchor: pos },
      annotations: Transaction.addToHistory.of(false),
    }).state;
  }
  const view = new EditorView({ parent, state });
  return {
    view,
    setNotes:rows=>view.dispatch({effects:replaceNoteMarks.of(rows)}),
    hunks: () => differences(view.state.doc),
    serialize: () => view.state.toJSON({ history: historyField }),
    undo: () => undo(view),
    redo: () => redo(view),
    canUndo: () => undoDepth(view.state) > 0,
    canRedo: () => redoDepth(view.state) > 0,
    applyEdits(changes, event="input.chat") {
      if (!changes.length) return;
      const first = changes[0];
      view.dispatch({
        changes,
        selection: { anchor:first.from, head:first.from + first.insert.length },
        annotations: [isolateHistory.of("full"), Transaction.userEvent.of(event)],
        scrollIntoView:true,
      });
    },
    replace(text) {
      const old = view.state.doc.toString();
      if (old !== text) {
        const change = compactEdit(old, text);
        view.dispatch({
          changes: change,
          selection: { anchor: change.from },
          annotations: isolateHistory.of("full"),
          scrollIntoView: true,
        });
      }
    },
  };
}

export function createReaderEditor(parent,text,line,inspect) {
  function selection(view){
    const doc=view.state.doc, head=view.state.selection.main.head, row=doc.lineAt(head), col=head-row.from;
    const re=/[\p{L}\p{N}\p{M}_'!?]+(?:\.[\p{L}\p{N}\p{M}_'!?]+)*/gu;
    let word="";for(const token of row.text.matchAll(re)){
      if(token.index<=col&&col<=token.index+token[0].length){word=token[0];break;}
    }
    inspect(row.number,word);
  }
  const state=EditorState.create({doc:text,extensions:[EditorState.readOnly.of(true),lineNumbers(),highlightActiveLine(),lean,syntaxHighlighting(colors),EditorView.lineWrapping,EditorView.contentAttributes.of({"aria-label":"Read-only Lean source"}),EditorView.updateListener.of(u=>{if(u.selectionSet)selection(u.view);})]});
  const view=new EditorView({parent,state});
  const at=state.doc.line(Math.max(1,Math.min(line||1,state.doc.lines))).from;
  view.dispatch({selection:{anchor:at},effects:EditorView.scrollIntoView(at,{y:"center"})});
  selection(view);
  return view;
}
