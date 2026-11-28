import { api } from "./desktop.mjs";

export function projectExplorer({ el, switchFile, suspend, tabClosed, notify, onReady, appearance }) {
  let info = null,
    doc = "",
    epoch = 0,
    poll,
    tabFiles = new Map(),
    roots = new Set(),
    action = "";
  const $ = el,
    buildPane = $("project-progress");
  function button(label, run) {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = label;
    b.onclick = run;
    return b;
  }
  function visible(on, remember = false) {
    $("project-pane").hidden = !on;
    $("workspace").classList.toggle("project-open", on);
    $("toggle-project").setAttribute("aria-expanded", String(on));
    if (remember) appearance.rememberFiles(on);
  }
  let active = "", closing = false;
  async function activate(key, pos) {
    if (!key || (key === active && !pos)) return true;
    return switchFile("tabs/open", { key }, pos);
  }
  async function closeTab(key) {
    if (closing || !tabFiles.has(key)) return;
    closing = true;
    try {
      if (key === active) {
        const keys = [...tabFiles.keys()];
        const index = keys.indexOf(key);
        const next = keys[index + 1] || keys[index - 1];
        if (next) {
          if (!await activate(next)) return;
        } else {
          if (!await suspend()) return;
          active = "";
          $("file-tree").querySelector("[aria-current]")?.removeAttribute("aria-current");
        }
      }
      tabFiles.delete(key);
      await api("tabs/closed", {key}).catch(e => notify(e.message));
      tabClosed();
      tabs();
    } finally {
      closing = false;
    }
  }
  function tabs() {
    const host = $("file-tabs");
    host.replaceChildren();
    host.hidden = tabFiles.size === 0;
    for (const [key, file] of tabFiles) {
      const current = key === active;
      const tab = document.createElement("div");
      tab.className = "file-tab" + (current ? " current" : "") + (file.dirty ? " dirty" : "");
      const select = button(file.name, () => activate(key));
      select.className = "tab-name";
      select.title = file.path || file.name;
      select.setAttribute("aria-current", String(current));
      const close = button("", () => closeTab(key));
      close.className = "tab-close";
      close.title = "Close " + file.name + (file.dirty ? " (draft kept)" : "");
      close.setAttribute("aria-label", "Close " + file.name);
      const x = document.createElement("span");
      x.textContent = "×";
      close.append(x);
      tab.onauxclick = (e) => { if (e.button === 1) { e.preventDefault(); closeTab(key); } };
      tab.append(select, close);
      host.append(tab);
    }
    host.querySelector(".current")?.scrollIntoView({block:"nearest", inline:"nearest"});
  }
  function setDirty(dirty) {
    const tab = tabFiles.get(active);
    if (!tab || tab.dirty === dirty) return;
    tab.dirty = dirty;
    tabs();
  }
  async function open(path, pos) {
    if (!path) return;
    if (active && info?.path === path && !pos) return true;
    const ok = await switchFile("folder/open", { path }, pos);
    if (ok && matchMedia("(max-width:900px)").matches) visible(false);
    return ok;
  }
  async function tree(host, rel, serial) {
    const rows = await api("folder/list", { doc, path: rel });
    if (serial !== epoch) return;
    host.replaceChildren();
    for (const row of rows) {
      if (row.dir) {
        const details = document.createElement("details"),
          summary = document.createElement("summary"),
          sub = document.createElement("div");
        summary.textContent = row.name;
        summary.dataset.projectPath=row.path;summary.dataset.projectDir="true";
        sub.className = "tree-branch";
        details.append(summary, sub);
        host.append(details);
        const expanded =
          roots.has(row.path) || info.path.startsWith(row.path + "/");
        if (expanded) {
          details.open = true;
          roots.add(row.path);
          await tree(sub, row.path, serial);
        }
        details.ontoggle = () => {
          if (serial !== epoch) return;
          if (details.open) {
            roots.add(row.path);
            if (!sub.childNodes.length)
              tree(sub, row.path, serial).catch((e) => notify(e.message));
          } else roots.delete(row.path);
        };
      } else {
        const b = button(row.name, () => open(row.path));
        b.className = "tree-file";
        b.title = row.path;b.dataset.projectPath=row.path;
        if (row.path === info.path) b.setAttribute("aria-current", "page");
        host.append(b);
      }
    }
  }
  function libraries() {
    $("library-list").replaceChildren();
    const libs = [
      { name: "Lean standard library", state: "Included with Lean" },
      ...(info?.libraries || []),
    ];
    for (const item of libs) {
      const li = document.createElement("li"),
        name = document.createElement("span"),
        state = document.createElement("small");
      name.textContent = item.name;
      state.textContent = item.state;
      li.append(name, state);
      if (item.revision) li.title = item.revision;
      $("library-list").append(li);
    }
    $("folder-version").textContent = info?.toolchain || "Project default Lean";
    $("libraries").hidden = !info?.lake;
  }
  async function buildStatus(serial) {
    if (serial !== epoch || !info?.active) return;
    const b = await api("folder/build", { doc });
    if (serial !== epoch || !b) return;
    buildPane.hidden = false;
    $("build-phase").textContent = b.phase;
    $("build-log").textContent = b.log;
    $("cancel-build").hidden = b.done;
    $("prepare-project").disabled = $("show-add").disabled = !b.done;
    if (!b.done) {
      poll = setTimeout(
        () => buildStatus(serial).catch((e) => notify(e.message)),
        550,
      );
      return;
    }
    if (b.success && buildPane.dataset.seen !== doc && action === "running") {
      buildPane.dataset.seen = doc;
      action = "";
      info = await api("folder/info", { doc });
      if (serial !== epoch) return;
      libraries();
      onReady();
    }
  }
  async function refresh(id, forceOpen = false, file = null) {
    const serial = ++epoch;
    clearTimeout(poll);
    const next = await api("folder/info", { doc: id });
    if (serial !== epoch) return;
    const same = info?.key && next.key === info.key;
    info = next;
    doc = id;
    if (!same) {
      if (forceOpen) tabFiles.clear();
      roots.clear();
    }
    if (file) {
      active = file.tabKey || "";
      if (active) tabFiles.set(active, { name: file.name, path: next.path, dirty: !!file.dirty });
    }
    tabs();
    $("folder-name").textContent = next.name || "Project";
    $("folder-note").textContent = next.active
      ? ""
      : "Open the folder containing the proof to browse its files.";
    $("folder-note").hidden = !!next.active;
    $("project-files").hidden = !next.active;
    buildPane.hidden = true;
    delete buildPane.dataset.seen;
    $("prepare-project").disabled = $("show-add").disabled = false;
    libraries();
    if (next.active) {
      await tree($("file-tree"), "", serial);
      if (serial !== epoch) return;
      if (forceOpen) visible(true, true);
      else if (!same) visible(appearance.filesOpen() && !matchMedia("(max-width:900px)").matches);
      await buildStatus(serial);
    } else {
      visible(false);
      $("file-tree").replaceChildren();
    }
  }
  function visibilityAfterBuild() {
    visible(true);
    $("libraries").open = true;
  }
  function dialog(kind) {
    action = kind;
    $("project-action-title").textContent =
      kind === "add" ? "Add library" : "Prepare project";
    $("library-fields").hidden = kind !== "add";
    $("project-action-detail").textContent =
      kind === "add"
        ? "This adds the package to your Lake configuration and builds the project. Continue if you trust this repository and its dependencies."
        : "Lake will download missing libraries and build the project on this computer. Continue if you trust its source and dependencies.";
    $("run-project").textContent =
      kind === "add" ? "Add and build" : "Trust and prepare";
    for (const id of ["pkg-name", "pkg-url", "pkg-rev"]) $(id).value = "";
    if(kind==="add" && info?.toolchain) $("project-action-detail").textContent += " Project toolchain: " + info.toolchain + ".";
    $("project-action").showModal();
  }
  $("run-project").closest("form").onsubmit = async (e) => {
    e.preventDefault();
    const kind = action;
    const serial = epoch;
    const data = {
      doc,
      trust: true,
      name: $("pkg-name").value.trim(),
      repository: $("pkg-url").value.trim(),
      revision: $("pkg-rev").value.trim(),
    };
    if (kind === "add" && (!data.name || !data.repository)) {
      $("project-action-detail").textContent =
        "Enter a package name and repository URL.";
      return;
    }
    $("run-project").disabled = true;
    try {
      await api("folder/" + (kind === "add" ? "add" : "prepare"), data);
      $("project-action").close();
      action = "running";
      delete buildPane.dataset.seen;
      await buildStatus(serial);
    } catch (e) {
      $("project-action-detail").textContent = e.message;
    } finally {
      $("run-project").disabled = false;
    }
  };
  $("dismiss-project").onclick = () => $("project-action").close();
  $("open-project").onclick = () => switchFile("folder/choose", {});
  $("toggle-project").onclick = () => visible($("project-pane").hidden, true);
  $("close-project").onclick = () => visible(false, true);
  $("prepare-project").onclick = () => dialog("prepare");
  $("show-add").onclick = () => dialog("add");
  $("cancel-build").onclick = () =>
    api("folder/cancel", { doc }).catch((e) => notify(e.message));
  $("pkg-url").addEventListener("change", () => {
    if ($("pkg-name").value.trim()) return;
    try { $("pkg-name").value = new URL($("pkg-url").value).pathname.split("/").filter(Boolean).pop().replace(/\.git$/, ""); } catch {}
  });
  return {
    refresh,
    open,
    async watchBuild(id) {
      await refresh(id, true);
      action = "running";
      delete buildPane.dataset.seen;
      visibilityAfterBuild();
      await buildStatus(epoch);
    },
    setDirty,
    addPackage(pkg) {
      visibilityAfterBuild();
      dialog("add");
      $("pkg-name").value=pkg.name;
      $("pkg-url").value=pkg.repository;
      $("pkg-rev").value=pkg.revision || "";
      if(pkg.toolchain && pkg.toolchain !== info?.toolchain) $("project-action-detail").textContent += " Catalog build: " + pkg.toolchain + ".";
    },
    forgetPath(path) {
      for(const [key,file] of tabFiles)if(file.path===path && key!==active)tabFiles.delete(key);
      tabs();
    },
    closeActive: () => closeTab(active),
    info: () => info,
    visible,
  };
}
