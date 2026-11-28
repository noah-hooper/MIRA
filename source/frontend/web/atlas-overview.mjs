import {mountProofExplorer} from "./grh-explorer.mjs";
import {atlasModel,moduleCanvas,groupFile,fields,fmt,bytes,pretty,terms} from "./atlas-map.mjs";
import {directoryGraph} from "./atlas-graph.mjs";
import {api} from "./desktop.mjs";
export function tag(type,text,cls){const n=document.createElement(type);if(text!=null)n.textContent=text;if(cls)n.className=cls;return n}
export function action(text,fn){const b=tag("button",text);b.type="button";b.onclick=fn;return b}
function fieldName(key){return fields.get(key)?.name||key}
function swatch(color){const s=tag("i",null,"field-dot");s.style.background=color;return s}
function projectData(stats,request,read,disposed){
 const fold=tag("details",null,"atlas-project-data"),body=tag("div"),note=tag("p");
 fold.append(tag("summary","Project data"),body);stats.after(fold);
 let serial=0;
 async function show(){const id=++serial;body.replaceChildren(note);note.textContent="Opening edition data…";
  try{const info=await request("walk-info",{walkRoot:0});if(disposed()||id!==serial)return;
   note.textContent=info.mode==="export"?"A matching Lean proof-term export is indexed for this edition.":"This edition includes its Lean source. You can also inspect dependencies recorded in its published proof-term export.";
   for(const [label,url] of [["Edition source",info.sourceURL],["Author’s guide",info.guideURL]])if(url){
    const link=tag("a",label);link.href=url;link.onclick=async e=>{e.preventDefault();try{await api("catalog/link",{url});}catch(err){note.textContent=err.message;}};body.append(link);
   }
   if(info.mode!=="export"){const load=action("Import matching Lean export",async()=>{load.disabled=true;
    try{const r=await request("walk-import");if(!disposed()&&!r.cancelled)await show();}catch(e){if(!disposed())note.textContent=e.message;}finally{load.disabled=false;}});
    body.append(load);return;}
   const input=tag("input"),matches=tag("div",null,"proof-candidates"),out=tag("div");
   input.type="search";input.placeholder="Find a declaration in the exported proof";input.setAttribute("aria-label",input.placeholder);body.append(input,matches,out);
   let ticket=0;
   async function detail(offset){const v=++ticket;try{const s=await request("walk-step",{walkRoot:0,offset});if(disposed()||v!==ticket)return;
     out.replaceChildren(tag("strong",s.name));if(s.module&&s.line)out.append(action("Open source",()=>read(s.module,s.line,true,"",true)));
     for(const [key,title] of [["refs","References in the proof term"],["types","References in the type"]]){
      const total=s[key+"Count"]||0;if(!total)continue;const list=tag("div",null,"proof-candidates");
      out.append(tag("h4",title+" · "+fmt(total)),list);
      function page(rows,offsetInList){for(const r of rows)list.append(action(r.name,()=>detail(r.offset)));const end=offsetInList+rows.length;
       if(end<total){const more=action("Show more",async()=>{try{const result=await request("walk-step",{walkRoot:0,offset,dir:key,walkPage:end});if(!disposed()&&v===ticket){more.remove();page(result[key],end);}}catch(e){note.textContent=e.message;}});list.append(more);}}
      page(s[key]||[],0);
     }}catch(e){if(!disposed()&&v===ticket)note.textContent=e.message;}}
   input.oninput=async()=>{const v=++ticket;matches.replaceChildren();out.replaceChildren();if(input.value.trim().length<2)return;
    try{const r=await request("walk-search",{walkRoot:0,search:input.value.trim()});if(disposed()||ticket!==v)return;
     for(const hit of r.rows||[])matches.append(action(hit.name,()=>detail(hit.offset)));}catch(e){if(!disposed()&&ticket===v)note.textContent=e.message;}};
  }catch(e){if(!disposed()&&id===serial)note.textContent=e.message;}
 }
 fold.ontoggle=()=>{if(fold.open&&!body.childElementCount)show();};
}
export function mountOverview(el,session,data,{read,request,fail,walk,resume,contextChanged,startingModule,sourceRead,refreshGraph,explorerTools}){
 const article=el("atlas-scroll").querySelector("article"),empty=article.cloneNode(true);
 const m=atlasModel(data);m.entry=session.entry;let filter=null,temporary=null,also="",query="",activeGroup=null,activeFile=null,activeEdge=null,edgeSerial=0,disposed=false;
 const original=session.repository==="https://github.com/1337isnot1337/riemann-hypothesis-solved";
 const isRh=original||!!session.edition;
 const nav=el("atlas-nav"),scroller=el("atlas-scroll"),stats=el("atlas-stats"),size=el("atlas-size"),colour=el("atlas-colour"),search=el("atlas-query"),results=el("atlas-results");
 const explorerSection=el("atlas-explorer");
 explorerSection.hidden=!session.edition;
 nav.querySelector('[data-section="explorer"]').hidden=!session.edition;
 const explorer=session.edition?mountProofExplorer(el("atlas-explorer-body"),{...explorerTools,edition:session.edition,changed:contextChanged}):null;
 const observer=explorer?new IntersectionObserver(entries=>{if(entries.some(e=>e.isIntersecting))explorer.start();},{root:scroller}):null;
 observer?.observe(explorerSection);
 function jump(id,auto=true){
  if(!el("atlas-drawer").hidden)el("atlas-dismiss").click();
  if(id==="explorer"&&auto)explorer?.start();
  const dest=el("atlas-"+id);scroller.scrollTop+=dest.getBoundingClientRect().top-scroller.getBoundingClientRect().top-15;mark(id);
  if(id==="areas"||id==="directories")refreshGraph?.(id);
 }
 function mark(id){for(const b of nav.querySelectorAll("[data-section]")){if(b.dataset.section===id)b.setAttribute("aria-current","page");else b.removeAttribute("aria-current")}contextChanged()}
 nav.onclick=e=>{const b=e.target.closest("[data-section]");if(b)jump(b.dataset.section)};
 function onScroll(){let selected="overview";for(const id of ["modules","areas","directories",...(explorer?["explorer"]:[])])if(el("atlas-"+id).getBoundingClientRect().top<scroller.getBoundingClientRect().top+95)selected=id;mark(selected);if(selected==="areas"||selected==="directories")refreshGraph?.(selected)}
 scroller.onscroll=onScroll;scroller.scrollTop=0;mark("overview");
 el("atlas-description").textContent="";
 const entry=el("atlas-entry"),main=isRh||m.byName.has("Main")?"Main":startingModule||session.entry;
 entry.replaceChildren(action(isRh?"Read the main theorem":"Read "+main,()=>walk(main,session.edition==="grh"?5:isRh?4:1,"theorem")),action("Read from beginning",()=>walk(m.leaves[data.Order[0]].full,1,"sequence")));
 if(explorer)entry.prepend(action("Explore proof",()=>jump("explorer")));
 const resumeButton=action("Resume reading",resume);resumeButton.id="atlas-resume";resumeButton.hidden=!session.position?.module;entry.append(resumeButton);
 if(original)entry.append(action("Read the statements",()=>read("Statements")));
 const n=m.leaves.length;
 function drawStats(){stats.replaceChildren();function stat(value,label){const row=tag("div");row.append(tag("dt",label),tag("dd",value));stats.append(row)}
 stat(fmt(n),"Lean modules");if(m.knownLines===n)stat(fmt(m.lines),session.edition?"Source lines including comments and blanks":"Source lines");if(m.knownDecl===n)stat(fmt(m.declarations),"Indexed declarations");if(m.knownSize===n)stat(bytes(m.size),"Source size");}
 drawStats();
 if(session.edition)projectData(stats,request,read,()=>disposed);
 size.replaceChildren();for(const [id,label,available] of [["b","Source bytes",m.knownSize===n],["l","Lines",m.knownLines===n],["decl","Declarations",m.knownDecl===n],["modules","Module count",true]])if(available)size.add(new Option(label,id));
 colour.value="field";colour.querySelector('option[value="dependents"]').disabled=!data.Known;search.value="";const countLabel=el("atlas-highlight"),clear=el("atlas-clear");
 function present(count,list){
  const f=filter;
  countLabel.textContent=f||query||also?fmt(count)+" matching modules"+(f?" · "+f.label:""):"";
  clear.hidden=!(filter||also||query);contextChanged();
  results.replaceChildren();
  if(query){for(const item of list){results.append(action(item.full,()=>{map.fit(item);read(item.full)}))}}
 }
 const map=moduleCanvas(el("atlas-map"),el("atlas-mini"),el("atlas-tooltip"),m,{read,summary:present,location:(dir,focus,selectedFile)=>{
 const nav=el("atlas-breadcrumb");nav.replaceChildren();const parents=[];for(let d=dir;d;d=d.parent)parents.unshift(d);
  for(const d of parents){const b=action(d.name||"Whole project",()=>focus(d));b.title=d.dir||session.title;nav.append(b)}
  if(selectedFile){
    const file=tag("strong",selectedFile.name+".lean","atlas-picked-file");file.title=selectedFile.full;file.setAttribute("aria-current","location");
    nav.append(file,action("Open file",()=>read(selectedFile.full,1,true,"",true)));
  }
  const children=dir.kids.filter(k=>k.kids).sort((a,b)=>a.name.localeCompare(b.name));if(!children.length)return;
  const picker=tag("select");picker.setAttribute("aria-label","Zoom to directory");picker.add(new Option("Open directory…",""));for(const k of children)picker.add(new Option(k.name,k.dir));
  picker.onchange=()=>{if(picker.value)focus(m.dirs.get(picker.value))};nav.append(picker);
 }});size.value=map.metric;
 let timer=0;
 function paint(preview=false){const f=preview?(temporary||filter):filter,term=query.toLowerCase();const test=(f||term||also)?n=>(!f||f.test(n))&&(!term||n.full.toLowerCase().includes(term))&&(!also||n.tags.includes(also)):null;
  map.highlight(test,!preview);
  if(preview)return;
  for(const b of el("atlas").querySelectorAll("[data-filter]"))b.setAttribute("aria-pressed",String(b.dataset.filter===filter?.key));}
 let hoverFrame=0;
 function preview(value){
   temporary=value;
   if(!hoverFrame)hoverFrame=requestAnimationFrame(()=>{hoverFrame=0;if(!disposed)paint(true)});
 }
 function pin(key,label,test,scroll=true){filter=filter?.key===key?null:{key,label,test};temporary=null;paint();if(scroll)jump("modules")}
 function bindHighlight(b,key,label,test,scroll){b.dataset.filter=key;b.setAttribute("aria-pressed","false");
  b.onpointerenter=()=>preview({key,label,test});b.onpointerleave=()=>preview(null);b.onclick=()=>pin(key,label,test,scroll)}
 const legend=el("atlas-legend");
 function drawLegend(){legend.replaceChildren();if(colour.value==="dependents"){legend.append(tag("span","Blue · fewer dependents"),tag("span","Amber · more dependents"));return}
  const choices=colour.value==="directory"?m.groups.filter(g=>g.count).map(g=>[g.name,g.count,g]):[...m.primary.entries()].sort((a,b)=>b[1]-a[1]);
  for(const [key,count,g] of choices.slice(0,12)){const b=action("",()=>{}),f=fields.get(key),label=g?pretty(g.name):fieldName(key);b.append(swatch(g?["#c28b36","#479f92","#9b72a3","#5687ba","#54794e","#cb714a","#936ba7","#967142","#6888ac","#ae9341","#759694","#b55762","#7e9860","#8b7065","#909cbb"][g.id%15]:f?.color),tag("span",label),tag("small",(100*count/n).toFixed(count/n<.1?1:0)+"%"));bindHighlight(b,"legend:"+key,label,g?x=>x.g===g.id:x=>x.field===key,false);legend.append(b)}
 }
 drawLegend();const topics=el("atlas-terms").querySelector("div");function drawTopics(){topics.replaceChildren();
 terms.forEach(([label],i)=>{if(m.topicCounts[i]){const b=action("",()=>{});b.append(tag("span",label),tag("small",fmt(m.topicCounts[i])));bindHighlight(b,"term:"+i,label,n=>!!(n.mask&(1<<i)),false);topics.append(b)}});
 el("atlas-terms").hidden=!topics.childElementCount;}drawTopics();
 size.onchange=()=>map.size(size.value);colour.onchange=()=>{map.color(colour.value);drawLegend();paint()};
 search.oninput=()=>{clearTimeout(timer);timer=setTimeout(()=>{query=search.value.trim();paint()},100)};
 el("atlas-in").onclick=()=>map.zoom(1.8);el("atlas-out").onclick=()=>map.zoom(1/1.8);el("atlas-fit").onclick=()=>map.fit(m.root);
 const overlap=el("atlas-overlap").querySelector("select");function drawAreas(){overlap.replaceChildren(new Option("Any field",""));
 const rows=[...m.counts].filter(([id])=>fields.has(id)).sort((a,b)=>b[1].count-a[1].count||fieldName(a[0]).localeCompare(fieldName(b[0])));
 for(const [id] of rows)overlap.add(new Option(fieldName(id),id));overlap.onchange=()=>{also=overlap.value;paint()};
 const table=tag("table"),thead=tag("thead"),thr=tag("tr"),tbody=tag("tbody");for(const s of ["Mathematical field","Modules","Share","Source lines"])thr.append(tag("th",s));thead.append(thr);table.append(thead,tbody);
 for(const [key,row] of rows){
  const tr=tag("tr"),td=tag("td"),f=fields.get(key),b=action("",()=>{});b.append(swatch(f.color),tag("strong",f.name));
  if(f.parent)b.append(tag("small",fieldName(f.parent)));td.append(b);const observed=Array.from(row.topics,(count,i)=>[count,terms[i][0]]).filter(x=>x[0]>0).sort((a,b)=>b[0]-a[0]).slice(0,3);if(observed.length)td.append(tag("small",observed.map(x=>x[1]).join(" · "),"area-topics"));const share=tag("td",(100*row.count/n).toFixed(1)+"%");share.style.setProperty("--share",100*row.count/n+"%");share.className="area-share";
  tr.append(td,tag("td",fmt(row.count)),share,tag("td",row.linesKnown===row.count?fmt(row.lines):"—"));bindHighlight(b,"field:"+key,fieldName(key),x=>x.tags.includes(key),true);tbody.append(tr);
 }
 el("atlas-fields").replaceChildren(table);overlap.value=also;}drawAreas();
 clear.onclick=()=>{query=also="";overlap.value=search.value="";temporary=filter=null;graph.clear();paint()};
 const detail=el("atlas-edge-files"),network=el("atlas-network");
 let graph;
 function nodeLabel(g){return g.name.split(".").at(-1)+(groupFile(m,g)?".lean":"/");}
 function closeDetail(){
   const former=activeGroup?.name;edgeSerial++;activeFile=activeGroup=activeEdge=null;detail.replaceChildren();graph.clear();preview(null);
   if(former)Array.from(network.querySelectorAll(".network-node")).find(n=>n.dataset.name===former)?.focus({preventScroll:true});
   contextChanged();
 }
 function detailHeader(type,title){
   const bar=tag("div",null,"connection-detail-head"),close=action("×",closeDetail);close.setAttribute("aria-label","Close connection details");
   bar.append(tag("small",type),close);detail.replaceChildren(bar,tag("h3",title));
 }
 function outline(label,rows,makeRow,open=true){
   const wrap=tag("details",null,"connection-outline"),list=tag("div");
   wrap.open=open;wrap.append(tag("summary",label+" ("+fmt(rows.length)+")"),list);
   let cursor=0;
   function page(){
     list.querySelector(".connection-more")?.remove();
     for(const row of rows.slice(cursor,cursor+16))list.append(makeRow(row));
     cursor+=16;if(cursor<rows.length){const more=action("Show more",page);more.className="connection-more";list.append(more);}
   }
   page();return wrap;
 }
 function locateOnMap(g,item){
   clearTimeout(timer);query=also="";search.value=overlap.value="";temporary=null;
   filter=null;
   jump("modules");map.fit(item||m.dirs.get(g.name));paint();
 }
 async function showGroup(g,item=groupFile(m,g)){
   const ticket=++edgeSerial;activeGroup=g;activeEdge=null;activeFile=item;graph.select(g.id);
   const dir=m.dirs.get(g.name),isFile=!!item;
   detailHeader(isFile?"Lean file":"Directory",isFile?item.name+".lean":nodeLabel(g));
   const path=tag("p",isFile?item.full:g.name,"connection-path");path.title="Lean module path";
   const meta=tag("p",isFile?(item.l>=0?fmt(item.l)+" lines":""):(fmt(g.count)+(g.count===1?" file":" files")+" · "+bytes(g.size)),"connection-meta");
   const actions=tag("div",null,"connection-actions");detail.append(path,meta,actions);
   if(isFile)actions.append(action("Open file",()=>read(item.full,1,true,"",true)));
   else if(dir?.kids.length&&!expanded.includes(g.name))actions.append(action("Expand directory",()=>regroup([...expanded,g.name])));
   actions.append(action("Show on module map",()=>locateOnMap(g,item)));
   if(explorer)actions.append(action("Show on source map",()=>{jump("explorer",false);explorer.locate(item?.full||g.name,!item).catch(fail);}));
   const contents=tag("div");detail.append(contents);
   if(!isFile){
     const members=m.leaves.filter(n=>n.g===g.id);
     contents.append(outline(expanded.includes(g.name)?"Files in this group":"Files",members,n=>action(n.full.replaceAll(".","/")+".lean",()=>showGroup(g,n)),members.length<=8));
   }
   const incident=(data.Links||[]).filter(e=>e.From===g.id||e.To===g.id);
   if(incident.length && (!item || groupFile(m,g)))detail.append(outline("Project import connections",incident,e=>{
     const out=e.From===g.id,target=m.groups[out?e.To:e.From];
     return action((out?"Imports ":"Imported by ")+nodeLabel(target)+" · "+fmt(e.Count),()=>showEdge(e));
   },!isFile));
   contextChanged();
   if(!item)return;
   contents.textContent="Loading declarations…";
   try{
     const file=await request("source",{module:item.full});if(disposed||ticket!==edgeSerial)return;
     sourceRead(item.full);path.textContent=file.file;path.title=file.file;
     const rows=(file.declarations||[]).filter(r=>r.name);
     const lineCount=file.source?file.source.split("\n").length-(file.source.endsWith("\n")?1:0):0;
     meta.textContent=fmt(lineCount)+(lineCount===1?" line":" lines");
     contents.replaceChildren();
     if(rows.length)contents.append(outline("Declarations",rows,r=>{
       const b=action("",()=>read(item.full,r.line,true,"",true));
       b.className="connection-decl";b.dataset.line=String(r.line);
       b.append(tag("small",r.kind),tag("span",r.name),tag("small","L"+r.line));return b;
     }));
     else contents.append(tag("p","No named declarations in this file.","connection-meta"));
     contextChanged();
   }catch(err){if(!disposed&&ticket===edgeSerial){contents.replaceChildren(tag("p",err.message),action("Retry",()=>showGroup(g,item)));}}
 }
 async function showEdge(e,offset=0){
   const ticket=++edgeSerial;activeEdge=e;activeFile=activeGroup=null;graph.clear();
   const from=m.groups[e.From],to=m.groups[e.To];detailHeader("Project imports",nodeLabel(from)+" → "+nodeLabel(to));
   try{const r=await request("edge-files",{from:from.name,to:to.name,offset});
     if(disposed||ticket!==edgeSerial||!r)return;
     detail.append(tag("p",fmt(r.total)+(r.total===1?" file import":" file imports")));
     for(const row of r.rows||[]){const line=tag("div",null,"import-pair");line.append(action(row.Module,()=>read(row.Module)),tag("span","imports"),action(row.Name,()=>read(row.Name)));detail.append(line);}
     if(offset>0)detail.append(action("Previous files",()=>showEdge(e,offset-30)));if(offset+30<r.total)detail.append(action("More files",()=>showEdge(e,offset+30)));
     contextChanged();
   }catch(err){if(!disposed&&ticket===edgeSerial)fail(err);}
 }
 function redrawGraph(){
   graph=directoryGraph(network,m,{highlight:id=>preview(id==null?null:{label:data.Groups[id],test:n=>n.g===id}),inspect:showGroup,edge:showEdge});
   const coverage=data.Known<n?"Import information is available for "+fmt(data.Known)+" of "+fmt(n)+" modules. ":"";
   const counts=graph.shown<(data.Links||[]).length?" Showing "+fmt(graph.shown)+" of "+fmt(data.Links.length)+" connections.":"";
   el("atlas-graph-caption").textContent=coverage+(graph.total?"Arrows point from each file or directory to what it imports. Select a file to see its declarations, or expand a directory to see its contents."+counts:
     data.Known===n?"Select a file to see its declarations or expand a directory. No imports cross these groups.":"");
   network.hidden=!m.groups.some(g=>g.count);
 }
 let expanded=[],regrouping=false;
 let scan;
 const coverage=tag("div",null,"atlas-coverage");el("atlas-graph-caption").after(coverage);
 function scanUI(){
  coverage.replaceChildren();if(!data.Unread?.length)return;
  coverage.append(action("Read imports from source",async()=>{
   if(scan)return;const ctrl=new AbortController();scan=ctrl;
   const note=tag("span"),cancel=action("Stop",()=>ctrl.abort());note.setAttribute("role","status");coverage.replaceChildren(note,cancel);
   const ids=data.Unread.slice();let count=0,failed=0;
   try{for(const i of ids){if(ctrl.signal.aborted||disposed)break;
    note.textContent="Reading imports · "+fmt(count)+" of "+fmt(ids.length);
    const module=m.leaves[i].full;try{await request("source",{module},ctrl.signal);if(!disposed){sourceRead(module);count++;}}
    catch(e){if(ctrl.signal.aborted)break;failed++;if(failed>=3)break;}
   }}finally{scan=null;if(!disposed){await refreshGraph();scanUI();if(failed)coverage.append(tag("span","Some source files could not be read."));}}
  }));
 }
 scanUI();
 async function regroup(dirs){
  if(regrouping || disposed)return;
  regrouping=true;
  const tools=el("atlas-graph-tools"),network=el("atlas-network");
  tools.inert=network.inert=detail.inert=true;network.setAttribute("aria-busy","true");
  try{
   const res=await request("graph",{dirs});if(disposed)return;
   edgeSerial++;activeFile=activeEdge=activeGroup=null;expanded=res.ExpandedDirs||[];data.Groups=res.Groups;data.Links=res.Links;
   const ids=new Map(res.Groups.map((s,i)=>[s,i])),directoryIds=new Map();
   function group(dir){
    if(!dir)return -1;
    if(ids.has(dir))return ids.get(dir);
    if(!directoryIds.has(dir)){const i=dir.lastIndexOf(".");directoryIds.set(dir,i<0?-1:group(dir.slice(0,i)));}
    return directoryIds.get(dir);
   }
   m.groups=res.Groups.map((name,id)=>({name,id,fields:new Map(),count:0,size:0}));
   for(const n of m.leaves){
    n.g=ids.get(n.full)??group(n.parent.dir);const g=m.groups[n.g];
    if(g){g.count++;g.size+=Math.max(0,n.b);g.fields.set(n.field,(g.fields.get(n.field)||0)+1);}
   }
   detail.replaceChildren();tools.replaceChildren();
   for(const dir of expanded)tools.append(action("Collapse "+pretty(dir),()=>regroup(expanded.filter(d=>d!==dir && !d.startsWith(dir+".")))));
   if(expanded.length>1)tools.append(action("Collapse all",()=>regroup([])));
   temporary=filter=null;drawLegend();paint();redrawGraph();contextChanged();
  }catch(err){if(!disposed)fail(err);}
  finally{regrouping=false;tools.inert=network.inert=detail.inert=false;network.removeAttribute("aria-busy");}
 }
 redrawGraph();detail.replaceChildren();
 async function updateFacts(next){
  if(disposed)return;
  const groupName=activeGroup?.name,fileName=activeFile?.full,edgeNames=activeEdge&&[data.Groups[activeEdge.From],data.Groups[activeEdge.To]];
  const fresh=atlasModel(next);Object.assign(data,next);
  for(const item of fresh.leaves){const n=m.byName.get(item.full);for(const k of ["field","tags","mask","b","l","decl","incoming","g"])n[k]=item[k];}
  for(const k of ["counts","primary","groups","topicCounts","knownSize","knownLines","knownDecl","lines","size","declarations"])m[k]=fresh[k];
  data.Unread=next.Unread||[];colour.querySelector('option[value="dependents"]').disabled=!data.Known;
  drawStats();drawAreas();drawTopics();drawLegend();if(!scan)scanUI();
  if(expanded.length)await regroup(expanded);else {edgeSerial++;activeFile=activeEdge=activeGroup=null;detail.replaceChildren();redrawGraph();paint();}
  if(disposed||activeGroup||activeEdge)return;
  if(groupName){const g=m.groups.find(g=>g.name===groupName&&g.count);if(g)await showGroup(g,m.byName.get(fileName)||groupFile(m,g));}
  else if(edgeNames){const e=data.Links?.find(e=>data.Groups[e.From]===edgeNames[0]&&data.Groups[e.To]===edgeNames[1]);if(e)await showEdge(e);}
 }
 return {model:m,jump,updateFacts,activeAnchor:()=>nav.querySelector("[aria-current]")?.dataset.section==="explorer"?explorer?.anchor():null,summary(){const section=nav.querySelector("[aria-current]")?.textContent||"Overview";
 if(section==="Proof explorer"&&explorer)return explorer.summary();
 const detailText=section==="Connection Graph"?(detail.innerText||[el("atlas-graph-caption").innerText,"Directories: "+data.Groups.join(", "),...(data.Links||[]).slice(0,20).map(e=>data.Groups[e.From]+" imports "+data.Groups[e.To]+" ("+fmt(e.Count)+")")].join("\n")):section==="Areas of mathematics"?el("atlas-fields").innerText:section==="Module map"?[el("atlas-breadcrumb").innerText,el("atlas-highlight").textContent,el("atlas-results").textContent].join(" "):el("atlas-stats").innerText;
 const edge=activeEdge&&[data.Groups[activeEdge.From],data.Groups[activeEdge.To]];
 return {section,text:detailText.slice(0,11000),expanded,edge,group:activeGroup?.name,graphFile:activeFile?.full,query:search.value,filterKey:filter?.key,...map.place()}},
 async restore(s){
  jump(({Overview:"overview","Module map":"modules","Areas of mathematics":"areas","Connection Graph":"directories","Proof explorer":"explorer"})[s.section]||"overview",false);
  if(s.section==="Proof explorer"&&explorer)await explorer.start(s);
  else if(s.section==="Connection Graph"){
   const dirs=Array.isArray(s.expanded)?s.expanded:s.expanded?[s.expanded]:[];
   if(JSON.stringify(dirs)!==JSON.stringify(expanded))await regroup(dirs);
   if(s.edge){const connection=data.Links.find(e=>data.Groups[e.From]===s.edge[0]&&data.Groups[e.To]===s.edge[1]);if(connection)await showEdge(connection)}
   else if(s.group){const g=m.groups.find(g=>g.name===s.group&&g.count);if(g)await showGroup(g,m.byName.get(s.graphFile)||groupFile(m,g));}
  }else if(s.section==="Module map"){if(s.mapFile&&m.byName.has(s.mapFile))map.fit(m.byName.get(s.mapFile));else if(m.dirs.has(s.dir))map.fit(m.dirs.get(s.dir));if(s.query!==undefined){search.value=s.query;search.oninput()}if(s.filterKey&&s.filterKey!==filter?.key)Array.from(el("atlas").querySelectorAll("[data-filter]")).find(b=>b.dataset.filter===s.filterKey)?.click()}
 },select(module){map.select(m.byName.get(module))},destroy(){disposed=true;observer?.disconnect();explorer?.destroy();scan?.abort();cancelAnimationFrame(hoverFrame);clearTimeout(timer);map.destroy();scroller.onscroll=null;nav.onclick=null;article.replaceWith(empty);const mini=el("atlas-mini");mini.replaceWith(mini.cloneNode(false))}};
}
