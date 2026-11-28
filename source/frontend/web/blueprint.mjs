import {api,sendOnExit} from "./desktop.mjs";
import {renderProof} from "./proof-markdown.mjs";
import {publishedBooks,publishedGuide} from "./publications.mjs";
import {blueprintModel,blueprintMarkdown,noteSection,sourceReference} from "./blueprint-model.mjs";

export function mountBlueprint({el,current,openSource,writeChat}){
  const panel=el("blueprint-panel"),field=el("bp-source"),filePick=el("bp-file"),sections=el("bp-section"),view=el("bp-view"),reader=el("bp-reader");
  const published=publishedBooks.filter(b=>b.label==="Blueprint");
  let scope=null,files=[],file="",revision="",baseline="",active="",pendingSave=null,job=null,viewSerial=0,epoch=0,readSerial=0,builtSite="";
  let pinned="",lastFocus=null,draftTimer,layoutChoice="";
  const workspace=el("writing-layout"),divider=el("bp-divider"),launch=el("open-blueprint");
  function setWidth(n){
    const width=Math.round(Math.min(76,Math.max(25,n)));
    workspace.style.setProperty("--blueprint-width",width+"%");divider.setAttribute("aria-valuenow",String(width));return width;
  }
  let width=setWidth(Number(localStorage.getItem("mira-blueprint-width"))||50);
  divider.onpointerdown=e=>{if(e.button===0){e.preventDefault();divider.setPointerCapture(e.pointerId);}};
  divider.onpointermove=e=>{if(divider.hasPointerCapture(e.pointerId)){const r=workspace.getBoundingClientRect();width=setWidth(100*(r.right-e.clientX)/r.width);}};
  divider.onlostpointercapture=()=>localStorage.setItem("mira-blueprint-width",width);
  divider.onkeydown=e=>{if(["ArrowLeft","ArrowRight"].includes(e.key)){e.preventDefault();width=setWidth(width+(e.key==="ArrowLeft"?3:-3));localStorage.setItem("mira-blueprint-width",width);}};
  function display(){
    if(panel.hidden)return;
    const choice=file?(layoutChoice||(panel.clientWidth>=780?"both":"read")):"read";
    panel.querySelector(".bp-body").dataset.view=choice;
    for(const mode of ["read","write","both"]){
      const tab=el("bp-"+mode+"-tab");tab.setAttribute("aria-pressed",String(mode===choice));tab.disabled=!file&&mode!=="read";
    }
  }
  for(const mode of ["read","write","both"])el("bp-"+mode+"-tab").onclick=()=>{
    layoutChoice=mode;display();if(mode==="write")field.focus({preventScroll:true});
  };
  new ResizeObserver(display).observe(panel);
  function maximize(on){
    workspace.classList.toggle("bp-expanded",on);
    el("bp-expand").textContent=on?"Restore":"Maximize";el("bp-expand").setAttribute("aria-pressed",String(on));
    divider.hidden=on||panel.hidden;display();
  }
  el("bp-expand").onclick=()=>maximize(!workspace.classList.contains("bp-expanded"));
  function escapeExpanded(e){
    if(e.key!=="Escape"||panel.hidden||!workspace.classList.contains("bp-expanded")||document.querySelector("dialog[open]")||e.target.closest?.("#chat-dock"))return;
    e.preventDefault();e.stopImmediatePropagation();maximize(false);el("bp-expand").focus();
  }
  window.addEventListener("keydown",escapeExpanded,true);
  const send=(action,data={})=>api("blueprint",{doc:scope.doc,edition:scope.edition,action,...data});
  const status=s=>{el("bp-status").textContent=s;};
  const changed=()=>document.dispatchEvent(new Event("mira-writing-targets"));
  const node=(name,value)=>{const n=document.createElement(name);if(value!=null)n.textContent=value;return n;};
  const button=(value,run)=>{const b=node("button",value);b.type="button";b.onclick=()=>Promise.resolve(run()).catch(e=>status(e.message));return b;};
  const run=fn=>async()=>{try{await fn();}catch(e){status(e.message);}};
  function controls(){
    el("bp-save").disabled=!file||field.value===baseline;el("bp-chat").disabled=!file;el("bp-check").disabled=!file||!!job;
    display();el("bp-stop").hidden=!job;el("bp-author").hidden=!file;filePick.hidden=!files.length;el("bp-create").hidden=!!files.length;
  }
  function selectRange(key,focus=false){
    active=key||"";sections.value=active;
    const part=blueprintModel(field.value).sections.find(s=>s.key===active);
    if(part&&focus){field.focus();field.setSelectionRange(part.from,part.from);field.scrollTop=Math.max(0,(field.scrollHeight/Math.max(1,field.value.split("\n").length))*(field.value.slice(0,part.start).split("\n").length-2));}
    changed();
  }
  function updateSections(){
    const model=blueprintModel(field.value);
    sections.replaceChildren(new Option("Chapter text",""),...model.sections.map(s=>new Option(s.kind==="section"?s.id:s.kind+" · "+s.id,s.key)));
    if(!model.sections.some(s=>s.key===active))active="";sections.value=active;
  }
  function jumpSource(place){maximize(false);return openSource({...place,edition:scope.edition});}
  function renderDraft(){
    if(view.value!=="draft")return;
    reader.replaceChildren();
    if(!file){reader.append(node("p","Create a blueprint to write a theorem statement, proof sketch, and linked Lean declaration."));return;}
    const text=field.value,m=blueprintModel(text);
    reader.append(node("h2",m.title));
    function prose(parent,raw){
      raw=raw.replace(/^\{blueprint_graph\}\s*$/gm,"The checked preview includes the dependency graph.").replace(/^\{blueprint_summary\}\s*$/gm,"The checked preview includes formalization progress.");
      if(!raw.trim())return;
      const box=node("div");box.className="chat-prose";renderProof(box,blueprintMarkdown(raw));parent.append(box);
      for(const hit of raw.matchAll(/\[([^\]]+)\]\(([^)\s]+#L\d+)\)/g)){
        const place=sourceReference(file,hit[2]);if(place)parent.append(button("Open "+hit[1],()=>jumpSource(place)));
      }
      for(const hit of raw.matchAll(/\{uses\s+"([^"]+)"\}\[[^\]]*\]/g)){
        const target=m.sections.find(s=>s.id===hit[1]&&s.kind!=="proof");if(target)parent.append(button(hit[1],()=>go(target)));
      }
    }
    function go(part){selectRange(part.key,true);reader.querySelector('[data-key="'+CSS.escape(part.key)+'"]')?.scrollIntoView({block:"nearest"});}
    const pieces=[...m.sections,...m.includes.map(x=>({...x,start:x.at,kind:"include"}))].sort((a,b)=>a.start-b.start);
    let cursor=m.start;
    for(const part of pieces){
      if(part.start<cursor)continue;
      prose(reader,text.slice(cursor,part.start));
      if(part.kind==="include"){
        const suffix=part.module.replaceAll(".","/")+".lean",dest=files.find(f=>f===suffix||f.endsWith("/"+suffix));
        reader.append(button(part.module.split(".").at(-1),async()=>{if(!dest)throw Error("This chapter source is unavailable in the project.");await loadFile(dest);}));
      }else if(!["author","source_document"].includes(part.kind)){
        const section=node("section");section.className="bp-section";section.dataset.key=part.key;
        const h=node("h3");h.append(button(part.kind==="section"?part.id:part.kind+" · "+part.id,()=>go(part)));section.append(h);
        prose(section,text.slice(part.from,part.to));
        const proof=part.kind!=="proof"&&m.sections.find(p=>p.kind==="proof"&&p.id===part.id);
        if(proof)section.append(button("Proof sketch",()=>go(proof)));
        if(part.decl)section.append(button(part.decl,async()=>{const place=await send("locate",{name:part.decl});await jumpSource(place);}));
        reader.append(section);
      }
      cursor=part.end;
    }
    prose(reader,text.slice(cursor));
  }
  function fillViews(repo){
    view.replaceChildren(new Option("Draft preview","draft"));
    if(builtSite)view.add(new Option("Built project website","site"));
    const own=publishedGuide(repo||""),items=[...published];
    if(own?.label==="Blueprint")items.sort((a,b)=>Number(b.url===own.url)-Number(a.url===own.url));
    for(const b of items)view.add(new Option("Published · "+b.title,b.url));
    view.value=builtSite&&!file?"site":own?.label==="Blueprint"&&!file?own.url:"draft";
  }
  function frame(url,title){
    const iframe=node("iframe");iframe.title=title;iframe.referrerPolicy="no-referrer";
    iframe.setAttribute("sandbox","allow-scripts allow-same-origin");
    iframe.src=url;reader.replaceChildren(iframe);
  }
  async function showView(){
    const ticket=++viewSerial,key=view.value;reader.replaceChildren();
    if(key==="draft"){renderDraft();status(file?(field.value===baseline?"Draft preview · Saved":"Draft preview · Unsaved edits"):"");return;}
    if(key==="checked"){if(pinned)frame(pinned,"Checked Verso blueprint");return;}
    if(key==="site"){const result=await send("site");if(ticket===viewSerial){frame(result.url,"Built blueprint website");status("Built project website");}return;}
    const book=published.find(b=>b.url===key);if(!book)return;
    status("Opening "+book.title+"…");
    const external=button("Open published website",()=>api("catalog/link",{url:book.url}));
    try{
      const result=await api("verso/published",{url:book.url});if(ticket!==viewSerial)return;
      if(result.browserOnly)reader.append(external);else frame(result.frameURL||result.url,book.title);
      status("Published blueprint · "+book.title);
    }catch(e){if(ticket===viewSerial){reader.append(external);status(e.message);}}
  }
  function invalidateCheck(){pinned="";view.querySelector('[value="checked"]')?.remove();if(!view.value)view.value="draft";}
  function edited(){
    if(pinned){invalidateCheck();view.value="draft";}
    updateSections();controls();status("Unsaved edits");clearTimeout(draftTimer);draftTimer=setTimeout(renderDraft,140);
  }
  async function save(){
    if(pendingSave){await pendingSave;if(field.value!==baseline)return save();return;}
    if(!file||field.value===baseline)return;
    const text=field.value,at=epoch;
    pendingSave=send("save",{path:file,source:text,revision}).then(r=>{
      if(at!==epoch)return;revision=r.revision;baseline=text;controls();status(field.value===text?"Saved":"Unsaved edits");
    }).catch(e=>{if(/changed on disk/i.test(e.message))el("bp-reload").hidden=false;throw e;}).finally(()=>{pendingSave=null;});
    await pendingSave;
  }
  async function stop(){const ticket=job;job=null;controls();if(ticket?.id)await api("verso/stop",{doc:ticket.doc,job:ticket.id}).catch(()=>{});}
  async function loadFile(next){
    const serial=++readSerial,at=epoch,old=file;
    try{await save();if(at!==epoch||serial!==readSerial)return;await stop();
      const r=await send("read",{path:next});if(at!==epoch||serial!==readSerial)return;
      file=r.path;el("bp-reload").hidden=true;filePick.value=file;revision=r.revision;field.value=r.source;baseline=field.value;active="";invalidateCheck();
      view.value="draft";updateSections();controls();await showView();changed();
    }catch(e){if(serial===readSerial){filePick.value=old;status(e.message);}throw e;}
  }
  function fileOptions(){
    const names=files.map(f=>f.split("/").at(-1));
    filePick.replaceChildren(...files.map((f,i)=>{const opt=new Option(names.indexOf(names[i])===names.lastIndexOf(names[i])?names[i]:f,f);opt.title=f;return opt;}));
    filePick.value=file;filePick.title=file;
  }
  async function create(){
    const at=epoch,r=await send("create");if(at!==epoch)return;
    files=[...new Set([...files,r.path])];fileOptions();await loadFile(r.path);
  }
  async function open(edition){
    const snap=current();const key=edition?"grh:"+edition:snap.key;
    if(!panel.hidden&&key===scope?.key)return true;
    if(!panel.hidden)await close();
    lastFocus=document.activeElement;scope={key,edition:edition||"",doc:snap.doc};const at=++epoch;
    panel.hidden=false;workspace.classList.add("blueprinting");launch.setAttribute("aria-pressed","true");layoutChoice="";maximize(false);
    files=[];file="";field.value=baseline="";active="";builtSite="";reader.replaceChildren();fileOptions();fillViews("");controls();changed();
    status("Opening project blueprint…");
    const [local,origin]=await Promise.allSettled([send("list"),api("verso/options",{doc:snap.doc})]);if(at!==epoch)return false;
    if(local.status==="fulfilled"){files=local.value.files||[];builtSite=local.value.built||"";el("bp-project").textContent=local.value.project;}
    else el("bp-project").textContent="";
    fileOptions();
    if(files.length)await loadFile(files[0]);
    fillViews(edition?"":origin.value?.repository);controls();await showView();
    if(local.status==="rejected")status(local.reason.message);el("bp-close").focus({preventScroll:true});return true;
  }
  async function close(){
    if(panel.hidden)return true;
    await save();await stop();epoch++;viewSerial++;readSerial++;clearTimeout(draftTimer);reader.replaceChildren();panel.hidden=true;
    workspace.classList.remove("blueprinting");maximize(false);launch.setAttribute("aria-pressed","false");changed();(lastFocus?.isConnected?lastFocus:launch).focus({preventScroll:true});return true;
  }
  async function check(){
    await save();await stop();const at=epoch,ticket={doc:scope.doc};job=ticket;controls();
    const args={path:file,revision};const starting=field.value,log=el("bp-log");log.hidden=true;
    try{
      let result=await send("check",args);
      if(result.requiresTrust){if(job!==ticket||!confirm("Build this blueprint with "+(result.toolchain||"the project toolchain")+"? Lean and its project dependencies will run on this computer."))return;
        result=await send("check",{...args,trust:true});}
      ticket.id=result.job;
      if(job!==ticket||at!==epoch){if(ticket.id)await api("verso/stop",{doc:ticket.doc,job:ticket.id});return;}
      while(job===ticket&&!result.done){status(result.phase);await new Promise(r=>setTimeout(r,400));if(job!==ticket)return;result=await api("verso/status",{doc:ticket.doc,job:ticket.id});}
      if(job!==ticket||at!==epoch)return;log.querySelector("pre").textContent=result.log||"";log.hidden=!result.log;
      if(!result.success){status("Build needs attention");log.open=true;return;}
      if(field.value!==starting){status("The chapter changed during the build. Build again to preview the current edits.");return;}
      pinned=result.outcome;if(!view.querySelector('[value="checked"]'))view.add(new Option("Checked Verso preview","checked"));view.value="checked";await showView();status("Checked Verso preview");
    }finally{if(job===ticket){job=null;controls();}}
  }
  function targets(){
    if(panel.hidden||!file)return [];
    const model=blueprintModel(field.value),part=model.sections.find(s=>s.key===active);
    const key=scope.key,path=file,id=part?.key||"",from=part?.from??model.start,to=part?.to??field.value.length;
    return [{key:"blueprint:"+key+":"+file+":"+id,label:"Blueprint › "+(part?.id||model.title),format:"Verso "+(part?.kind||"chapter")+" prose",
      text:field.value.slice(from,to),selection:{from:Math.max(0,field.selectionStart-from),text:field.selectionStart>=from&&field.selectionEnd<=to?field.value.slice(field.selectionStart,field.selectionEnd):""},
      commit(expected,next){
        if(panel.hidden||file!==path||key!==scope.key)throw Error("Reopen the original blueprint chapter before applying this edit.");
        const now=blueprintModel(field.value),p=now.sections.find(s=>s.key===id),lo=p?.from??now.start,hi=p?.to??field.value.length;
        if((id&&!p)||field.value.slice(lo,hi)!==expected)throw Error("This blueprint section changed. Ask for a fresh edit.");
        field.setRangeText(next,lo,hi,"select");edited();renderDraft();changed();
      }}];
  }
  async function fromNote(note){
    await open(note.edition);if(!files.length)await create();if(!file)throw Error("Choose a blueprint chapter.");
    const orig=file,added=noteSection(note,file,field.value);field.value=added.source;edited();await save();
    if(file===orig){const part=blueprintModel(field.value).sections.findLast(p=>p.kind==="section"&&p.id===added.id);selectRange(part?.key,true);view.value="draft";renderDraft();status("Notebook passage added to "+file);}
  }
  function chatContext(){
    if(panel.hidden||!scope)return null;
    const t=targets()[0],text=t?.text||"",label=t?.label||"Blueprint";
    return {page:true,scope:"file",doc:scope.doc,file:file||"Blueprint",range:label,anchor:label,
      chatKey:"project:"+scope.key,chatTitle:el("bp-project").textContent||"Blueprint",first:1,last:1,exact:false,
      passage:text.slice(0,4000),nearby:text.slice(0,3000),readings:[label,file,text.slice(0,30000)].join("\n")};
  }
  launch.onclick=run(()=>panel.hidden?open(current().edition):close());el("bp-close").onclick=run(close);
  el("bp-reload").onclick=run(async()=>{
    if(!confirm("Replace the unsaved text in this editor with the current file on disk?"))return;
    const at=epoch,path=file,r=await send("read",{path});
    if(at!==epoch||path!==file)return;revision=r.revision;field.value=r.source;baseline=field.value;active="";invalidateCheck();
    el("bp-reload").hidden=true;view.value="draft";updateSections();controls();await showView();changed();
  });
  el("bp-create").onclick=run(create);el("bp-save").onclick=run(save);el("bp-check").onclick=run(check);el("bp-stop").onclick=run(async()=>{await stop();status("Build stopped.");});
  filePick.onchange=run(()=>loadFile(filePick.value));view.onchange=run(showView);sections.onchange=()=>selectRange(sections.value,true);
  field.oninput=edited;el("bp-chat").onclick=()=>{if(targets()[0])writeChat(targets()[0].key);};
  panel.onkeydown=e=>{if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==="s"){e.preventDefault();e.stopPropagation();run(save)();}
    if(e.key==="Escape"){e.preventDefault();e.stopPropagation();run(close)();}};
  window.addEventListener("pagehide",()=>{if(!panel.hidden&&file&&field.value!==baseline)sendOnExit("blueprint",{doc:scope.doc,edition:scope.edition,action:"save",path:file,revision,source:field.value});});
  async function rebind(){
    if(panel.hidden)return;
    const snap=current(),key=snap.edition?"grh:"+snap.edition:snap.key;
    if(scope.key===key){scope.doc=snap.doc;return;}
    await close();
  }
  return {open,close,targets,fromNote,chatContext,rebind,async beforeSwitch(){if(!panel.hidden){await save();await stop();}}};
}
