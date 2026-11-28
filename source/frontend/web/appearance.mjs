import { api } from "./desktop.mjs";

const paths = {
  history: "M3 5h18v14H3z M9 5v14 M5.5 9h1 M5.5 12h1",
  compose: "M4 6h9 M4 6v14h14v-8 M10 14l1-4L18 3l3 3-7 7z",
  search: "M15.5 15.5 21 21 M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0",
  newFile: "M5 3h9l4 4v4 M5 3v18h6 M13 3v5h5 M17 13v8 M13 17h8",
  newFolder: "M3 18V5h7l2 3h9v4 M17 13v8 M13 17h8",
  send: "M12 19V5 M6 11l6-6 6 6",
  stop: "M7 7h10v10H7z",
  file: "M5 2.5h8l4.5 4.5v14H5z M13 2.5V8h4.5",
  folder: "M2.5 6h7l2 2H21v11H2.5z M3 6V4.5h7l2 2",
  settings: "M4 6h16 M4 12h16 M4 18h16 M8 3.5v5 M16 9.5v5 M10 15.5v5",
  book: "M4 4h14a2 2 0 0 1 2 2v14H6a2 2 0 0 1-2-2z M4 17h16 M8 4v13 M12 8h4",
  dock: "M3 4h18v16H3z M15 4v16",
  up: "m6 15 6-6 6 6",
  down: "m6 9 6 6 6-6",
  save: "M4 3h13l3 3v15H4z M8 3v6h8V3 M8 21v-8h8v8",
  undo: "M9 5 4 10l5 5 M4.5 10H14a5 5 0 0 1 0 10",
  redo: "M15 5l5 5-5 5 M19.5 10H10a5 5 0 0 0 0 10",
  diff: "M4 3h16v18H4z M7 8h5 M7 15h7 M10.5 11.5v7",
  chat: "M3 4h18v13H9l-5 4v-4H3z",
  selection: "M7 4H4v4 M17 4h3v4 M20 16v4h-3 M4 16v4h3 M8 12h8",
};

export async function mountAppearance(el, onAssistant, notify) {
  for (const icon of document.querySelectorAll("[data-icon]")) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    const path = document.createElementNS(svg.namespaceURI, "path");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    path.setAttribute("d", paths[icon.dataset.icon]);
    svg.append(path);
    icon.append(svg);
  }
  const root = document.documentElement;
  const dialog = el("settings");
  const work = el("workspace");
  const dark = matchMedia("(prefers-color-scheme: dark)");
  let value = await api("settings?theme=" + (dark.matches ? "dark" : "light"));
  let queue = Promise.resolve();

  function persist() {
    const next = { ...value };
    queue = queue.then(() => api("settings/save", next))
      .catch((error) => notify("Settings could not be saved. " + error.message));
  }
  function paint() {
    root.dataset.palette = value.palette;
    el("suggestions").checked=value.suggestions!==false;
    root.style.setProperty("--code-size", value.fontSize + "px");
    el("palette").value = value.palette;
    el("font-size").value = value.fontSize;
    el("font-value").textContent = value.fontSize + " px";
    document.querySelector('meta[name="theme-color"]').content = getComputedStyle(root).getPropertyValue("--chrome").trim();
  }
  el("suggestions").onchange=()=>{value.suggestions=el("suggestions").checked;window.dispatchEvent(new Event("mira-typing"));persist();};
  const inVerso = () => work.classList.contains("verso-visible");
  const dockPosition = () => inVerso() ? (value.versoDock || "right") : value.dock;
  function dimensions() {
    const available = work.clientWidth;
    const showLeft = work.classList.contains("project-open") && available > 900;
    const showRight = dockPosition() === "right" && !work.classList.contains("side-closed") && available > 690;
    const room = Math.max(0, available - 275 - 5 * (Number(showLeft) + Number(showRight)));
    const left = Math.min(value.left, Math.max(144, room - (showRight ? 220 : 0)));
    const right = Math.min(inVerso() ? value.versoRight || Math.round(available * .47) : value.right, Math.max(220, room - (showLeft ? left : 0)));
    const maxBottom = Math.min(2400, Math.max(125, work.clientHeight - 150));
    const bottom = inVerso() ? value.versoBottom || Math.round(work.clientHeight * .53) : value.bottom;
    return { left, right, bottom: Math.min(maxBottom, Math.max(125, bottom)), maxBottom, room, showLeft, showRight };
  }
  function layout() {
    work.dataset.dock = dockPosition();
    const d = dimensions();
    work.style.setProperty("--left-width", d.left + "px");
    work.style.setProperty("--right-width", d.right + "px");
    work.style.setProperty("--bottom-height", d.bottom + "px");
    const below = dockPosition() === "bottom";
    el("resize-side").setAttribute("aria-orientation", below ? "horizontal" : "vertical");
    el("dock-position").value = dockPosition();
    const dockLabel = below ? "Dock to the right" : "Dock below the editor";
    el("dock-toggle").title = dockLabel;
    el("dock-toggle").setAttribute("aria-label", dockLabel);
    for (const [key, id, min, max] of [
      ["left","resize-project",144, d.room - (d.showRight ? d.right : 0)],
      below ? ["bottom","resize-side",125,d.maxBottom] : ["right","resize-side",220,d.room - (d.showLeft ? d.left : 0)],
    ]) {
      const handle = el(id);
      handle.setAttribute("aria-valuemin", min);
      handle.setAttribute("aria-valuemax", Math.min(key === "left" ? 1600 : 2400, Math.max(min,max)));
      handle.setAttribute("aria-valuenow", d[key]);
      handle.setAttribute("aria-valuetext", d[key] + " pixels");
    }
  }
  for (const id of ["resize-project","resize-side"]) {
    const handle = el(id), project = id === "resize-project", direction = project ? 1 : -1;
    const axis = () => project ? "left" : dockPosition();
    let drag = null;
    function resize(key, size) {
      const max = Number(handle.getAttribute("aria-valuemax"));
      const field = inVerso() && !project ? (key === "right" ? "versoRight" : "versoBottom") : key;
      value[field] = Math.round(Math.min(max, Math.max(Number(handle.getAttribute("aria-valuemin")), size)));
      layout();
    }
    handle.onpointerdown = (e) => {
      if (e.button !== 0) return;
      const key = axis(), coord = key === "bottom" ? "clientY" : "clientX";
      drag = { key, coord, origin:e[coord], size: dimensions()[key], pointer: e.pointerId };
      handle.setPointerCapture(e.pointerId);
      document.body.dataset.resize = key === "bottom" ? "row" : "col";
      handle.classList.add("dragging");
      e.preventDefault();
    };
    handle.onpointermove = (e) => {
      if (drag && drag.pointer === e.pointerId) resize(drag.key, drag.size + direction * (e[drag.coord] - drag.origin));
    };
    handle.onlostpointercapture = () => {
      if (!drag) return;
      drag = null;
      delete document.body.dataset.resize;
      handle.classList.remove("dragging");
      persist();
    };
    handle.onkeydown = (e) => {
      const key = axis(), backward = key === "bottom" ? "ArrowUp" : "ArrowLeft", forward = key === "bottom" ? "ArrowDown" : "ArrowRight";
      if (![backward,forward,"Home","End"].includes(e.key)) return;
      e.preventDefault();
      const size = e.key === "Home" ? 0 : e.key === "End" ? Infinity :
        dimensions()[key] + direction * (e.key === forward ? 16 : -16);
      resize(key, size);
      persist();
    };
  }
  let storageRequest=0;
  const dataSize=n=>n<1024?n+" B":n<1048576?(n/1024).toFixed(1)+" KiB":n<1073741824?(n/1048576).toFixed(1)+" MiB":(n/1073741824).toFixed(2)+" GiB";
  async function readingUsage(clear=false){
    const request=++storageRequest, output=el("reading-cache-size"), button=el("clear-reading-cache");
    button.disabled=true;output.textContent=clear?"Clearing cached files.":"Measuring cached files.";
    try{const result=await api("storage/reading",{action:clear?"clear":"usage"});
      if(request===storageRequest)output.textContent=dataSize(result.bytes)+" of "+dataSize(result.limit)+" used by recently read files and file lists.";
    }catch(e){if(request===storageRequest)output.textContent=e.message;}
    finally{if(request===storageRequest)button.disabled=false;}
  }
  el("clear-reading-cache").onclick=()=>readingUsage(true);
  el("measure-reading-projects").onclick=async e=>{
    const button=e.currentTarget, output=el("reading-project-size");button.disabled=true;output.textContent="Measuring downloaded projects.";
    try{const result=await api("storage/reading",{action:"projects"});
      output.textContent="Project source copies "+dataSize(result.sources)+" · Shared package sources "+dataSize(result.packages)+" · Lake dependencies and builds "+dataSize(result.builds);
    }catch(error){output.textContent=error.message;}finally{button.disabled=false;}
  };
  function page(which) {
    if(which==="storage")readingUsage();
    for (const b of dialog.querySelectorAll("[data-page]")) b.setAttribute("aria-pressed", String(b.dataset.page === which));
    for (const s of dialog.querySelectorAll("[data-view]")) s.hidden = s.dataset.view !== which;
    if (which === "assistant") onAssistant();
    if (which === "workspace") {
      const box = el("bundle-info");
      box.replaceChildren();
      api("storage/locations").then(locations => {
        box.replaceChildren(...locations.map(location => {
          const row = document.createElement("div");
          const label = document.createElement("strong");
          label.textContent = location.label;
          const path = document.createElement("code");
          path.textContent = location.path;
          const actions = document.createElement("div");
          actions.className = "actions";
          const copy = document.createElement("button");
          copy.textContent = "Copy path";
          copy.onclick = async () => {
            try { await navigator.clipboard.writeText(location.path); notify("Path copied."); }
            catch { notify("Select the path to copy it."); }
          };
          actions.append(copy);
          if (location.exists) {
            const open = document.createElement("button");
            open.textContent = "Open folder";
            open.onclick = () => api("storage/open", {id: location.id}).catch(e => notify(e.message));
            actions.append(open);
          }
          row.append(label, path, actions);
          return row;
        }));
      }).catch(e => notify(e.message));
    }
  }
  function open(which) {
    page(which);
    if (!dialog.open) dialog.showModal();
  }
  for (const b of dialog.querySelectorAll("[data-page]")) b.onclick = () => page(b.dataset.page);
  el("settings-open").onclick = () => open("appearance");
  el("package-locations").onclick = () => open("workspace");
  el("chat-preferences").onclick = () => open("assistant");
  el("settings-close").onclick = () => dialog.close();
  function dock(position) {
    if (inVerso()) value.versoDock = position;
    else value.dock = position;
    layout();
    persist();
  }
  el("dock-position").onchange = (e) => dock(e.target.value);
  el("dock-toggle").onclick = () => dock(dockPosition() === "bottom" ? "right" : "bottom");
  el("palette").onchange = (e) => { value.palette = e.target.value; paint(); persist(); };
  el("font-size").oninput = (e) => { value.fontSize = Number(e.target.value); paint(); };
  el("font-size").onchange = persist;
  el("reset-layout").onclick = () => { value.versoRight = value.versoBottom = 0; value.versoDock = "right"; value.left = 224; value.right = 360; value.bottom = 252; layout(); persist(); };
  const openMenu = el("open-menu");
  openMenu.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && openMenu.open) { openMenu.open = false; openMenu.querySelector("summary").focus(); }
  });
  openMenu.addEventListener("click", (e) => { if (e.target.closest("button")) openMenu.open = false; });
  document.addEventListener("pointerdown", (e) => { if (openMenu.open && !openMenu.contains(e.target)) openMenu.open = false; });
  el("chat-mode").value = value.provider;
  el("chat-mode").addEventListener("change", (e) => { value.provider = e.target.value; persist(); });
  new ResizeObserver(layout).observe(work);
  new MutationObserver(layout).observe(work,{attributes:true,attributeFilter:["class"]});
  paint();
  layout();
  return {
    showStarter: () => !value.libraryIntroduced,
    acknowledgeStarter() { value.libraryIntroduced = true; persist(); },
    shortcuts: () => value.shortcuts || {},
    saveShortcuts(keys) { value.shortcuts = keys; persist(); },
    filesOpen: () => value.filesOpen,
    rememberFiles(on) { if (value.filesOpen !== on) { value.filesOpen = on; persist(); } },
  };
}
