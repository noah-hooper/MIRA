import {mountFilePicker} from "./reader-files.mjs";
import {mountOverview} from "./atlas-overview.mjs";
import {areaNames} from "./subject-tabs.mjs";
import {api,sendOnExit} from "./desktop.mjs";
import {createReaderEditor} from "./editor.mjs";
import {publishedGuide} from "./publications.mjs";
import {guideFor} from "./library-projects.mjs";
import {proofRevision} from "./grh-model.mjs";

const shortGRH="https://github.com/lsernau/grh-lean";
const riemann="https://github.com/1337isnot1337/riemann-hypothesis-solved";
const mathlib="https://github.com/leanprover-community/mathlib4";
const number=n=>(n||0).toLocaleString();
const leaf=s=>s.split(".").at(-1);
function node(tag,text,cls){const n=document.createElement(tag);if(text!=null)n.textContent=text;if(cls)n.className=cls;return n;}
function button(label,run){const b=node("button",label);b.type="button";b.onclick=run;return b;}
export function mountProjectReader({el,current,openLocal,openCatalog,openProof,openPublication,bookmark,explorerBridge}){
  const dialog=el("atlas"),status=el("atlas-status"),inspect=el("atlas-inspect"),selector=el("atlas-project"),drawer=el("atlas-drawer");
  let focusRegion="overview";let session,origin,opened,editor,history=[],generation=0,readSerial=0,inspectSerial=0,scope,readAbort,recordAbort,overview,last={},order=[],orderIndex=new Map(),pathMode="",start="",checkpoint=null,checkpointTimer=0,writes=Promise.resolve(),location=null,readingPath=[];
  let unread=new Set(),factsChanged=false,refreshing=false;
  let excursion=null;
  function editorChanged(){
    const here=current(),a=excursion?.anchor;
    const same=!!a&&here.edition===excursion.edition&&here.editionFile===a.path;
    el("gx-editor-actions").hidden=!excursion&&!here.edition;
    el("gx-return").hidden=!excursion;
    el("gx-show-cursor").hidden=!here.edition;
    el("gx-editor-note").hidden=!same;
    el("gx-editor-note").textContent="Add to Notebook";
    el("gx-editor-location").textContent=same?a.path+" · L"+a.line:"";
  }
  const editionArgs=edition=>({repository:shortGRH,revision:proofRevision,edition});
  async function returnExplorer(){
    if(!excursion||!await explorerBridge.exitNotebook())return;
    const saved=excursion;
    await open({...editionArgs(saved.edition),explore:saved.state});
    if(session?.edition===saved.edition){excursion=null;editorChanged();}
  }
  el("gx-return").onclick=returnExplorer;
  el("gx-editor-note").onclick=async()=>{if(excursion)await explorerBridge.notebook({...excursion,attach:true});};
  el("gx-show-cursor").onclick=async()=>{
    const here=current();if(!here.edition||!await explorerBridge.exitNotebook())return;
    await open({...editionArgs(here.edition),explore:{anchor:{path:here.editionFile,line:here.line},mode:"graph"}});
  };
  async function leaveFor(info,notebook=false){
    if(notebook){await explorerBridge.notebook({...info,dock:true});return;}
    if(!await explorerBridge.exitNotebook())return;
    const opened=await explorerBridge.editor(info);
    if(!opened)return;
    excursion=info;close();editorChanged();
    if(!notebook)el("gx-return").focus({preventScroll:true});
  }
  function sourceRead(module){if(unread.delete(module))factsChanged=true;}
  function readingOrder(data){
    order=data.Order.map(i=>overview.model.leaves[i].full);
    orderIndex=new Map(order.map((n,i)=>[n,i]));files.setOrder(order,orderIndex);
    unread=new Set((data.Unread||[]).map(i=>overview.model.leaves[i].full));
    session.complete=data.Known===order.length&&!data.Cyclic;
  }
  async function refreshGraph(){
    if(!factsChanged||refreshing||!overview)return;
    const g=generation;factsChanged=false;refreshing=true;
    try{const data=await request("atlas");if(alive(g)){readingOrder(data);await overview.updateFacts(data);controls();}}
    catch(e){if(alive(g)){factsChanged=true;tell(e);}}
    finally{if(alive(g))refreshing=false;}
  }
  function changed(){dialog.dispatchEvent(new CustomEvent("page-context",{bubbles:true}));}
  const tell=error=>{status.textContent=error.message||String(error);};
  const request=(action,args={},signal=scope?.signal)=>api("reader",{doc:origin.doc,id:session?.id,action,...args},signal);
  const files = mountFilePicker({el,request:(action,args)=>{
    if(action!=="set-star"){const payload={action,doc:origin.doc,id:session.id,...args},signal=scope.signal;return writes.then(()=>api("reader",payload,signal));}
    const payload={action,doc:origin.doc,id:session.id,...args};
    const save=writes.then(()=>api("reader",payload));writes=save.catch(()=>{});return save;
  },current:()=>opened?.module,fail:tell,visit:name=>{
    const mode=session?.position?.module?"detour":"sequence";
    read(name,1,true,"",true,mode);
  }});
  const alive=g=>!dialog.hidden&&g===generation;
  for(const type of ["pointerdown","focusin"]){dialog.addEventListener(type,e=>{
   if(drawer.contains(e.target))focusRegion="file";else if(el("atlas-scroll").contains(e.target)||el("atlas-nav").contains(e.target))focusRegion="overview";changed();
  },true)}
  function hideDrawer(){files.close();focusRegion="overview";dialog.classList.remove("reading-proof");flush();pathMode="";location=null;readingPath=[];readSerial++;inspectSerial++;readAbort?.abort();editor?.destroy();editor=null;opened=null;history=[];drawer.hidden=true;dialog.classList.remove("has-module");el("atlas-outline").replaceChildren();inspect.replaceChildren();changed();}
  function release(){
    scope?.abort();recordAbort?.abort();recordAbort=null;hideDrawer();overview?.destroy();overview=null;
    if(session&&origin){const closing={doc:origin.doc,id:session.id,action:"close"};writes=writes.then(()=>api("reader",closing)).catch(()=>{});}order=[];orderIndex=new Map();
    files.setOrder(order,orderIndex);unread.clear();factsChanged=refreshing=false;session=null;generation++;
  }
  async function close(){
    if(!el("atlas-note-dock").hidden && !await explorerBridge.exitNotebook())return;
    release();dialog.hidden=true;document.body.classList.remove("exploring-project");el("atlas-open").setAttribute("aria-pressed","false");el("atlas-open").focus();
  }
  function setNav(){
    el("atlas-bookmark").hidden=!opened || !!opened.pack || !(opened.external?opened.dependencyRevision:session?.repository && session.revision);
    el("atlas-verso").hidden=!opened||!!opened.pack||!publishedGuide(readingRepository());
    el("atlas-back").disabled=!history.length;el("atlas-record").disabled=!current().preview;
    el("atlas-edit").textContent=session?.repository && !(session.repository===mathlib && session.revision===current().bundledRevision)?"Open as project":"Open in editor";
    el("atlas-edit").hidden=!opened||!!opened.pack||opened.external||!session||!!session.repository && session.repository!=="https://github.com/leanprover-community/mathlib4" && !origin.catalog;
  }
  function readingRepository(){return opened?.external?mathlib:session?.repository||session?.guideRepository;}
  function reset(){
    release();scope=new AbortController();origin={...current()};const menu=el("open-menu");if(menu)menu.open=false;
    for(const id of ["proof-browser","connections"])if(el(id).open)el(id).close();
    dialog.hidden=false;document.body.classList.add("exploring-project");el("atlas-open").setAttribute("aria-pressed","true");dialog.classList.add("loading-atlas");
    for(const id of ["atlas-entry","atlas-stats","atlas-fields","atlas-network","atlas-edge-files","atlas-highlight","atlas-results","atlas-legend"])el(id).replaceChildren();
    el("atlas-description").textContent="";el("atlas-clear").hidden=true;el("atlas-stop").hidden=true;el("atlas-title").textContent="Opening project…";setNav();
  }
  async function open(args={}){
    if(!await explorerBridge.exitNotebook())return;
    if(!args.repository&&!Object.keys(args).length&&current().edition)args=editionArgs(current().edition);
    const folder=args.repository?.match(/^https:\/\/github\.com\/lsernau\/grh-lean\/tree\/(?:main|72fead102f663d5c7a407964a13dc0cf9d977207)\/(grh|grh-compact)\/?$/i);
    if(folder)args={...args,repository:shortGRH,edition:folder[1].toLowerCase()};
    if(args.repository===shortGRH&&!args.edition)args={...args,edition:args.file?.startsWith("grh-compact/")||args.module?.startsWith("grh-compact.src.")?"grh-compact":"grh"};
    reset();const g=generation,openingDoc=origin.doc;origin.catalog=!!args.catalog;last={...args};delete last.name;delete last.file;delete last.line;delete last.explore;
    selector.querySelector('[value="remote"]')?.remove();
    el("atlas-repository").hidden=true;
    if(args.repository&&args.repository!==riemann&&args.repository!==shortGRH&&args.repository!==mathlib){selector.add(new Option(args.repository.split("/").at(-1),"remote"))}
    selector.value=selectedProject(args);
    status.textContent="Opening project index…";el("atlas-stop").hidden=false;
    try{
      await writes;if(!alive(g))return;
      const res=await request("open",{source:origin.source,repository:args.repository,revision:args.revision,edition:args.edition,file:args.file,preferInstalled:args.preferInstalled,module:args.module,title:args.title});
      if(!alive(g)){api("reader",{action:"close",doc:openingDoc,id:res.id}).catch(()=>{});return}
      session=res;excursion=null;editorChanged();selector.title=res.title;el("atlas-reader-title").textContent=res.title;el("atlas-title").textContent=res.title;
      if(!res.repository) api("verso/options",{doc:origin.doc},scope.signal).then(info=>{
        if(session===res){res.guideRepository=info.repository;setNav();}
      }).catch(()=>{});
      const data=await request("atlas");if(!alive(g))return;
      dialog.classList.remove("loading-atlas");
      const suggested=args.module||guideFor({repository:res.repository,edition:res.edition})?.module||res.entry;
      overview=mountOverview(el,session,data,{read,request,fail:tell,walk,resume,contextChanged:changed,startingModule:suggested,sourceRead,refreshGraph,
        explorerTools:{current,openEditor:info=>leaveFor(info),openNotebook:info=>leaveFor(info,true),
            switchEdition:(edition,query,maximized,mode)=>open({...editionArgs(edition),explore:{query,maximized,mode}})}});
      readingOrder(data);
      el("atlas-rename").onclick=()=>{el("atlas-title-form").hidden=false;el("atlas-name").value=session.title;el("atlas-name").focus()};
      el("atlas-cancel-name").onclick=()=>el("atlas-title-form").hidden=true;
      el("atlas-title-form").hidden=true;el("atlas-title-form").onsubmit=async e=>{e.preventDefault();const title=el("atlas-name").value.trim();if(!title)return;
       try{await request("rename",{title});if(alive(g)){session.title=title;el("atlas-reader-title").textContent=title;el("atlas-title").textContent=title;el("atlas-title-form").hidden=true;changed()}}catch(err){if(alive(g))tell(err)}};
      setNav();changed();
      status.textContent=number(res.count)+" modules"+(res.revision?" · "+res.revision.slice(0,12):"");
      if(args.explore&&session.edition)await overview.restore({...args.explore,section:"Proof explorer"});
      else if(args.name||args.file||args.line||args.active)await read(res.entry,args.line||1,false,args.name,Boolean(args.name||args.file||args.line)&&!args.active,args.active?"active":"branch");
    }catch(e){if(alive(g)&&!scope.signal.aborted){el("atlas-title").textContent="Project unavailable";tell(e)}}
    finally{if(alive(g))el("atlas-stop").hidden=true}
  }
  function controls(){
   const enabled=!!opened&&!opened.pack, i=orderIndex.get(opened?.module);
   el("atlas-steps").hidden=!enabled;el("atlas-file-toggle").disabled=i==null;
   el("atlas-prev-file").disabled=i==null||i===0;
   el("atlas-next-file").disabled=i==null||i+1>=order.length;
   el("atlas-next-decl").disabled=!opened?.declarations?.some(x=>x.name&&x.line>(location?.line||1));
   el("atlas-resume-step").hidden=!session?.position?.module||pathMode==="sequence";
   el("atlas-progress").textContent=i==null?"":("File "+number(i+1)+" of "+number(order.length)+(session.complete?" · Prerequisites first":" · Indexed order"));
  }
  function flush(){
   clearTimeout(checkpointTimer);if(!checkpoint)return;
   const saved=checkpoint;checkpoint=null;writes=writes.then(()=>api("reader",saved)).catch(e=>{if(session?.id===saved.id)tell(e)});
  }
  function schedule(line){
   if(!opened||!session||!orderIndex.has(opened.module))return;
   session.position={module:opened.module,line};el("atlas-resume").hidden=false;
   checkpoint={action:"position",doc:origin.doc,id:session.id,module:opened.module,offset:line};
   clearTimeout(checkpointTimer);checkpointTimer=setTimeout(flush,240);
  }
  function walk(module,line=1,mode="sequence"){
   if(mode==="sequence")history=[];
   start=mode==="theorem"?(session.repository===riemann&&module==="Main"?"Main.riemannHypothesis":module):"";return read(module,line,false,"",true,mode);
  }
  function resume(){const p=session?.position;if(p?.module)return walk(p.module,p.line)}
  for(const [id,step] of [["atlas-next-file",1],["atlas-prev-file",-1]])el(id).onclick=()=>{
   const next=order[(orderIndex.get(opened?.module)??-1)+step];if(next){if(pathMode==="detour")read(next,1,true,"",true,"detour");else walk(next);}
  };
  el("atlas-next-decl").onclick=()=>{const next=opened?.declarations.find(x=>x.name&&x.line>(location?.line||1));if(next)jumpLine(next.line)};
  el("atlas-resume-step").onclick=resume;
  window.addEventListener("pagehide",()=>{if(checkpoint){clearTimeout(checkpointTimer);sendOnExit("reader",checkpoint);checkpoint=null}});
  function chatContext(){
   if(dialog.hidden||!session)return null;
   const at=location?.line||1,f=focusRegion==="file"?opened:null,g=generation,place=overview?.summary()||{section:"Overview",text:""};
   const decl=f?.declarations?.findLast(x=>x.name&&x.line<=at);
   const proofStep=!f&&place.section==="Proof explorer"&&place.line;
   const range=f?session.title+" › "+(decl?.name||f.file.split("/").at(-1))+" · L"+at:session.title+" › "+place.section+(proofStep?" · "+place.name+" · L"+place.line:place.section==="Connection Graph"&&place.edge?" · "+place.edge.join(" → "):"");
   const bookmark={...last},module=f?.module,sess=session.id,doc=origin.doc,title=session.title,key=session.projectKey;
   const trail=readingPath.slice(),starter=start,position=session.position;
   const context={repository:session.repository,...(session.edition?{chatKey:"project:"+key}:{}),chatTitle:title,page:true,scope:"file",doc,file:f?.file||(proofStep&&place.file)||title,range,anchor:range,first:proofStep?place.line:at,last:proofStep?(place.end||place.line):at,passage:place.passage||"",nearby:"",exact:false,
    revisit:async()=>{if(dialog.hidden||session?.id!==sess){if(!bookmark.repository&&current().doc!==doc&&(await api("reader",{action:"project-key",doc:current().doc}))!==key)throw Error("Reopen the original project to return to this passage.");await open(bookmark)}
      if(module)await read(module,at,true,"",true);else {hideDrawer();await overview?.restore(place)}},
    async collect(question,signal){
      const text=f?.lines||[],next=f?.declarations?.find(x=>x.name&&x.line>(decl?.line||at));
      const passage=place.passage||text.slice(Math.max(0,at-5),at+5).join("\n");
      const excerpt=text.slice(Math.max(0,(decl?.line||at)-1),Math.min(next?.line-1||text.length,(decl?.line||at)+110)).join("\n").slice(0,13000);
      const recorded=f?.states?.get(at);let notes=["Project: "+title,range,place.text,starter&&"Starting theorem module: "+starter,trail.length&&"Reading path: "+trail.join(" → "),position?.module&&"Sequential reading place: "+position.module,
       f&&(recorded?"Goals recorded by Lean.":"Source reading; no recorded goals at this line."),excerpt,
       f?.declarations?.length&&"Declarations in this file: "+f.declarations.filter(x=>x.name).map(x=>x.name+" (L"+x.line+")").slice(0,100).join(", "),f?.imports?.length&&"Imports: "+f.imports.slice(0,50).join(", ")].filter(Boolean);
      if(f){const fileText=f.source||"";notes.push(fileText.length<=18000?fileText:text.slice(Math.max(0,at-65),at+65).join("\n"))}
      if(f&&!f.pack&&alive(g)&&question){const terms=question.match(/[\p{L}_][\p{L}\p{N}_'.]*\b/gu)||[];
       for(const name of [...new Set(terms.filter(t=>t.includes("_")||t.includes(".")||/[a-z][A-Z]/.test(t)))].slice(0,2)){
        try {const hits=await request("lookup",{module:f.module,name},signal);const hit=hits?.[0];if(!hit||hit.Module===f.module)continue;
        const other=await request("source",{module:hit.Module},signal);if(other)notes.push(hit.Module+" L"+hit.Line+"\n"+other.source.split("\n").slice(hit.Line-1,hit.Line+18).join("\n"))}catch(err){if(signal?.aborted)throw err}
       }}
      return {...context,passage,nearby:excerpt.slice(0,3500),readings:notes.join("\n\n").slice(0,38000),before:recorded?.Before,after:recorded?.After};
    }};
   return context;
  }
  function selectedProject(args){return args.repository===shortGRH?(args.edition||"grh"):args.repository===riemann?"riemann":args.repository===mathlib?"mathlib":args.repository?"remote":"local";}
  selector.onchange=()=>{
    if(selector.value==="choose"){el("atlas-repository").hidden=false;el("atlas-address").focus();return;}
    open(["grh","grh-compact"].includes(selector.value)?{repository:shortGRH,edition:selector.value}:selector.value==="riemann"?{repository:riemann}:selector.value==="mathlib"?{repository:mathlib,catalog:true}:selector.value==="remote"?last:{});
  };
  el("atlas-repo-cancel").onclick=()=>{el("atlas-repository").hidden=true;selector.value=selectedProject(last);selector.focus();};
  el("atlas-repository").onsubmit=e=>{e.preventDefault();const repository=el("atlas-address").value.trim().replace(/\/+$/,"");if(repository)open({repository});};
  function sourceTab(show){
   el("atlas-reading").hidden=!show;el("atlas-outline").hidden=show;el("atlas-show-source").setAttribute("aria-pressed",String(show));el("atlas-show-overview").setAttribute("aria-pressed",String(!show));
   if(show)editor?.requestMeasure();
  }
  function jumpLine(line){if(!editor)return;dialog.classList.add("reading-proof");sourceTab(true);const pos=editor.state.doc.line(Math.max(1,Math.min(line,editor.state.doc.lines))).from;editor.dispatch({selection:{anchor:pos},scrollIntoView:true});editor.focus()}
  el("atlas-show-source").onclick=()=>{dialog.classList.add("reading-proof");sourceTab(true)};el("atlas-show-overview").onclick=()=>sourceTab(false);
  el("atlas-dismiss").onclick=hideDrawer;el("atlas-close").onclick=close;
  document.addEventListener("keydown",e=>{if(e.defaultPrevented||e.key!=="Escape"||dialog.hidden||e.target.closest?.("#notebook,#chat-dock,#blueprint-panel")||document.querySelector("dialog[open]"))return;e.preventDefault();if(!drawer.hidden)hideDrawer();else close()});
  for(const id of ["toggle-project","library-open","open-notebook","new-file","new-project","open-file","open-project","menu-starter","find-proof","open-bookmarks","menu-books"]){
    el(id)?.addEventListener("click",e=>{if(dialog.hidden)return;
      if(id==="open-notebook"&&session?.edition){
        e.stopImmediatePropagation();const place=overview?.summary();leaveFor({edition:session.edition,state:place?.section==="Proof explorer"?place:{},anchor:null},true).catch(tell);
      }else close();
    },{capture:true});
  }
  async function followName(word,ticket){
   try{
    const hits=await request("lookup",{name:word,module:opened.module});if(ticket!==inspectSerial)return;
    if(!hits?.length){inspect.append(node("p","No indexed declaration for "+word+"."));return}
    if(hits.length===1){await read(hits[0].Module,hits[0].Line,true,hits[0].Name,true);return}
    inspect.querySelector(".atlas-hits")?.remove();const list=node("div",null,"atlas-hits");list.append(node("small","Matching declarations"));
    for(const h of hits)list.append(button(h.Module+" · "+h.Name+" · line "+h.Line,()=>read(h.Module,h.Line,true,h.Name,true)));inspect.append(list);
    }catch(e){if(ticket===inspectSerial)tell(e)}
  }
  function inspectLine(line,word){
    const ticket=++inspectSerial;inspect.replaceChildren();if(!opened)return;
    location={line,word};if(pathMode==="sequence")schedule(line);controls();changed();
    if(opened.pack){
      const state=opened.states.get(line);
      if(!state){inspect.append(node("p","No goals recorded on line "+line+"."));return;}
      for(const k of ["Before","After"]){inspect.append(node("small",k+" line "+line),node("pre",state[k].Text??state[k].text));}return;
    }
    const rows=opened.declarations||[],row=rows.findLast(x=>x.name&&x.line<=line);
    if(row){inspect.append(node("small",row.kind+" · line "+row.line),node("strong",row.name));const start=row.line-1, end=(rows.find(x=>x.name&&x.line>row.line)?.line||opened.lines.length+1)-1;
      const excerpt=opened.lines.slice(start,Math.min(start+12,end)).join("\n").split(/\s+:=|\s+where\b/)[0].trim();if(excerpt)inspect.append(node("pre",excerpt));if(row.title!==row.name)inspect.append(node("p",row.title));
      if(!opened.external && (!session.repository||origin.catalog||session.repository.endsWith("/leanprover-community/mathlib4")) && ["theorem","lemma","def"].includes(row.kind)){
        inspect.append(button("Proof dependencies",()=>{const q={repository:session.repository,revision:session.revision,module:opened.module,file:opened.file,name:row.name,line:row.line};close();openProof(q);}));
      }}
    if(/^(?:theorem|lemma|def|abbrev|import|namespace|end|by|exact|apply|have|let|fun|where|structure|inductive|class|open|public|private|noncomputable)$/.test(word)){
      const alias=opened.lines[line-1]?.match(/:=\s*([\p{L}_][\p{L}\p{N}_'.!?]*)\s*(?:--.*)?$/u)?.[1];
      word=alias && alias!=="by"?alias:"";
    }
    if(word){
      const target=opened.links?.[word];if(target)inspect.append(button("Read "+target,()=>read(target)));
      else inspect.append(button("Find declaration of "+word,()=>followName(word,ticket)));
    }
    const details=node("details");details.append(node("summary","Imports & mathematical areas"));
    for(const n of opened.imports||[]){const t=opened.links[n];details.append(t?button(n,()=>read(t)):node("small",n+" · external dependency"));}
    for(const [id,evidence] of Object.entries(opened.evidence||{})){details.append(node("p",(areaNames.get(id)||id)+" — "+evidence.join(", ")));}
    inspect.append(details);
  }
  function showSource(file,line,show=false){
    drawer.hidden=false;focusRegion="file";dialog.classList.add("has-module");el("atlas-show-overview").hidden=!!file.pack;
    const outline=el("atlas-outline");outline.replaceChildren();const meta=el("atlas-module-summary");meta.replaceChildren();overview?.select(file.module);
    const declarations=(file.declarations||[]).filter(r=>r.name);
    meta.append(node("p",file.file),node("small",file.pack?"Recorded from Lean":number(declarations.length)+" declarations · "+number((file.imports||[]).length)+" imports"));
    if(!file.pack){outline.append(node("h3","Declarations"));if(!declarations.length)outline.append(node("p","No named declarations indexed in this file."));
     const lines=file.source.split("\n");let count=0;const list=node("div");outline.append(list);const more=button("More declarations",draw);
     function draw(){for(const r of declarations.slice(count,count+40)){const b=button(r.name,()=>jumpLine(r.line)),head=node("div",null,"reader-declaration");head.append(b);list.append(head,node("pre",lines.slice(r.line-1,r.line+2).join("\n").split(/\s+:=/)[0].slice(0,420)));}count+=40;more.hidden=count>=declarations.length;}
     draw();outline.append(more);
     if(file.imports?.length){outline.append(node("h3","Direct imports"));for(const imp of file.imports){const target=file.links[imp];outline.append(target?button(imp,()=>read(target)):node("p",imp));}}
    }
    sourceTab(show||!!file.pack);
    editor?.destroy();file.lines=file.source.split("\n");opened=file;el("atlas-file").textContent=file.file.split("/").at(-1);el("atlas-file").title=file.file;
    el("atlas-mode").textContent=file.pack?"Recorded · line boundaries":"Source only";el("atlas-source").replaceChildren();
    el("atlas-inspector-label").textContent=file.pack?el("atlas-file").textContent:"Module";
    editor=createReaderEditor(el("atlas-source"),file.source,line,inspectLine);setNav();controls();changed();
    if(!file.pack){const owner=editor;owner.scrollDOM.addEventListener("scroll",()=>{if(owner!==editor||pathMode!=="sequence"||el("atlas-reading").hidden)return;
     const y=owner.scrollDOM.getBoundingClientRect().top+4;const pos=owner.posAtCoords({x:owner.contentDOM.getBoundingClientRect().left+5,y},false);
     if(pos!=null){const top=owner.state.doc.lineAt(pos).number;const here=location?.line||1;if(Math.abs(top-here)>8)schedule(top)}
    },{passive:true})}
  }
  async function read(module,line=1,remember=true,name="",show=false,mode="branch"){
    files.close();if(mode==="branch"&&pathMode==="detour")mode="detour";
    if(!session||!module)return;
    const serial=++readSerial;readAbort?.abort();const ctrl=new AbortController();readAbort=ctrl;
    status.textContent="Reading "+module+"…";
    try{const file=await request("source",{module},ctrl.signal);if(dialog.hidden||serial!==readSerial)return;
      sourceRead(module);
      if(pathMode==="sequence")flush();
      if(remember&&opened&&!opened.pack)history.push({module:opened.module,line:editor.state.doc.lineAt(editor.state.selection.main.head).number,mode:pathMode,show:!el("atlas-reading").hidden});
      if(name)line=file.declarations.find(d=>d.name===name)?.line||line;
      dialog.classList.toggle("reading-proof",mode!=="active"&&(show||mode!=="branch"||line>1||Boolean(name)));pathMode=mode;if(!remember&&mode!=="branch")readingPath=[];
      if(readingPath.at(-1)!==module)readingPath=[...readingPath.slice(-11),module];
      showSource(file,line,mode!=="active"&&(show||line>1||!!name));status.textContent=file.external?"Mathlib · "+file.dependencyRevision.slice(0,12)+" · Read-only":number(session.count)+" modules"+(session.revision?" · "+session.revision.slice(0,12):"")+" · Read-only";

    }catch(e){if(!ctrl.signal.aborted&&serial===readSerial)tell(e);}
  }
  async function recording(file){
    if(!file)return;const ticket=generation;
    try{
      if(file.size>16*1024*1024)throw Error("Choose a MIRA recording smaller than 16 MiB.");
      const pack=JSON.parse(await file.text());
      if(pack.Format!=="mira-infoview/1"||typeof pack.File!=="string"||typeof pack.Source!=="string"||!Array.isArray(pack.States))throw Error("This file is not a MIRA Infoview recording.");
      const bytes=new TextEncoder().encode(pack.Source),hash=Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",bytes)),n=>n.toString(16).padStart(2,"0")).join("");
      if(hash!==pack.SourceSHA256)throw Error("The source does not match this recording.");
      const states=new Map(),lines=pack.Source.split("\n").length;
      for(const s of pack.States){if(!Number.isInteger(s.Line)||s.Line<1||s.Line>lines||states.has(s.Line)||typeof s.Before?.text!=="string"||typeof s.After?.text!=="string")throw Error("The recorded line states are incomplete.");states.set(s.Line,s);}
      if(ticket!==generation||dialog.hidden)return;
      readAbort?.abort();readSerial++;
      if(opened&&!opened.pack)history.push({module:opened.module,line:editor.state.doc.lineAt(editor.state.selection.main.head).number,mode:pathMode,show:!el("atlas-reading").hidden});
      showSource({file:pack.File,source:pack.Source,pack,states},pack.States[0]?.Line||1);
      if(!session){el("atlas-title").textContent=pack.Module||pack.File;el("atlas-description").textContent="Recorded Infoview · "+number(states.size)+" lines";const own=el("atlas-entry");own.replaceChildren();const sel=node("select");sel.setAttribute("aria-label","Recorded line");for(const s of pack.States)sel.add(new Option("Line "+s.Line,s.Line));sel.onchange=()=>jumpLine(+sel.value);own.append(sel);}
      status.textContent=[number(states.size)+" recorded lines",pack.Toolchain,pack.BaseRevision?.slice(0,12)].filter(Boolean).join(" · ");
    }catch(e){tell(e);}
  }
  el("atlas-back").onclick=()=>{const h=history.pop();if(h)read(h.module,h.line,false,"",h.show,h.mode);};
  
  el("atlas-import").onclick=()=>{el("atlas-pack").click();};
  el("atlas-pack").onchange=e=>{recording(e.target.files[0]);e.target.value="";};
  el("atlas-record").onclick=async()=>{
    const s=current(),g=generation;
    if(!s.preview)return;recordAbort?.abort();const ctrl=new AbortController();recordAbort=ctrl;
    el("atlas-stop").hidden=false;status.textContent="Recording goals from the checked editor file…";
    try{const v=await request("record",{doc:s.doc,source:s.source,preview:s.preview},ctrl.signal);if(alive(g))status.textContent="Saved "+v.file+" in Downloads · "+v.lines+" recorded lines";}
    catch(e){if(alive(g)&&!ctrl.signal.aborted)tell(e);}finally{if(alive(g)){recordAbort=null;el("atlas-stop").hidden=true;}}
  };
  el("atlas-stop").onclick=()=>{if(recordAbort&&!recordAbort.signal.aborted)recordAbort.abort();else{scope?.abort();readAbort?.abort();}status.textContent="Canceled.";el("atlas-stop").hidden=true;};
  el("atlas-verso").onclick=()=>{
    if(!opened||!session)return;
    const savedSession=session;
    flush();dialog.hidden=true;document.body.classList.remove("exploring-project");el("atlas-open").setAttribute("aria-pressed","false");
    openPublication({repository:readingRepository(),chatOwner:{repository:session.repository,chatTitle:session.title},file:opened.file,backLabel:"Back to proof",discard:()=>{if(session===savedSession)release();},restore:()=>{
      if(session!==savedSession)return;
      dialog.hidden=false;document.body.classList.add("exploring-project");el("atlas-open").setAttribute("aria-pressed","true");
      editor?.requestMeasure();el("atlas-verso").focus();
    }});
  };
  el("atlas-bookmark").onclick=()=>{
    if(!opened || !session || !editor)return;
    const line=editor.state.doc.lineAt(editor.state.selection.main.head).number;
    const name=opened.declarations?.findLast(row=>row.name && row.line<=line)?.name;
    bookmark({title:(name||opened.module)+" · line "+line,name,module:opened.module,file:opened.file,line,
      repository:readingRepository(),revision:opened.external?opened.dependencyRevision:session.revision},"reader-location");
  };
  el("atlas-edit").onclick=async()=>{try{const line=editor.state.doc.lineAt(editor.state.selection.main.head).number;
    const ok=session.repository?await openCatalog({repository:session.repository,revision:session.revision},{Path:opened.file,Module:opened.module,Line:line}):await openLocal(opened.file,line);
    if(ok){close();if(el("connections").open)el("connections").close();if(el("proof-browser").open)el("proof-browser").close();}
  }catch(e){tell(e);}};
  async function visitAnchor(place){
    if(!dialog.hidden && overview && session?.edition===place.edition){
      focusRegion="overview";await overview.restore({section:"Proof explorer",anchor:place,mode:"graph"});return;
    }
    await open({...editionArgs(place.edition),explore:{anchor:place,mode:"graph"}});
  }
  return {open,chatContext,visitAnchor,activeAnchor:()=>overview?.activeAnchor(),editorChanged,edition:()=>session?.edition||"",toggle:()=>dialog.hidden?(excursion?returnExplorer():open()):close(),openPack:()=>{reset();el("atlas-pack").click();}};
}
