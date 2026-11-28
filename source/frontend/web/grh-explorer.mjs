import {api} from "./desktop.mjs";
import {loadProofIndex, fileSymbols, traceToResult, useLines} from "./grh-model.mjs";
import {proofCanvas} from "./grh-canvas.mjs";
import {neighborhood, declarationQuery, identifier} from "./grh-neighborhood.mjs";

const fmt=n=>Number(n).toLocaleString();
function el(tag,text,cls){const n=document.createElement(tag);if(text!=null)n.textContent=text;if(cls)n.className=cls;return n;}
function button(title,action){const b=el("button",title);b.type="button";b.onclick=action;return b;}
const short=name=>name.split(".").at(-1);
export function sameAnchor(a,b){return a?.path===b?.path && a.name===b.name && (a.uses||"")===(b.uses||"") && a.line===b.line;}
export function noteSeed(a){
  return {id:crypto.randomUUID(),kind:"Note",title:a.uses?short(a.name)+" uses "+short(a.uses):a.name,text:"",
    lemmas:[{ref:crypto.randomUUID(),path:a.path,name:a.name,line:a.line,uses:a.uses||"",quote:a.quote||"",capture:true}]};
}

export function mountProofExplorer(host,{edition,current,openEditor,openNotebook,switchEdition,changed}){
  const abort=new AbortController(), cache=new Map(), inFlight=new Map();
  let model,plot,neighbors,loading,disposed=false,serial=0,selected=-1,edge=null,route=[],trail=[],entries=[],activeAnchor;
  let mode="map",showIndirect=true,showLines=true,notesReady=false,sourceExpanded=false,routeOpen=false;
  let wrapSource=localStorage.getItem("mira-proof-source-wrap")!=="false";
  const box=el("div",null,"gx"),tools=el("div",null,"gx-tools"),searchWrap=el("div",null,"gx-search");
  const search=el("input");search.type="search";search.placeholder="Find a declaration or file";search.setAttribute("aria-label",search.placeholder);
  const matches=el("div",null,"gx-matches");matches.hidden=true;searchWrap.append(search,matches);
  const focusBtn=button("Dependencies",()=>view("focus")), mapBtn=button("Source map",()=>view("map")),graphBtn=button("Hierarchy",()=>view("graph")),back=button("Back",goBack);
  focusBtn.title="Show the selected declaration and its direct connections";
  const modes=el("div",null,"gx-modes");modes.setAttribute("role","group");modes.setAttribute("aria-label","Explorer view");modes.append(focusBtn,mapBtn,graphBtn);
  const fit=button("Whole proof",wholeProof),out=button("−",()=>plot?.zoom(.65)),inside=button("+",()=>plot?.zoom(1.55));
  out.setAttribute("aria-label","Zoom out of proof");inside.setAttribute("aria-label","Zoom into proof");
  const split=el("div",null,"gx-split"),left=el("div",null,"gx-left"),side=el("div",null,"gx-inspector"),canvas=el("canvas");
  const field=el("div",null,"gx-field"),focusPanel=el("div",null,"gx-focus");focusPanel.hidden=true;
  canvas.tabIndex=0;canvas.setAttribute("aria-label","Proof map. Use search to select a declaration, plus or minus to zoom, and Home for the whole proof.");
  const frameName=el("span"),up=button("Parent graph",()=>{remember();plot?.up();sync();}),controls=el("div",null,"gx-controls");
  const relationKey=el("span",null,"gx-key");relationKey.append(el("i",null,"gx-dep-key"),document.createTextNode("Prerequisite"),el("i",null,"gx-use-key"),document.createTextNode("Uses this result"));
  function check(label,value,run){const l=el("label"),c=el("input");c.type="checkbox";c.checked=value;c.onchange=()=>run(c.checked);l.append(c,document.createTextNode(label));return [l,c];}
  const [transLabel,trans]=check("Indirect",true,v=>{showIndirect=v;plot?.options(v,showLines);});
  const [linesLabel,lineCheck]=check("Lines",true,v=>{showLines=v;plot?.options(showIndirect,v);neighbors?.lines(v);});
  controls.append(up,frameName,relationKey,transLabel,linesLabel);
  const expand=button("Maximize",()=>maximize(!atlas.classList.contains("gx-expanded")));
  const atlas=host.closest("#atlas"),section=host.closest("section");
  const divider=el("div",null,"gx-divider");divider.tabIndex=0;divider.setAttribute("role","separator");
  divider.setAttribute("aria-label","Resize proof inspector");divider.setAttribute("aria-orientation","vertical");
  const clamp=n=>Math.max(22,Math.min(68,n));
  function width(n){const fraction=clamp(n);split.style.setProperty("--gx-inspector-width",fraction+"%");divider.setAttribute("aria-valuenow",String(Math.round(fraction)));}
  const savedWidth=Number(localStorage.getItem("mira-proof-inspector"));if(savedWidth)width(savedWidth);
  if(!savedWidth)width(35);
  divider.onpointerdown=e=>{if(e.button===0){e.preventDefault();divider.setPointerCapture(e.pointerId);}};
  divider.onpointermove=e=>{if(divider.hasPointerCapture(e.pointerId)){const r=split.getBoundingClientRect();width(100*(r.right-e.clientX)/r.width);}};
  divider.onlostpointercapture=()=>localStorage.setItem("mira-proof-inspector",divider.getAttribute("aria-valuenow"));
  divider.onkeydown=e=>{if(e.key==="ArrowLeft"||e.key==="ArrowRight"){e.preventDefault();width(100*side.clientWidth/split.clientWidth+(e.key==="ArrowLeft"?3:-3));localStorage.setItem("mira-proof-inspector",divider.getAttribute("aria-valuenow"));}};
  function maximize(on){
    const before=atlas.classList.contains("gx-expanded");if(before===on)return;
    atlas.classList.toggle("gx-expanded",on);expand.textContent=on?"Restore":"Maximize";expand.setAttribute("aria-pressed",String(on));
    neighbors?.resize();if(!on)section.scrollIntoView({block:"start"});changed();
  }
  function escape(e){if(e.key==="Escape"&&atlas.classList.contains("gx-expanded")&&!e.target.closest?.("#notebook,#chat-dock,#blueprint-panel")&&matches.hidden){e.preventDefault();e.stopImmediatePropagation();maximize(false);expand.focus();}}
  window.addEventListener("keydown",escape,true);
  const status=el("small","", "gx-status");status.setAttribute("role","status");
  expand.setAttribute('aria-pressed','false');tools.append(modes,searchWrap,back,out,inside,fit,expand);
  field.append(canvas,focusPanel);left.append(field,controls);split.append(left,divider,side);box.append(tools,split,status);host.replaceChildren(box);
  function error(e){if(!disposed&&e?.name!=="AbortError")status.textContent=e?.message||String(e);}
  function noteCall(action,data={}) {return api("notebook",{doc:current().doc,edition,action,...data},abort.signal);}
  async function notes(){
    const data=await noteCall("read");if(disposed)return;
    entries=data.entries||[];notesReady=true;markNotes();
  }
  function markNotes(){
    if(!model||!plot)return;
    const ids=new Map(),annotated=new Map();
    function mark(map,key,note){if(!map.has(key))map.set(key,[]);map.get(key).push(note);}
    for(const entry of entries)for(const a of entry.lemmas||[]){
      const caller=model.find(a.name,a.path,a.line);if(caller<0)continue;
      if(!a.uses){mark(ids,caller,{caller,entryID:entry.id,title:entry.title,anchor:a,line:a.line});continue;}
      const dep=model.deps[caller].find(d=>model.g.name[d.id]===a.uses);
      if(dep)mark(annotated,dep.id+">"+caller,{caller,callee:dep.id,line:a.line,title:entry.title,entryID:entry.id,anchor:a});
    }
    plot.notes(ids,annotated);neighbors?.notes(ids,annotated);
  }
  async function file(fi){
    if(cache.has(fi)){const data=cache.get(fi);cache.delete(fi);cache.set(fi,data);return data;}
    if(inFlight.has(fi))return inFlight.get(fi);
    const result=api("grh/file",{doc:current().doc,edition,file:"src/"+model.g.files[fi].path+".lean"},abort.signal)
      .then(data=>{const f=fileSymbols(data);cache.set(fi,f);if(cache.size>32)cache.delete(cache.keys().next().value);return f;})
      .finally(()=>inFlight.delete(fi));inFlight.set(fi,result);return result;
  }
  function capture(){return {selected,edge:edge?{...edge}:null,route:[...route],routeOpen,camera:plot?.snapshot(),neighborhood:neighbors?.snapshot(),mode,showIndirect,showLines,scroll:side.scrollTop,sourceExpanded,maximized:atlas.classList.contains('gx-expanded')};}
  function snapshot(){return {...capture(),trail:trail.slice(-75)};}
  function remember(){if(model)trail=[...trail.slice(-74),capture()];}
  function sync(){
    const focused=mode==="focus"&&selected>=0;
    for(const [btn,key] of [[focusBtn,"focus"],[mapBtn,"map"],[graphBtn,"graph"]])btn.setAttribute("aria-pressed",String(mode===key));
    focusBtn.disabled=selected<0;focusPanel.hidden=!focused;left.classList.toggle("gx-show-focus",focused);canvas.tabIndex=focused?-1:0;
    out.hidden=inside.hidden=transLabel.hidden=focused; if(focused)neighbors?.resize();
    back.disabled=!trail.length;trans.checked=showIndirect;lineCheck.checked=showLines;changed();
  }
  function restore(state){
    if(!model||!state)return;
    let id=state.selected;
    if(state.query){id=model.find(state.query);state={...state,selected:id,mode:state.mode||"map",edge:null};}
    if(state.anchor){const a=state.anchor;id=a.name?model.find(a.name,a.path,a.line):-1;
      if(id<0){const fi=model.g.files.findIndex(f=>"src/"+f.path+".lean"===a.path);
        id=model.fileNodes[fi]?.findLast(n=>model.g.l0[n]<=a.line&&model.g.l1[n]>=a.line)??-1;}
      const dep=(a.uses?model.deps[id]?.find(r=>model.g.name[r.id]===a.uses):null);
      state={...state,selected:id,edge:dep?{caller:id,callee:dep.id,line:a.line}:null,mode:"focus",neighborhood:undefined};}
    if(!Number.isInteger(id)||id<0||id>=model.g.name.length)id=-1;
    selected=id;edge=state.edge||null;route=state.route||[];routeOpen=!!state.routeOpen;mode=["focus","graph","map"].includes(state.mode)?state.mode:"map";if(mode==="focus"&&id<0)mode="map";
    showIndirect=state.showIndirect??true;showLines=state.showLines??true;
    sourceExpanded=!!state.sourceExpanded;if(state.trail)trail=state.trail.slice(-75);
    if(state.maximized!==undefined)maximize(!!state.maximized);plot.setSelected(id,edge);if(mode!=="focus")plot.setMode(mode);plot.options(showIndirect,showLines);neighbors.lines(showLines);
    if(state.camera)plot.restore(state.camera);else if(id>=0)plot.focus(id,edge?.line||model.g.kw[id]);
    sync();if(mode==="focus")neighbors.select(id,edge,state.neighborhood);render(state.scroll||0);
    if(state.query&&id<0){search.value=state.query;search.focus();searchResults();}
  }
  function goBack(){if(trail.length)restore(trail.pop());}
  function wholeProof(){
    if(!plot)return;
    remember();selected=-1;edge=null;route=[];routeOpen=false;sourceExpanded=false;
    if(mode==="focus")mode="map";
    plot.setSelected(-1,null);plot.setMode(mode);plot.whole();neighbors.select(-1,null);sync();render();
  }
  function view(next){
    if(!plot||mode===next||next==="focus"&&selected<0)return;
    remember();mode=next;sync();
    if(next==="focus")neighbors.select(selected,edge);
    else {plot.setMode(next);if(selected>=0)plot.focus(next==="map"&&edge?edge.caller:selected,next==="map"&&edge?.line||undefined);}
    render(side.scrollTop);
  }
  function visit(id,connection=null,fly=true,next=mode){
    if(!model||id<0)return;
    remember();selected=id;edge=connection;mode=next;sourceExpanded=false;routeOpen=false;
    plot.setSelected(id,edge);matches.hidden=true;search.value="";sync();
    if(mode==="focus")neighbors.select(id,edge);
    else {
      plot.setMode(mode);
      if(fly){if(mode==="map"&&edge?.line)plot.focus(edge.caller,edge.line);else plot.focus(id);}
    }
    const camera=fly&&edge&&mode==="map"?plot.snapshot():null;render(0,camera);
  }
  function inspect(connection){
    if(selected<0)return;
    if(edge?.caller===connection?.caller && edge?.callee===connection?.callee && edge?.line===connection?.line)return;
    remember();edge=connection;sourceExpanded=false;plot.setSelected(selected,edge);neighbors.select(selected,edge);render();sync();
  }
  function openMarker(item){
    if(item.entryID)openNotebook({edition,id:item.entryID,state:snapshot(),anchor:item.anchor}).catch(error);
  }
  function follow(from,to){
    const related=model.deps[to].find(n=>n.id===from);
    if(related)visit(to,{caller:to,callee:from,flags:related.flags});else visit(to);
  }
  function searchResults(){
    matches.replaceChildren();const term=declarationQuery(search.value), q=term.toLowerCase();matches.hidden=!q||!model;
    if(matches.hidden)return;
    const results=[];for(let i=0;i<model.g.name.length;i++){
      const n=model.g.name[i].toLowerCase(),p=n.indexOf(q);if(p>=0)results.push([n===q?0:short(n)===q?1:p===0?2:3,n.length,i]);
    }
    results.sort((a,b)=>a[0]-b[0]||a[1]-b[1]||a[2]-b[2]);
    for(const [,,id] of results.slice(0,32)){
      const b=button(model.g.name[id],()=>visit(id));b.append(el("small",model.g.files[model.g.file[id]].path+" · L"+model.g.kw[id]));matches.append(b);
    }
    const files=model.g.files.map((f,i)=>[f.path,i]).filter(([path])=>path.toLowerCase().includes(q.replace(/\.lean$/,""))).slice(0,8);
    for(const [path,fi] of files)matches.append(button(path+".lean",()=>{remember();mode="map";plot.setMode("map");plot.fitFile(fi);render();matches.hidden=true;search.value="";sync();}));
    if(!results.some(r=>r[0]===0)&&term!==search.value.trim()&&switchEdition){
      const next=edition==="grh-compact"?"grh":"grh-compact",label=next==="grh"?"Readable":"Compact";
      const other=button("Search "+label+" edition",()=>switchEdition(next,term,atlas.classList.contains("gx-expanded"),mode).catch(error));
      other.append(el("small",term));matches.prepend(other);
    }
    if(!matches.children.length)matches.append(el("span","No matches in the "+(edition==="grh-compact"?"Compact":"Readable")+" edition"));
  }
  search.oninput=searchResults;search.onkeydown=e=>{if(e.key==="Escape"){matches.hidden=true;e.stopPropagation();}if(e.key==="ArrowDown"){e.preventDefault();matches.querySelector("button")?.focus();}if(e.key==="Enter")matches.querySelector("button")?.click();};
  searchWrap.onfocusout=e=>{if(!searchWrap.contains(e.relatedTarget))matches.hidden=true;};
  function group(title,relations,reverse,limit=18){
    if(!relations.length)return;
    const wrap=el("details",null,"gx-relations"),list=el("div");wrap.open=reverse||relations.length<14;
    wrap.append(el("summary",title+" · "+fmt(relations.length)),list);side.append(wrap);
    const rows=[...relations].sort((a,b)=>model.g.cone[b.id]-model.g.cone[a.id]||a.id-b.id);
    let count=0;
    function more(){list.querySelector(".gx-more")?.remove();
      for(const r of rows.slice(count,count+limit)){
        const b=button(model.g.name[r.id],()=>mode==="focus"?inspect(reverse?{caller:r.id,callee:selected}:{caller:selected,callee:r.id}):reverse?follow(selected,r.id):visit(r.id,{caller:selected,callee:r.id,flags:r.flags}));
        b.dataset.declaration=model.g.name[r.id];list.append(b);
      }
      count+=limit;if(count<rows.length){const b=button("Show more",more);b.className="gx-more";list.append(b);}
    }more();
  }
  function renderRoute(){
    if(!route.length)return;
    const details=el("details",null,"gx-route");details.open=routeOpen;
    details.ontoggle=()=>{if(details.isConnected)routeOpen=details.open;};
    details.append(el("summary","Route to "+model.g.name[route.at(-1)]+" · "+(route.length-1)+" direct uses"));
    const list=el("ol");route.forEach((id,k)=>{const li=el("li"),b=button(model.g.name[id],()=>k?follow(route[k-1],id):visit(id));
      if(id===selected)b.setAttribute("aria-current","step");li.append(b);list.append(li);});
    details.append(list,button("Close route",()=>{route=[];render();sync();}));side.append(details);
  }
  function openAt(anchor){
    const fileIndex=model.g.file[edge?.caller??selected], data=cache.get(fileIndex);
    return openEditor({anchor:{...anchor},state:snapshot(),edition,written:data?.lines[anchor.line-1]||""}).catch(error);
  }
  function noteSection(parent,a){
    const linked=entries.filter(row=>row.lemmas?.some(link=>sameAnchor(a,link)));
    const holder=el("div",null,"gx-notes");parent.append(holder);
    for(const row of linked){
      const open=button(row.title,()=>openNotebook({edition,anchor:a,state:snapshot(),id:row.id}).catch(error));
      open.title="Open notebook entry";holder.append(open);
      if(row.text)holder.append(el("p",row.text.split("\n")[0]));
    }
    const add=button("Add to Notebook",()=>openNotebook({edition,anchor:a,state:snapshot(),attach:true}).catch(error));
    add.disabled=!notesReady;holder.append(add);
  }
  function savedNotes(e){
    if(disposed||e.detail.edition!==edition)return;
    entries=e.detail.entries;notesReady=true;markNotes();if(model&&selected>=0)render(side.scrollTop);
  }
  document.addEventListener("mira-notebook-saved",savedNotes);
  function codeLine(file,ln,caller){
    const row=el("div",null,"gx-code-row"),num=el("span",String(ln),"gx-ln"),code=el("code"),line=file.lines[ln-1]||"";
    row.dataset.line=String(ln);row.append(num,code);let start=0;
    for(const span of file.byLine.get(ln)||[]){
      if(span.start<start||span.end>line.length)continue;
      code.append(document.createTextNode(line.slice(start,span.start)));const word=line.slice(span.start,span.end);
      if(span.id>=0){const b=button(word,()=>mode==="focus"&&caller===selected&&model.deps[caller].some(r=>r.id===span.id)?inspect({caller,callee:span.id,line:ln}):span.id===caller?visit(caller):visit(span.id,{caller,callee:span.id,line:ln}));
        b.title=model.g.name[span.id];if(edge?.callee===span.id&&edge.caller===caller)b.className="gx-token-on";code.append(b);
      }else{const item=file.external[-span.id-1],s=el("span",word,"gx-external");if(item)s.title=item[0]+" · "+item[1];code.append(s);}
      start=span.end;
    }
    code.append(document.createTextNode(line.slice(start)));return row;
  }
  async function render(scroll=0,followCamera=null){
    const ticket=++serial, g=model.g;side.replaceChildren();activeAnchor=null;split.classList.toggle('gx-overview',selected<0);
    if(selected<0){
      side.append(el("h3","Final theorems"));
      const list=el("div",null,"gx-finals");
      for(const root of g.roots)list.append(button(g.name[root],()=>visit(root)));
      side.append(list,el("p",fmt(g.name.length)+" declarations in "+fmt(g.files.length)+" files.","gx-muted"));
      sync();return;
    }
    const id=selected,caller=edge?.caller??id,fi=g.file[caller],path=model.filePath(caller);
    const close=button("Final theorems",()=>{wholeProof();search.focus();});
    close.className="gx-close";close.setAttribute("aria-label","Return to final theorems");
    side.append(close,el("small",g.kinds[g.kind[id]],"gx-muted gx-inspector-kind"),identifier(el("h3"),g.name[id]));
    const users=model.callers[id].length;
    const stats=el("p",fmt(model.deps[id].length)+" direct dependencies · "+fmt(g.cone[id])+" in total · used by "+fmt(users)+(users===1?" declaration":" declarations"),"gx-muted");
    const actions=el("div",null,"gx-actions");
    const trace=button("Trace to main theorem",()=>{
      const target=g.roots.find(i=>g.name[i]==="riemannHypothesis")??g.roots[0];const path=traceToResult(model,id,target);
      if(!path.length){status.textContent="This declaration has no dependency path to "+g.name[target]+".";return;}
      remember();route=path;routeOpen=true;render();sync();
    });
    actions.append(trace,button(mode==="focus"?"Show on source map":"Locate on "+(mode==="map"?"map":"graph"),()=>mode==="focus"?view("map"):plot.focus(id)));side.append(stats,actions);renderRoute();
    const location=el("div",null,"gx-location");side.append(location);
    if(edge){
      const peer=caller===id?edge.callee:caller, detail=el("div",null,"gx-connection-detail");
      detail.dataset.direction=caller===id?"in":"out";
      detail.append(el("small",caller===id?"Uses this prerequisite":"Used by this declaration"),identifier(el("strong"),g.name[peer]));
      if(mode==="focus")detail.append(button("Explore this declaration",()=>visit(peer,null,true,"focus")));
      if(mode==="map")detail.append(button("Show both ends",()=>{remember();plot.fitConnection(edge);sync();}));
      location.append(detail);
    }
    const source=el("div",null,"gx-source");location.append(source);
    const dep=model.deps[id];
    group("Used in",model.callers[id],true);
    group("Named in the proof",dep.filter(r=>!(r.flags&1)&&(r.flags&4)),false);
    group("In the statement",dep.filter(r=>r.flags&1),false);
    group("Implicit dependencies",dep.filter(r=>!(r.flags&1)&&!(r.flags&4)),false);
    try{
      const data=await file(fi);if(disposed||ticket!==serial)return;
      const sites=edge?useLines(model,data,caller,edge.callee):[];
      const exact=edge&&sites.includes(edge.line)?edge.line:sites[0];
      const at=exact??g.kw[caller];
      if(edge){
        edge.line=exact;plot.setSelected(selected,edge);
        if(followCamera&&exact&&mode==="map"){
          const now=plot.snapshot();
          if(now.s===followCamera.s&&now.x===followCamera.x&&now.y===followCamera.y)plot.focus(caller,exact);
        }
      }
      const a={name:g.name[caller],path,line:at,uses:edge?g.name[edge.callee]:"",quote:(data.lines[at-1]||"").trim()};
      activeAnchor=a;
      if(edge&&!sites.length)source.append(el("p","This dependency has no named source occurrence in the declaration.","gx-muted"));
      const bar=el("div",null,"gx-actions");
      bar.append(button("Open in Lean editor",()=>openAt(a)));source.append(el("small",path+" · line "+at,"gx-path"),bar);
      if(sites.length>1){
        const select=el("select");select.setAttribute("aria-label","Source occurrence");
        for(const n of sites)select.add(new Option("Use on line "+n,String(n),false,n===at));
        select.onchange=()=>{edge.line=+select.value;if(mode==="map")plot.focus(caller,edge.line);render(side.scrollTop);};bar.append(select);
      }
      const code=el("div",null,"gx-code");
      const wrap=button("Wrap lines",()=>{
        wrapSource=!wrapSource;localStorage.setItem("mira-proof-source-wrap",String(wrapSource));applyWrap();
      });
      function applyWrap(){code.classList.toggle("gx-wrap-code",wrapSource);wrap.setAttribute("aria-pressed",String(wrapSource));}
      wrap.title="Wrap long Lean source lines";applyWrap();bar.append(wrap);
      const lo=sourceExpanded?g.l0[caller]:exact?Math.max(g.l0[caller],at-4):g.l0[caller];
      const hi=sourceExpanded?g.l1[caller]:exact?Math.min(g.l1[caller],at+4):Math.min(g.l1[caller],lo+19);
      for(let ln=lo;ln<=hi;ln++){const row=codeLine(data,ln,caller);if(ln===at)row.classList.add("gx-at");code.append(row);}
      source.append(code);
      if(sourceExpanded||lo>g.l0[caller]||hi<g.l1[caller])source.append(button(sourceExpanded?"Show excerpt":"Show complete declaration",()=>{sourceExpanded=!sourceExpanded;render(side.scrollTop);}));
      noteSection(source,a);side.scrollTop=scroll;
      if(exact)requestAnimationFrame(()=>{
        if(disposed||ticket!==serial)return;
        const row=code.querySelector(".gx-at");if(!row)return;
        const pane=code.getBoundingClientRect(),active=row.getBoundingClientRect();
        if(active.bottom>pane.bottom-4 || active.top<pane.top)
          code.scrollTop+=active.top-pane.top-code.clientHeight*.28;
        if(!scroll){const overflow=row.getBoundingClientRect().bottom-side.getBoundingClientRect().bottom+16;
          if(overflow>0)side.scrollTop+=overflow;}
      });
      changed();
    }catch(e){if(ticket===serial)error(e);}
  }
  async function start(state){
    if(!loading)loading=(async()=>{
      model=await loadProofIndex(edition,abort.signal);if(disposed)return;
      split.classList.add("gx-overview");
      neighbors=neighborhood(focusPanel,model,{inspect,file,peek:fi=>cache.get(fi),note:a=>{const next=a.callee==null?null:{caller:a.caller,callee:a.callee,line:a.line};if(a.caller===selected||a.callee===selected)inspect(next);else visit(a.caller,next,true,"focus");openMarker(a);}});
      plot=proofCanvas(canvas,model,{select:id=>visit(id,null,false,mode),connection:a=>{visit(a.caller,a.callee==null?null:{caller:a.caller,callee:a.callee,line:a.line},false);openMarker(a);},inspect:e=>{remember();edge={caller:e.caller,callee:e.callee};sourceExpanded=false;plot.setSelected(selected,edge);render();sync();},peek:fi=>cache.get(fi),load:file,
        frame:(f,caption)=>{up.hidden=!f?.up;const text=f?.o>=0?model.g.name[f.o]:f?.l||caption||"";frameName.title=text;if(frameName.textContent!==text)frameName.textContent=text;}});
      status.textContent="Dependency index and graph layout by Andrew V. Sutherland";
      await notes();if(!disposed){render();sync();}
    })().catch(e=>{loading=null;error(e);});
    await loading;if(state&&plot&&!disposed)restore(state);
  }
  async function locate(module,isDirectory=false){
    await start();if(disposed||!plot)return;
    const path=module.replaceAll(".","/");
    if(isDirectory){
      remember();mode="map";selected=-1;edge=null;route=[];plot.setSelected(-1,null);plot.setMode("map");plot.fitDir(path);render();sync();return;
    }
    const fi=model.g.files.findIndex(f=>f.path===path);if(fi<0){error(Error("This file has no location in the proof index."));return;}
    const first=model.fileNodes[fi][0];
    if(first!==undefined)visit(first,null,false,"map");
    else {remember();mode="map";selected=-1;edge=null;route=[];plot.setSelected(-1,null);plot.setMode("map");render();sync();}
    plot.fitFile(fi);
  }
  return {start,locate,snapshot,anchor:()=>activeAnchor,summary:()=>({section:"Proof explorer",...snapshot(),name:model?.g.name[selected],
    line:activeAnchor?.line,file:activeAnchor?.path,passage:side.querySelector(".gx-code")?.innerText||"",text:side.innerText.slice(0,13500)}),destroy(){disposed=true;atlas.classList.remove("gx-expanded");window.removeEventListener("keydown",escape,true);document.removeEventListener("mira-notebook-saved",savedNotes);abort.abort();neighbors?.destroy();plot?.destroy();cache.clear();}};
}
