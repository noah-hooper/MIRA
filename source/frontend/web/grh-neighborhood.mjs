const pageSize = 4;
const svgNS = "http://www.w3.org/2000/svg";

function element(tag, cls, text) {
  const node = document.createElement(tag);
  if (cls) node.className = cls;
  if (text != null) node.textContent = text;
  return node;
}
function button(label, run, cls) {
  const node = element("button", cls, label);
  node.type = "button";
  node.onclick = run;
  return node;
}
function svgNode(tag, attrs = {}) {
  const node = document.createElementNS(svgNS, tag);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  return node;
}
export function declarationQuery(value) {
  const input = value.trim();
  if (input.startsWith("#")) return new URLSearchParams(input.slice(1)).get("d") || input;
  if (/^https?:\/\//i.test(input)) {
    try {
      const url=new URL(input);
      if(url.hostname==="math.mit.edu" && url.pathname.replace(/\/$/,"")==="/~drew/grhexplorer")
        return new URLSearchParams(url.hash.slice(1)).get("d") || input;
    } catch { /* Keep partial URLs searchable while the user is typing. */ }
  }
  return input;
}
export function identifier(node, name) {
  for (const piece of name.split(/(?<=[._])/u)) node.append(document.createTextNode(piece), element("wbr"));
  return node;
}

// Put named proof steps first, in the order in which the reader meets them.
export function adjacentRows(model, id, side, file) {
  const firstLine = new Map(), g = model.g;
  if (file && side === "in") {
    for (let line = g.kw[id]; line <= g.l1[id]; line++) {
      for (const span of file.byLine.get(line) || []) {
        if (span.id >= 0 && !firstLine.has(span.id)) firstLine.set(span.id, line);
      }
    }
  }
  const rank = flags => (flags & 1) ? 1 : (flags & 4) ? 0 : 2;
  return (side === "in" ? model.deps[id] : model.callers[id])
    .map(row => ({...row, line:firstLine.get(row.id)}))
    .sort((a, b) => rank(a.flags) - rank(b.flags) || (a.line ?? Infinity) - (b.line ?? Infinity)
      || g.name[a.id].localeCompare(g.name[b.id]) || a.id - b.id);
}

export function neighborhood(host, model, hooks) {
  const g = model.g;
  const top = element("div", "gx-focus-tools"), breadcrumb = element("span", "gx-focus-file");
  const filter = element("input", "gx-focus-filter");
  filter.type = "search";
  filter.placeholder = "Filter connections";
  filter.setAttribute("aria-label", "Filter direct connections");
  top.append(breadcrumb, filter);
  const scroll = element("div", "gx-focus-scroll"), board = element("div", "gx-board");
  const svg = svgNode("svg", {class:"gx-wires", "aria-hidden":"true"});
  const definition = svgNode("defs"), wireLayer = svgNode("g");
  const prefix = "gx-" + crypto.randomUUID();
  for (const dir of ["in","out"]) {
    const marker = svgNode("marker", {id:prefix+dir, viewBox:"0 0 9 8", refX:8.5, refY:4,
      markerWidth:8, markerHeight:8, orient:"auto", markerUnits:"userSpaceOnUse"});
    marker.append(svgNode("path", {d:"M0 .5 L8.5 4 L0 7.5 Z", class:"gx-arrow-"+dir}));
    definition.append(marker);
  }
  svg.append(definition, wireLayer);
  board.append(svg);scroll.append(board);host.append(top, scroll);
  let center = -1, active = null, highlighted = null, ticket = 0, raf = 0, alive = true;
  let manualPage = false;
  let ids = new Map(), edges = new Map(), pages = {in:0, out:0}, columns = {}, rows = {in:[], out:[]};
  let hub, visibleNodes = [], visibleWires = [], showLines = true;
  const peer = e => e && (e.caller === center ? e.callee : e.callee === center ? e.caller : null);
  const rel = (id, dir) => dir === "in" ? {caller:center, callee:id} : {caller:id, callee:center};
  function go(id, dir) { hooks.inspect(rel(id, dir)); }
  function highlight(id) {
    highlighted = id;
    const chosen = highlighted ?? peer(active);
    for (const item of visibleNodes) {
      item.box.classList.toggle("gx-peer-lit", item.id === chosen);
      item.action.setAttribute("aria-pressed", String(item.id === peer(active)));
    }
    for (const item of visibleWires) {
      item.group.classList.toggle("gx-wire-lit", item.id === chosen);
      item.group.classList.toggle("gx-wire-muted", chosen != null && item.id !== chosen);
      if (item.id === chosen && item.group !== wireLayer.lastElementChild) wireLayer.append(item.group);
    }
  }
  function marks(wrap, notes) {
    if (!notes.length) return;
    const list = element("div", "gx-card-notes");
    const seen = new Set();
    for (const note of notes) {
      const key = note.entryID + "/" + note.anchor.ref;
      if (seen.has(key)) continue;
      seen.add(key);
      const open = button("✎", () => hooks.note(note));
      open.title = "Open notebook entry " + note.title + " · L" + note.line;
      open.setAttribute("aria-label", open.title);
      list.append(open);
    }
    wrap.append(list);
  }
  function card(id, dir, row) {
    const isHub = dir === "center", wrap = element("div", "gx-card-wrap gx-"+dir+"-card");
    const name = g.name[id], dot = name.lastIndexOf("."), local = name.slice(dot+1);
    const action = button(null, () => isHub ? hooks.inspect(null) : go(id, dir), "gx-node-card");
    action.dataset.name = name;
    action.setAttribute("aria-label", isHub ? "Show declaration "+name : "Inspect connection to "+name);
    const kind = element("span","gx-node-kind",g.kinds[g.kind[id]]);
    const nameBox = element("span", "gx-node-name");
    if (dot >= 0) nameBox.append(identifier(element("span","gx-namespace"),name.slice(0,dot+1)));
    nameBox.append(identifier(element("strong"),local));
    let meta;
    if (isHub) meta = model.filePath(id).split("/").at(-1)+" · L"+g.kw[id];
    else if (dir === "out") meta = model.filePath(id).split("/").at(-1);
    else if (row.line) meta = ((row.flags & 1) ? "Statement" : "Proof")+" · L"+row.line;
    else meta = (row.flags & 1) ? "In the statement" : (row.flags & 4) ? "Named in the proof" : "Implicit dependency";
    action.append(kind,nameBox,element("span","gx-node-meta",meta));
    wrap.append(action);
    const e = isHub ? null : rel(id,dir);
    marks(wrap,[...(ids.get(id)||[]), ...(e ? edges.get(e.callee+">"+e.caller)||[] : [])]);
    if (isHub) hub = action;
    else {
      visibleNodes.push({id, dir, box:wrap, action});
      action.onpointerenter = action.onfocus = () => highlight(id);
      action.onpointerleave = action.onblur = () => highlight(null);
    }
    return wrap;
  }
  function heading(label, count) {
    const h = element("h4","gx-column-head");h.append(element("i"),document.createTextNode(label));
    if (count != null) h.append(element("span","gx-column-count",String(count)));
    return h;
  }
  function matches(dir) {
    const q = filter.value.trim().toLowerCase();
    return q ? rows[dir].filter(r => g.name[r.id].toLowerCase().includes(q)) : rows[dir];
  }
  function column(dir, title) {
    const col = element("div","gx-column gx-column-"+dir), all = matches(dir);
    pages[dir] = Math.max(0, Math.min(pages[dir], Math.ceil(all.length/pageSize)-1));
    const start = pages[dir]*pageSize;
    const titleRow = heading(title,rows[dir].length);
    const list = element("div","gx-card-list");
    col.append(titleRow,list);
    for (const row of all.slice(start,start+pageSize)) list.append(card(row.id,dir,row));
    if (!all.length) list.append(element("p","gx-empty",rows[dir].length ? "No matching connections" : dir === "in" ? "No project prerequisites" : "No direct uses"));
    if (all.length>pageSize || filter.value && all.length) {
      const pager = element("div","gx-pager");
      const back = button("‹",()=>turn(-1)), next = button("›",()=>turn(1));
      back.disabled = start===0; next.disabled = start+pageSize>=all.length;
      for (const [b, label] of [[back,"Previous"],[next,"Next"]]) b.setAttribute("aria-label",label+" "+title.toLowerCase());
      const range = element("span",null,(start+1)+"–"+Math.min(start+pageSize,all.length)+" of "+all.length);
      range.setAttribute("aria-live","polite");pager.append(back,range,next);col.append(pager);
      function turn(delta) {
        manualPage=true;pages[dir]+=delta; draw();
        const buttons=columns[dir].querySelectorAll(".gx-pager button");
        (buttons[delta>0?1:0]?.disabled ? buttons[delta>0?0:1] : buttons[delta>0?1:0])?.focus({preventScroll:true});
      }
    }
    columns[dir]=col;
    return col;
  }
  function draw() {
    if (center<0) return;
    highlighted=null; visibleNodes=[];
    const mid=element("div","gx-column gx-column-center");
    mid.append(heading("Selected declaration"),card(center,"center"));
    board.classList.toggle("gx-short-outputs",rows.out.length>0 && rows.out.length<=2 && rows.in.length>rows.out.length);
    board.replaceChildren(svg,column("in","Prerequisites"),mid,column("out","Used by"));
    drawWires();
  }
  function schedule() {
    if (!raf && alive) raf=requestAnimationFrame(()=>{raf=0;drawWires();});
  }
  function drawWires() {
    wireLayer.replaceChildren();visibleWires=[];
    if (!hub || !showLines || !board.clientWidth) return;
    const origin=board.getBoundingClientRect(), compact=getComputedStyle(board).getPropertyValue("--gx-stacked").trim()==="1";
    svg.setAttribute("viewBox","0 0 "+origin.width+" "+origin.height);
    function rect(item) {
      const r=item.getBoundingClientRect();
      return {l:r.left-origin.left, r:r.right-origin.left, y:r.top-origin.top, h:r.height};
    }
    const root=rect(hub);
    for (const dir of ["in","out"]) {
      const items=visibleNodes.filter(item=>item.dir===dir);
      items.forEach((item,index)=>{
        const node=rect(item.action), incoming=dir==="in";
        const branchY=node.y+node.h*.5, spread=Math.min(root.h*.46, (items.length-1)*11);
        const hubY=root.y+root.h/2+(items.length>1?(index/(items.length-1)-.5)*spread:0);
        const fromX=incoming ? (compact?node.l:node.r) : root.r;
        const toX=incoming ? root.l : (compact?node.r:node.l);
        const y=incoming?branchY:hubY, v=incoming?hubY:branchY;
        let d;
        if (compact) {
          const sign=incoming?-1:1, lane=incoming?Math.min(fromX,toX):Math.max(fromX,toX);
          const x=lane+sign*(12+(items.length-index-1)*3.5), sy=Math.sign(v-y), radius=Math.min(7,Math.abs(v-y)/2);
          d="M "+fromX+" "+y+" H "+(x-sign*radius)+" Q "+x+" "+y+" "+x+" "+(y+sy*radius)
            +" V "+(v-sy*radius)+" Q "+x+" "+v+" "+(x-sign*radius)+" "+v+" H "+toX;
        } else {
          const bend=(toX-fromX)*.53;
          d="M "+fromX+" "+y+" C "+(fromX+bend)+" "+y+" "+(toX-bend)+" "+v+" "+toX+" "+v;
        }
        const group=svgNode("g",{class:"gx-wire gx-wire-"+dir,"data-peer":g.name[item.id]});
        const line=svgNode("path",{d,class:"gx-wire-line","marker-end":"url(#"+prefix+dir+")"});
        const target=svgNode("path",{d,class:"gx-wire-hit"});
        target.onpointerenter=()=>highlight(item.id);target.onpointerleave=()=>highlight(null);
        target.onclick=()=>go(item.id,dir);
        const title=svgNode("title");title.textContent=g.name[incoming?item.id:center]+" → "+g.name[incoming?center:item.id];
        target.append(title);
        group.append(svgNode("path",{d,class:"gx-wire-halo"}),line,svgNode("circle",{cx:fromX,cy:y,r:2.4}),target);
        wireLayer.append(group);visibleWires.push({id:item.id,group});
      });
    }
    highlight(highlighted);
  }
  function select(id, connection, saved) {
    const changed=center!==id;
    center=id;active=connection;
    if (changed) {
      pages={in:0,out:0};filter.value="";scroll.scrollTop=0;manualPage=!!saved;
      const token=++ticket;
      if (id<0) return;
      breadcrumb.textContent=g.files[g.file[id]].path.split("/").join(" / ")+".lean";
      breadcrumb.title=model.filePath(id);
      const fi=g.file[id], cached=hooks.peek(fi);
      rows={in:adjacentRows(model,id,"in",cached),out:adjacentRows(model,id,"out")};
      if(!cached) hooks.file(fi).then(data=>{
        if (!alive || ticket!==token) return;
        rows.in=adjacentRows(model,id,"in",data);
        if(!manualPage)reveal(active);
        draw();
      }).catch(()=>{});
    }
    if (id<0) return;
    if (saved) {
      manualPage=true;filter.value=saved.filter||"";
      for (const dir of ["in","out"]) pages[dir]=Math.max(0,Number(saved[dir])||0);
    }
    if (!saved) reveal(connection);
    if (changed || saved || connection && !visibleNodes.some(n=>n.id===peer(connection))) draw();
    else highlight(null);
    if (saved) scroll.scrollTop=saved.scroll||0;
    schedule();
  }
  function reveal(e) {
    const id=peer(e); if (id==null) return;
    const dir=e.caller===center?"in":"out";
    let index=matches(dir).findIndex(r=>r.id===id);
    if (index<0 && rows[dir].some(r=>r.id===id)) {filter.value="";index=rows[dir].findIndex(r=>r.id===id);}
    if (index>=0) pages[dir]=Math.floor(index/pageSize);
  }
  filter.oninput=()=>{manualPage=true;pages={in:0,out:0};scroll.scrollTop=0;draw();};
  const observer=new ResizeObserver(drawWires);observer.observe(board);
  document.fonts?.ready.then(schedule);
  return {select, snapshot:()=>({filter:filter.value,...pages,scroll:scroll.scrollTop}),
    notes:(i,e)=>{ids=i;edges=e;if(center>=0)draw();},
    lines:value=>{if(showLines!==value){showLines=value;schedule();}},
    resize:drawWires, destroy:()=>{alive=false;observer.disconnect();cancelAnimationFrame(raf);}};
}
