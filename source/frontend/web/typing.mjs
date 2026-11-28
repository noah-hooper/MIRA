import { StateField, StateEffect } from "@codemirror/state";
import { ViewPlugin, showTooltip, keymap, EditorView } from "@codemirror/view";

const setHint = StateEffect.define();
const hint = StateField.define({
  create: () => null,
  update(value, tr) {
    if (tr.docChanged || tr.selection) value = null;
    for (const effect of tr.effects)
      if (effect.is(setHint)) value = effect.value;
    return value;
  },
  provide: (f) => showTooltip.from(f),
});

function signatureNode(sig, active) {
  const dom = document.createElement("div");
  dom.className = "lean-arguments";
  const label = document.createElement("small");
  label.textContent = "Remaining arguments";
  dom.append(label);
  const code = document.createElement("code"),
    text = sig.label;
  let range;
  const param = sig.parameters?.[active ?? 0]?.label;
  if (Array.isArray(param)) range = param;
  else if (typeof param === "string" && text.includes(param)) {
    const i = text.indexOf(param);
    range = [i, i + param.length];
  } else {
    // Lean 4.36 sends the unapplied signature. The first explicit binder is next.
    let i = 0;
    while (i < text.length) {
      if (/\s/.test(text[i])) {
        i++;
        continue;
      }
      if (!"{[(".includes(text[i])) {
        const arrow = text.indexOf(" → ", i);
        if (arrow > i) range = [i, arrow];
        break;
      }
      const end = { "{": "}", "[": "]", "(": ")" }[text[i]];
      let j = i + 1,
        depth = 1;
      for (; j < text.length && depth; j++) {
        if (text[j] === text[i]) depth++;
        if (text[j] === end) depth--;
      }
      if (text[i] === "(") {
        range = [i, j];
        break;
      }
      i = j;
    }
  }
  if (range) {
    const [lo, hi] = range;
    code.append(text.slice(0, lo));
    const strong = document.createElement("strong");
    strong.textContent = text.slice(lo, hi);
    code.append(strong, text.slice(hi));
  } else code.textContent = text;
  dom.append(code);
  return { dom };
}

export function argumentHelp(tools) {
  const watcher = ViewPlugin.fromClass(
    class {
      constructor(view) {
        this.view = view;
        this.ticket = 0;
        this.setting = () => {
          this.stop();
          if (view.state.field(hint))
            view.dispatch({ effects: setHint.of(null) });
        };
        window.addEventListener("mira-typing", this.setting);
      }
      stop() {
        this.ticket++;
        clearTimeout(this.timer);
      }
      update(u) {
        if (u.docChanged || u.selectionSet || u.focusChanged) {
          this.stop();
          if (!u.view.hasFocus) {
            if (u.state.field(hint)) queueMicrotask(() => this.clear());
            return;
          }
          if ((u.docChanged || u.selectionSet) && tools.suggestions())
            this.schedule(false);
        }
      }
      clear() {
        this.stop();
        if (!this.view.destroyed && this.view.state.field(hint))
          this.view.dispatch({ effects: setHint.of(null) });
      }
      schedule(manual) {
        this.stop();
        const view = this.view,
          pos = view.state.selection.main.head,
          ticket = this.ticket,
          doc = view.state.doc;
        if (!tools.enabled() || !view.state.selection.main.empty) return;
        const line = doc.lineAt(pos).text.slice(0, pos - doc.lineAt(pos).from);
        if (!manual && (!/\S\s+$/u.test(line) || line.includes("--"))) return;
        this.timer = setTimeout(
          async () => {
            const response = await tools.query("signature", pos);
            if (
              ticket !== this.ticket ||
              view.destroyed ||
              view.state.doc !== doc ||
              !view.hasFocus
            )
              return;
            const sig = response?.signatures?.[response.activeSignature ?? 0];
            if (!sig?.label) return;
            view.dispatch({
              effects: setHint.of({
                pos,
                above: true,
                create: () =>
                  signatureNode(
                    sig,
                    sig.activeParameter ?? response.activeParameter,
                  ),
              }),
            });
          },
          manual ? 0 : 160,
        );
      }
      destroy() {
        this.stop();
        window.removeEventListener("mira-typing", this.setting);
      }
    },
  );
  return [
    hint,
    watcher,
    keymap.of([
      {
        key: "Ctrl-Shift-Space",
        run: (v) => {
          v.plugin(watcher).schedule(true);
          return true;
        },
      },
      {
        key: "Escape",
        run: (v) => {
          if (!v.state.field(hint)) return false;
          v.plugin(watcher).clear();
          return true;
        },
      },
    ]),
  ];
}
