export const proofRepository = "https://github.com/lsernau/grh-lean";
export const proofRevision = "72fead102f663d5c7a407964a13dc0cf9d977207";

async function compressed(url, signal) {
  const response = await fetch(url, {signal});
  if (!response.ok) throw Error("The bundled proof index could not be opened.");
  const bytes = new Uint8Array(await response.arrayBuffer());
  if (bytes[0] !== 31 || bytes[1] !== 139) return JSON.parse(new TextDecoder().decode(bytes));
  return new Response(new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"))).json();
}

export async function loadProofIndex(edition, signal) {
  const slug = edition === "grh-compact" ? "compact" : "readable";
  const [g, layout, wrapping] = await Promise.all(["graph", "layout", "wrapping"].map(name =>
    compressed("/grh/" + slug + "-" + name + ".json.gz", signal)));
  if (g.commit !== proofRevision.slice(0, 7) || g.subdir !== edition || layout.loc.length !== g.name.length || wrapping.commit !== g.commit || wrapping.files.length !== g.files.length || wrapping.cells !== CODE_CELLS)
    throw Error("The declaration index does not match this edition.");
  const callers = g.name.map(() => []), fileNodes = g.files.map(() => []), byName = new Map();
  const deps = g.deps.map((flat, caller) => {
    const result = [];
    for (let k = 0; k < flat.length; k += 2) {
      const [id, flags] = [flat[k], flat[k + 1]];
      result.push({id, flags}); callers[id].push({id:caller, flags});
    }
    fileNodes[g.file[caller]].push(caller);
    const name = g.name[caller];
    if (!byName.has(name)) byName.set(name, []);
    byName.get(name).push(caller);
    return result;
  });
  for (const ids of fileNodes) ids.sort((a,b) => g.l0[a] - g.l0[b] || g.l1[a] - g.l1[b]);
  const filePath = id => "src/" + g.files[g.file[id]].path + ".lean";
  const find = (name, file, line) => {
    const ids = (byName.get(name) || []).filter(id => !file || filePath(id) === file);
    return ids.find(id => line >= g.l0[id] && line <= g.l1[id]) ?? ids[0] ?? -1;
  };
  return {g, layout, wrapping, deps, callers, byName, fileNodes, filePath, find};
}

export function traceToResult(model, start, end) {
  const parent = new Int32Array(model.g.name.length).fill(-1), queue = [start];
  parent[start] = start;
  for (let k = 0; k < queue.length; k++) {
    const n = queue[k];
    if (n === end) {
      const path = [n];
      while (path.at(-1) !== start) path.push(parent[path.at(-1)]);
      return path.reverse();
    }
    for (const use of model.callers[n]) if (parent[use.id] < 0) {
      parent[use.id] = n; queue.push(use.id);
    }
  }
  return [];
}

export function dependencyColors(model, selected, transitive) {
  const colors = new Uint8Array(model.g.name.length);
  if (selected < 0) return colors;
  for (const [adj, direct, indirect] of [[model.deps,1,2],[model.callers,3,4]]) {
    const queue = adj[selected].map(edge => edge.id);
    for (const id of queue) colors[id] = direct;
    if (transitive) for (let n = 0; n < queue.length; n++) {
      for (const edge of adj[queue[n]]) if (!colors[edge.id] && edge.id !== selected) {
        colors[edge.id] = indirect; queue.push(edge.id);
      }
    }
  }
  colors[selected] = 5;
  return colors;
}

export function fileSymbols(data) {
  const byLine = new Map(), flat = data.symbols.links;
  for (let k = 0; k < flat.length; k += 4) {
    const line = flat[k];
    if (!byLine.has(line)) byLine.set(line, []);
    byLine.get(line).push({start:flat[k+1], end:flat[k+2], id:flat[k+3]});
  }
  return {source:data.source, lines:data.source.split(/\r?\n/), byLine, external:data.symbols.ext};
}

export function useLines(model, file, caller, callee) {
  const lines = [];
  for (let n = model.g.kw[caller]; n <= model.g.l1[caller]; n++)
    if (file.byLine.get(n)?.some(span => span.id === callee)) lines.push(n);
  return lines;
}

export const PAGE_LINES=54, LINE_HEIGHT=15, COLUMN_WIDTH=672, FILE_HEADER=33, COLUMN_HEADER=22;
export const CODE_CELLS=96, COLUMN_GAP=26, FILE_PAD=12;

export function sourceRows(line) {
  const cells=[];
  for(const ch of line){
    if(ch==="\t"){const spaces=4-cells.length%4;for(let i=0;i<spaces;i++)cells.push(" ");}
    else cells.push(ch);
  }
  const result=[];
  for(let i=0;i<cells.length;i+=CODE_CELLS)result.push(cells.slice(i,i+CODE_CELLS).join(""));
  return result.length?result:[""];
}

function fileColumns(model,index){
  const {g}=model,lines=Math.max(1,g.files[index].lines),owners=new Int32Array(lines+1).fill(-1);
  const extra=new Uint16Array(lines+1),overflow=model.wrapping.files[index];
  for(let i=0;i<overflow.length;i+=2)extra[overflow[i]]=overflow[i+1];
  for(const id of model.fileNodes[index])owners.fill(id,Math.max(1,g.l0[id]),Math.min(lines,g.l1[id])+1);
  const columns=[], locations=new Uint16Array(lines+1),offsets=new Uint16Array(lines+1);
  let start=1,maxRows=0;
  while(start<=lines){
    let next=start,total=0,boundary=start;
    while(next<=lines && (next===start||total+1+extra[next]<=PAGE_LINES)){
      if(total>=PAGE_LINES*.65 && (owners[next]!==owners[next-1]||owners[next]<0))boundary=next;
      total+=1+extra[next++];
    }
    let tail=0;
    if(lines-next<12){for(let n=next;n<=lines;n++)tail+=1+extra[n];}
    if(tail>0&&total+tail<=PAGE_LINES+9)next=lines+1;
    else if(next<=lines && owners[next]>=0 && owners[next]===owners[next-1] && boundary>start)next=boundary;
    const column={start,end:next-1,rows:0,spans:[]};
    for(let ln=start;ln<next;ln++){
      locations[ln]=columns.length;offsets[ln]=column.rows;
      const last=column.spans.at(-1),id=owners[ln];
      if(last&&last.id===id)last.end=ln;else column.spans.push({id,start:ln,end:ln});
      column.rows+=1+extra[ln];
    }
    columns.push(column);maxRows=Math.max(maxRows,column.rows);start=next;
  }
  return {columns,locations,offsets,extra,
    w:2*FILE_PAD+columns.length*COLUMN_WIDTH+(columns.length-1)*COLUMN_GAP,
    h:FILE_HEADER+COLUMN_HEADER+maxRows*LINE_HEIGHT+FILE_PAD};
}

export function sourceAtlas(model,aspect=1.65) {
  const dirs=new Map(),files=[],root={name:"Project",children:[],path:""};
  dirs.set("",root);
  function directory(path){
    if(dirs.has(path))return dirs.get(path);
    const cut=path.lastIndexOf("/"),parent=directory(cut<0?"":path.slice(0,cut));
    const dir={name:path.slice(cut+1),path,children:[]};parent.children.push(dir);dirs.set(path,dir);return dir;
  }
  for(const [index,f] of model.g.files.entries()){
    const cut=f.path.lastIndexOf("/"),dir=directory(cut<0?"":f.path.slice(0,cut));
    const file={index,name:f.path.slice(cut+1),path:f.path,...fileColumns(model,index)};
    files.push(file);dir.children.push(file);
  }
  function pack(dir) {
    if (!dir.children) return;
    for (const child of dir.children) pack(child);
    const pad=32,gap=18,children=[...dir.children].sort((a,b)=>b.h-a.h||b.w-a.w||a.path.localeCompare(b.path));
    const area=children.reduce((n,c)=>n+(c.w+gap)*(c.h+gap),0),widest=Math.max(...children.map(c=>c.w));
    const ratio=dir===root?Math.min(3,Math.max(.8,aspect)):1.65;
    let best;
    for(const factor of [.74,.92,1.1,1.3,1.55]){
      const limit=Math.max(widest,Math.sqrt(area*ratio)*factor),rows=[],positions=[];let bottom=0,right=0;
      for(const child of children){
        let row=rows.filter(r=>r.end+child.w<=limit).sort((a,b)=>b.end-a.end)[0];
        if(!row){row={y:bottom,end:0};bottom+=child.h+gap;rows.push(row);}
        positions.push([child,row.end+pad,row.y+pad]);row.end+=child.w+gap;right=Math.max(right,row.end-gap);
      }
      const w=right+2*pad,h=bottom-gap+2*pad,score=dir===root?Math.max(w/ratio,h):w*h*(1+.12*Math.abs(Math.log(w/h/ratio)));
      if(!best||score<best.score)best={w,h,score,positions};
    }
    for(const [child,x,y] of best.positions){child.x=x;child.y=y;}
    dir.w=best.w;dir.h=best.h;
  }
  function absolute(item,x,y) {
    item.x=(item.x||0)+x; item.y=(item.y||0)+y;
    for (const child of item.children||[]) absolute(child,item.x,item.y);
  }
  pack(root); absolute(root,0,0);
  const lineBox=(fi,line)=>{
    const file=files[fi],n=Math.min(file.locations.length-1,Math.max(1,line));
    return {x:file.x+FILE_PAD+file.locations[n]*(COLUMN_WIDTH+COLUMN_GAP),
      y:file.y+FILE_HEADER+COLUMN_HEADER+file.offsets[n]*LINE_HEIGHT,w:COLUMN_WIDTH,h:(1+file.extra[n])*LINE_HEIGHT};
  };
  return {root,files,dirs,lineBox};
}
