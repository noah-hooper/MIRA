// The scroll surface represents the whole reading order. Only visible rows own DOM nodes.
const rowHeight = 46;
const overscan = 3;

export function mountFilePicker({el, request, current, visit, fail}) {
  const toggle = el("atlas-file-toggle"), panel = el("atlas-file-picker");
  const search = el("atlas-file-query"), only = el("atlas-starred-only");
  const list = el("atlas-file-list"), rows = el("atlas-file-rows"), count = el("atlas-file-count");
  let order = [], indices = new Map(), matches = [], stars = new Set(), pending = new Set();
  let loaded = false, generation = 0, filtered = false, timer = 0, frame = 0, activeIndex = 0;
  let lastStart = -1, lastEnd = -1;

  function locate() {
    const anchor = toggle.getBoundingClientRect(), edge = 8;
    const width = Math.min(478, innerWidth - 2 * edge);
    panel.style.width = width + "px";
    panel.style.left = Math.max(edge, Math.min(anchor.left, innerWidth - width - edge)) + "px";
    const below = innerHeight - anchor.bottom - edge;
    const above = anchor.top - edge;
    const top = below < 220 && above > below;
    panel.style.maxHeight = Math.min(400, Math.max(125, top ? above : below)) + "px";
    panel.style.top = top ? "auto" : (anchor.bottom + 4) + "px";
    panel.style.bottom = top ? (innerHeight - anchor.top + 4) + "px" : "auto";
  }
  function draw(force = false) {
    if (panel.hidden) return;
    const start = Math.max(0, Math.floor(list.scrollTop / rowHeight) - overscan);
    const end = Math.min(matches.length, Math.ceil((list.scrollTop + list.clientHeight) / rowHeight) + overscan);
    if (!force && start === lastStart && end === lastEnd) return;
    lastStart = start; lastEnd = end;
    const focus = rows.contains(document.activeElement) ? document.activeElement : null;
    const fragment = document.createDocumentFragment();
    for (let i = start; i < end; i++) {
      const name = matches[i], split = name.lastIndexOf(".");
      const row = document.createElement("div");
      row.className = "file-picker-row";
      row.style.top = (i * rowHeight) + "px";
      const filename = name.slice(split + 1) + ".lean";
      const open = document.createElement("button");
      open.type = "button"; open.dataset.index = i; open.dataset.action = "open";
      open.title = name; open.tabIndex = activeIndex === i ? 0 : -1;
      if (current() === name) open.setAttribute("aria-current", "location");
      const title = document.createElement("strong"), path = document.createElement("span");
      title.textContent = filename;
      path.textContent = (indices.get(name) + 1).toLocaleString() + " · " + (split < 0 ? "Project root" : name.slice(0, split).replaceAll(".", "/"));
      open.append(title, path);
      const star = document.createElement("button");
      star.type = "button"; star.className = "file-star"; star.dataset.index = i; star.dataset.action = "star";
      star.tabIndex = activeIndex === i ? 0 : -1;
      star.setAttribute("aria-pressed", String(stars.has(name)));
      star.textContent = stars.has(name) ? "★" : "☆";
      star.title = (stars.has(name) ? "Unstar " : "Star ") + filename;
      star.setAttribute("aria-label", star.title);
      star.disabled = !loaded;
      if (pending.has(name)) star.setAttribute("aria-busy","true");
      row.append(open, star); fragment.append(row);
    }
    rows.replaceChildren(fragment);
    if (focus) {
      const replacement = rows.querySelector('[data-index="' + focus.dataset.index + '"][data-action="' + focus.dataset.action + '"]');
      (replacement || search).focus({preventScroll:true});
    }
  }
  function filter(center) {
    const path = search.value.trim().toLowerCase().replaceAll("\\", ".").replaceAll("/", ".");
    const exactFile = path.endsWith(".lean");
    const needle = exactFile ? path.slice(0,-5) : path;
    const candidates = filtered ? Array.from(stars).filter(n => indices.has(n)).sort((a,b) => indices.get(a) - indices.get(b)) : order;
    matches = needle ? candidates.filter(n => {
      const name = n.toLowerCase();
      return exactFile ? name === needle || name.endsWith("."+needle) : name.includes(needle);
    }) : candidates;
    const index = center ? (matches === order ? indices.get(current()) : matches.indexOf(current())) : 0;
    activeIndex = Math.max(0, index ?? 0);
    rows.style.height = (matches.length * rowHeight) + "px";
    list.scrollTop = center ? Math.max(0, activeIndex * rowHeight - (list.clientHeight - rowHeight) / 2) : 0;
    count.textContent = matches.length ? matches.length.toLocaleString() + (filtered ? " starred" : "") + (matches.length === 1 ? " file" : " files") : filtered && !needle ? "No starred files in this project." : "No matching files.";
    draw(true);
  }
  function close(focus = false) {
    if (panel.hidden) return;
    panel.hidden = true; toggle.setAttribute("aria-expanded","false");
    clearTimeout(timer); cancelAnimationFrame(frame);
    rows.replaceChildren(); matches = [];
    if (focus) toggle.focus();
  }
  function open() {
    if (!order.length || toggle.disabled) return;
    const ticket = ++generation;
    loaded = false;
    filtered = false; only.setAttribute("aria-pressed","false"); search.value = "";
    panel.hidden = false; toggle.setAttribute("aria-expanded","true"); locate(); filter(true);
    search.focus({preventScroll:true});
    request("stars").then(saved => {
      if (generation !== ticket || panel.hidden) return;
      for (const name of pending) if (stars.has(name) && !saved.includes(name)) saved.push(name);
      loaded = true; stars = new Set(saved); if (filtered) filter(false); else draw(true);
    }).catch(error => { if (ticket === generation && !panel.hidden) fail(error); });
  }
  async function chooseStar(name) {
    if (pending.has(name)) return;
    const project = order, on = !stars.has(name);
    pending.add(name);
    try {
      await request("set-star",{module:name,starred:on});
      if (order !== project) return;
      if (on) stars.add(name); else stars.delete(name);
      if (filtered) filter(false); else draw(true);
    } catch (error) { if (order === project) fail(error); }
    finally { if (order === project) {pending.delete(name); draw(true);} }
  }
  function focusRow(index, action) {
    if (!matches.length) return;
    activeIndex = Math.min(matches.length-1, Math.max(0,index));
    const top = activeIndex * rowHeight;
    if (top < list.scrollTop) list.scrollTop = top;
    else if (top + rowHeight > list.scrollTop + list.clientHeight) list.scrollTop = top + rowHeight - list.clientHeight;
    draw(true);
    rows.querySelector('[data-index="' + activeIndex + '"][data-action="' + action + '"]')?.focus({preventScroll:true});
  }
  toggle.onclick = () => panel.hidden ? open() : close(true);
  search.oninput = () => { clearTimeout(timer); timer = setTimeout(() => filter(false), 75); };
  only.onclick = () => { filtered = !filtered; only.setAttribute("aria-pressed",String(filtered)); clearTimeout(timer); filter(true); };
  rows.onclick = e => {
    const b = e.target.closest("button"); if (!b) return;
    const name = matches[Number(b.dataset.index)]; if (!name) return;
    if (b.dataset.action === "star") { chooseStar(name); return; }
    close(true); visit(name);
  };
  list.onscroll = () => { cancelAnimationFrame(frame); frame = requestAnimationFrame(() => draw()); };
  panel.onkeydown = e => {
    if (e.key === "Escape") { e.stopPropagation(); e.preventDefault(); close(true); return; }
    if (e.key === "Enter" && e.target === search && matches.length) {
      e.preventDefault(); clearTimeout(timer); filter(false);
      if (matches.length) {const name = matches[0];close(true);visit(name);} return;
    }
    const fromSearch = e.target === search;
    if (fromSearch && !["ArrowDown","ArrowUp"].includes(e.key)) return;
    const i = Number(e.target.dataset.index ?? activeIndex);
    const dest = {ArrowDown:fromSearch ? activeIndex : i+1, ArrowUp:fromSearch ? activeIndex : i-1,Home:0,End:matches.length-1}[e.key];
    if (dest !== undefined) { e.preventDefault(); focusRow(dest,e.target.dataset.action || "open"); }
  };
  document.addEventListener("pointerdown",e=>{if(!panel.hidden && !panel.contains(e.target) && !toggle.contains(e.target)) close();},true);
  document.addEventListener("focusin",e=>{if(!panel.hidden && !panel.contains(e.target) && !toggle.contains(e.target)) close();});
  window.addEventListener("resize",()=>{if(!panel.hidden){locate();draw(true);}});
  return {close, setOrder(names, index){close();generation++;order=names;indices=index;stars=new Set();pending=new Set();}};
}
