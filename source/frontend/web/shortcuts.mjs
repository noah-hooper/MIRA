const commands = [
  ["library-open", "Library", "Mod+Shift+L"],
  ["open-reference", "Lean reference", "F1"],
  ["new-file", "New file", "Mod+N"],
  ["new-project", "New project", "Mod+Shift+N"],
  ["close-tab", "Close active tab", "Mod+W"],
  ["check", "Check in Lean", "Mod+Enter"],
  ["ask", "Ask about the editor", "Mod+Shift+Enter"],
];
const reserved = new Set(["Mod+A","Mod+C","Mod+V","Mod+X","Mod+Z","Mod+Y","Mod+S","Mod+F","Mod+H","Mod+Shift+Z","Mod+.","Alt+ArrowLeft","Alt+ArrowRight","F12","Shift+F12","F5","F11","Alt+F4","Mod+R","Mod+Shift+R"]);

export function keyChord(e, mac) {
  if (!e.key || e.isComposing || e.getModifierState?.("AltGraph") || /^(Control|Meta|Alt|Shift|Dead|Process|Unidentified)$/.test(e.key)) return "";
  if ((mac && e.ctrlKey) || (!mac && e.metaKey)) return "";
  const key = e.key.length === 1 ? e.key.toUpperCase() : e.key;
  const mods = [((mac && e.metaKey) || (!mac && e.ctrlKey)) && "Mod",e.altKey && "Alt",e.shiftKey && "Shift"].filter(Boolean);
  if (!(mods.includes("Mod") || mods.includes("Alt") || /^F(?:[1-9]|1[0-2])$/.test(key))) return "";
  return [...mods,key].join("+");
}

export function mountShortcuts(el, prefs, closeTab) {
  const mac = /Mac|iPhone|iPad/.test(navigator.platform);
  const name = chord => chord.replace("Mod",mac ? "⌘" : "Ctrl");
  let assigned = {...Object.fromEntries(commands.map(([id,,key])=>[id,key])), ...prefs.shortcuts()};
  let recording = null;
  const buttons = new Map(), status = el("shortcut-status");
  function paint() {
    for (const [id,label] of commands) {
      buttons.get(id).textContent = id === recording ? "Press keys…" : name(assigned[id]);
      if (id !== "close-tab") {
        el(id).title = label + " (" + name(assigned[id]) + ")";
        const hint = el(id).querySelector("kbd");
        if (hint) hint.textContent = name(assigned[id]);
      }
    }
  }
  for (const [id,label] of commands) {
    const row = document.createElement("div"), text = document.createElement("span"), button = document.createElement("button");
    row.className = "shortcut-row"; text.textContent = label; button.type = "button";
    button.setAttribute("aria-label","Change shortcut for " + label);
    button.onclick = () => { recording = id; status.textContent = "Press a modifier and a key, or a function key. Escape cancels."; paint(); };
    button.onblur = () => { if (recording === id) {recording = null; status.textContent = ""; paint();} };
    buttons.set(id,button); row.append(text,button); el("shortcut-list").append(row);
  }
  el("shortcut-reset").onclick = () => {
    assigned = Object.fromEntries(commands.map(([id,,key])=>[id,key]));
    recording = null; prefs.saveShortcuts({}); status.textContent = "Default shortcuts restored."; paint();
  };
  document.addEventListener("keydown", e => {
    if (e.isComposing || e.defaultPrevented) return;
    const key = keyChord(e, mac);
    if (recording) {
      e.preventDefault(); e.stopImmediatePropagation();
      if (e.key === "Escape") { recording = null; status.textContent = ""; paint(); return; }
      if (!key) return;
      if (reserved.has(key) || commands.some(([id]) => id !== recording && assigned[id] === key)) {
        status.textContent = "That shortcut is already in use. Choose another."; return;
      }
      assigned[recording] = key; prefs.saveShortcuts({...assigned}); recording = null; status.textContent = "Shortcut saved."; paint(); return;
    }
    if (!key || document.body.classList.contains("notebook-open") || document.querySelector("dialog[open]")) return;
    const match = commands.find(([id]) => assigned[id] === key);
    if (!match) return;
    const id = match[0], button = id === "close-tab" ? null : el(id);
    if (button?.disabled) return;
    e.preventDefault(); e.stopImmediatePropagation();
    if (!e.repeat) { if (button) button.click(); else closeTab(); }
  },true);
  paint();
}
