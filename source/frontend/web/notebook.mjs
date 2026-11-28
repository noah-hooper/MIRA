import {sameAnchor,noteSeed} from "./grh-explorer.mjs";
import {noteWriter} from "./note-writer.mjs";
import {api,sendOnExit} from "./desktop.mjs";
import {renderProof} from "./proof-markdown.mjs";
import abbreviations from "./lean-abbreviations.json";

function make(tag,text,cls){
  const node=document.createElement(tag);
  if(text)node.textContent=text;
  if(cls)node.className=cls;
  return node;
}
function button(text,click,cls){
  const b=make("button",text,cls);b.type="button";b.onclick=click;return b;
}
const isStep=row=>row.kind==="Outline step";
const titleOf=row=>row.title.trim() || (isStep(row)?"Untitled step":"Untitled note");
function equal(a,b){
  if(!a || !b)return a===b;
  const same=a.id===b.id && a.kind===b.kind && a.title===b.title && a.text===b.text;
  const left=a.lemmas||[],right=b.lemmas||[];
  return same && left.length===right.length && left.every((l,i)=>["ref","path","name","line","capture","uses","quote"].every(k=>l[k]===right[i][k]));
}
const serialize=rows=>rows.map(row=>({...row,title:titleOf(row)}));

export function mountNotebook({el,beforeOpen,current,openPath,openVerso,compose,notify,chooseProject,visitEdition,notesChanged,readerScope,writeChat,addBlueprint}) {
  const page=el("notebook"), body=el("nb-text"), title=el("nb-title"), status=el("nb-status");
  const writer=noteWriter(el("nb-writing"),text=>{body.value=text;body.dispatchEvent(new Event("input"));},abbreviations);
  const selected=new Set();
  let projectKey="",editionScope="",lastNote="",listOpen=false;
  function toggleList(on){listOpen=on;page.classList.toggle("with-list",on);el("nb-show-list").setAttribute("aria-expanded",String(on));}
  el("nb-show-list").onclick=()=>toggleList(!listOpen);
  el("nb-expand").onclick=()=>{const on=document.body.classList.toggle("notebook-expanded");el("nb-expand").textContent=on?"Dock beside code":"Expand";el("nb-expand").setAttribute("aria-pressed",String(on));};
  const divider=el("nb-divider");
  const dock=el("atlas-note-dock"), home=page.parentElement, slot=document.createComment("Notebook position");
  divider.before(slot);
  const writingChanged=()=>document.dispatchEvent(new Event("mira-writing-targets"));
  function setDock(on){
    if(on&&page.parentElement!==dock)dock.append(divider,page);
    if(!on&&page.parentElement===dock)slot.after(divider,page);
    dock.hidden=!on;el("atlas").classList.toggle("with-notes",on);
  }
  let pendingAnchor=null;
  function fraction(n){const v=Math.max(25,Math.min(72,n));for(const target of [home,el("atlas")])target.style.setProperty("--note-width",v+"%");divider.setAttribute("aria-valuenow",String(Math.round(v)));return v;}
  let width=fraction(Number(localStorage.getItem("mira-note-width"))||45);
  divider.onpointerdown=e=>{if(e.button===0){e.preventDefault();divider.setPointerCapture(e.pointerId);}};
  divider.onpointermove=e=>{if(divider.hasPointerCapture(e.pointerId)){const r=(dock.hidden?home:el("atlas")).getBoundingClientRect();width=fraction(100*(r.right-e.clientX)/r.width);}};
  divider.onlostpointercapture=()=>localStorage.setItem("mira-note-width",width);
  divider.onkeydown=e=>{if(["ArrowLeft","ArrowRight"].includes(e.key)){e.preventDefault();width=fraction(width+(e.key==="ArrowLeft"?3:-3));localStorage.setItem("mira-note-width",width);}};

  let rows=[],base=[],revision="",doc="",active="",outline=false,mode="write",selecting=false;
  let version=0,saved=0,writing,saveTimer,renderTimer,undo,opening=false,conflict=false;
  const entry=()=>rows.find(n=>n.id===active);
  const section=()=>rows.filter(n=>isStep(n)===outline);
  const call=(action,data={})=>api("notebook",{doc,edition:editionScope,action,...data});
  function feedback(message=""){
    status.textContent=message;
    el("nb-feedback").hidden=!message;
    el("nb-undo").hidden=!undo;el("nb-recover").hidden=!conflict;el("nb-retry").hidden=true;
  }
  async function flush(){
    clearTimeout(saveTimer);
    if(writing)return writing;
    if(saved===version)return true;
    if(conflict)return false;
    writing=(async()=>{
      try{
        while(saved!==version){
          const ticket=version, snapshot=serialize(rows);
          el("nb-saved").textContent="Saving…";
          const result=await call("save",{revision,entries:snapshot});
          revision=result.revision;base=snapshot;saved=ticket;
          if(editionScope){notesChanged?.(editionScope,rows);document.dispatchEvent(new CustomEvent("mira-notebook-saved",{detail:{edition:editionScope,entries:snapshot}}));}
        }
        el("nb-saved").textContent="Saved";el("nb-retry").hidden=true;
        return true;
      }catch(e){
        conflict=/changed in another window/i.test(e.message);
        el("nb-saved").textContent="Unsaved";
        feedback(conflict?"This notebook was edited in another window. Keep both versions to save your work.":e.message);
        el("nb-retry").hidden=conflict;return false;
      }
    })().finally(()=>{writing=null;});
    return writing;
  }
  function changed(row){
    if(row)row.updated=new Date().toISOString();
    version++;el("nb-saved").textContent="Saving…";clearTimeout(saveTimer);
    saveTimer=setTimeout(flush,400);
  }
  function drawList(){
    const list=el("nb-list"), query=el("nb-filter").value.trim().toLowerCase(), all=section();
    const visible=all.filter(n=>!query||[titleOf(n),n.kind,n.text].some(v=>v.toLowerCase().includes(query)));
    list.replaceChildren();
    el("nb-count").textContent=all.length+" "+(outline?(all.length===1?"step":"steps"):(all.length===1?"note":"notes"));
    el("nb-select").hidden=!all.length;el("nb-select").textContent=selecting?"Done":"Select";
    for(const row of visible){
      const line=make("div","","nb-entry");line.classList.toggle("active",row.id===active);
      if(selecting){
        const cb=make("input");cb.type="checkbox";cb.checked=selected.has(row.id);cb.setAttribute("aria-label","Select "+titleOf(row));
        cb.onchange=()=>{if(cb.checked)selected.add(row.id);else selected.delete(row.id);chatSelection();};line.append(cb);
      }
      const pick=button("",()=>{show(row.id);toggleList(false);},"nb-entry-button");
      const meta=outline?"Step "+(all.indexOf(row)+1):row.kind;
      pick.setAttribute("aria-current",String(row.id===active));
      const metadata=make("small",meta);
      if(row.updated && !outline){
        const when=new Date(row.updated);
        if(Number.isFinite(when.getTime())){
          const stamp=make("time",when.toLocaleDateString(undefined,{month:"short",day:"numeric"}));
          stamp.dateTime=row.updated;stamp.title=when.toLocaleString();metadata.append(stamp);
        }
      }
      pick.append(metadata,make("strong",titleOf(row)));
      const excerpt=row.text.split(/\r?\n/).find(s=>s.trim()&&!s.startsWith("```"));
      if(excerpt)pick.append(make("span",excerpt.trim().slice(0,120)));
      line.append(pick);list.append(line);
    }
    if(query && !visible.length)list.append(make("p","No matches","nb-muted"));
    el("nb-verso").disabled=el("nb-clear").disabled=!all.length;
    chatSelection();
  }
  function chatSelection(){const b=el("nb-chat-selected");b.hidden=!selecting;b.disabled=!selected.size;b.textContent="Add to chat ("+selected.size+")";}
  function paintPreview(){
    clearTimeout(renderTimer);
    if(mode==="write"||!entry())return;
    const target=el("nb-render");target.replaceChildren();
    if(entry().text)renderProof(target,entry().text);
    else target.append(make("p","Your formatted note will appear here.","nb-muted"));
  }
  function setMode(value){
    mode=value;el("nb-pages").dataset.mode=mode;
    body.hidden=true;el("nb-writing").hidden=mode==="preview";el("nb-render").hidden=mode==="write";
    for(const m of ["write","preview","split"])el("nb-"+m).setAttribute("aria-pressed",String(m===mode));
    for(const key of ["nb-math","nb-equation","nb-code"])el(key).hidden=mode==="preview";
    paintPreview();
  }
  function show(id){
    active=id||"";const row=entry(), empty=!row;
    el("nb-empty").hidden=!empty;el("nb-editor").hidden=empty;
    el("nb-empty-title").textContent=outline?"Outline your proof":"Start your project notebook";
    el("nb-empty-detail").textContent=outline?"Write the steps in order and capture supporting code from the editor.":"";
    el("nb-start").textContent=outline?"Write the first step":"Write a note";
    if(row){
      title.value=row.title;title.placeholder=outline?"Untitled step":"Untitled note";body.value=row.text;writer.set(row.text);lastNote=row.id;
      el("nb-kind").hidden=outline;if(!outline)el("nb-kind").value=row.kind;
      const steps=section(),i=steps.findIndex(n=>n.id===id);
      el("nb-step").hidden=!outline;el("nb-step").textContent="Step "+(i+1);
      el("nb-up").hidden=el("nb-down").hidden=!outline;el("nb-up").disabled=i<=0;el("nb-down").disabled=i===steps.length-1;
      el("nb-delete").textContent=outline?"Delete step":"Delete note";
      el("nb-saved").textContent=saved===version?"Saved":conflict?"Unsaved":"Saving…";
      drawLinks();setMode(mode);
    }
    drawList();writingChanged();
  }
  function switchSection(value,id){
    outline=value;selecting=false;selected.clear();el("nb-filter").value="";
    el("nb-notes").setAttribute("aria-pressed",String(!value));el("nb-outline").setAttribute("aria-pressed",String(value));
    el("nb-new").textContent=value?"+ Add step":"+ New note";el("nb-filter").placeholder=value?"Search steps":"Search notes";
    el("nb-outline-actions").hidden=!value;show(id||section()[0]?.id);
  }
  function create(seed={}){
    if(!doc)return;
    const row={id:crypto.randomUUID(),kind:outline?"Outline step":"Note",title:"",text:"",...seed};
    if(outline)rows.push(row);else rows.unshift(row);
    el("nb-filter").value="";changed(row);mode="write";show(row.id);
    toggleList(false);if(seed.title)writer.focus();else title.focus();
  }
  function remove(items){
    const ids=new Set(items.map(r=>r.id));const previous=section(),i=previous.findIndex(r=>ids.has(r.id));
    undo=rows.flatMap((row,index)=>ids.has(row.id)?[{row,index}]:[]);
    if(!undo.length)return;
    rows=rows.filter(r=>!ids.has(r.id));for(const id of ids)selected.delete(id);
    changed();show(section()[Math.max(0,Math.min(i,section().length-1))]?.id);
    feedback(items.length>1?"Outline deleted.":outline?"Step deleted.":"Note deleted.");
    flush();
  }
  el("nb-undo").onclick=()=>{
    if(!undo)return;const restored=undo;
    for(const {row,index} of restored)rows.splice(Math.min(index,rows.length),0,row);
    undo=null;changed();switchSection(isStep(restored[0].row),restored[0].row.id);feedback("Restored.");flush();
  };
  function move(dir){
    const all=section(),row=entry(),i=all.indexOf(row),next=all[i+dir];if(!next)return;
    const a=rows.indexOf(row),b=rows.indexOf(next);[rows[a],rows[b]]=[rows[b],rows[a]];changed();show(row.id);
  }
  async function exit(){
    if(page.hidden)return true;
    if(!await flush())return false;
    page.hidden=true;setDock(false);offerAnchor(null);writingChanged();document.body.classList.remove("notebook-open","notebook-expanded");el("nb-expand").textContent="Expand";el("nb-expand").setAttribute("aria-pressed","false");el("open-notebook").focus();return true;
  }
  async function open(seed,scope={}){
    if(opening)return false;opening=true;
    try{
      if(beforeOpen && !el("blueprint-panel").hidden)await beforeOpen();
      const snap=current();
      if(!snap.doc)return false;
      const edition=scope.edition||snap.edition||"", key=edition?"grh:"+edition:snap.projectKey;
      const activate=()=>{setDock(!!scope.dock);offerAnchor(scope.attach?scope.anchor:null);const match=scope.id?rows.find(n=>n.id===scope.id):scope.match?rows.find(scope.match):null;
        if(match){switchSection(isStep(match),match.id);toggleList(false);writer.focus();}
        else if(seed)create(seed);else if(entry())writer.focus();else el("nb-start").focus();};
      if(!page.hidden && doc===snap.doc && projectKey===key){activate();return true;}
      if(!page.hidden && !await flush())return false;
      const prior=projectKey===key?lastNote:"";
      const out=await api("notebook",{doc:snap.doc,edition,action:"read"});
      if(snap.doc!==current().doc)return false;
      projectKey=key;editionScope=edition;doc=snap.doc;rows=out.entries||[];base=structuredClone(rows);revision=out.revision;
      saved=version=0;undo=null;conflict=false;mode="write";feedback();
      el("nb-project").textContent=edition?"GRH · "+(edition==="grh"?"Readable":"Compact"):snap.projectName||"";el("nb-new").disabled=false;el("nb-start").onclick=()=>create();
      page.hidden=false;document.body.classList.add("notebook-open");const chosen=rows.find(n=>n.id===prior);switchSection(chosen?isStep(chosen):false,chosen?.id);toggleList(false);
      activate();return true;
    }catch(e){
      if(!/Open a project folder/i.test(e.message)){notify(e.message);return false;}
      doc="";rows=[];base=[];saved=version=0;undo=null;conflict=false;feedback();switchSection(false);el("nb-project").textContent="";
      el("nb-new").disabled=true;page.hidden=false;document.body.classList.add("notebook-open");
      el("nb-empty-title").textContent="Open a project notebook";el("nb-empty-detail").textContent="Choose a Lean project folder to keep notes beside its proofs.";
      el("nb-start").textContent="Choose project folder";el("nb-start").onclick=async()=>{if(await chooseProject())await open(seed);};
      return true;
    }finally{opening=false;}
  }
  async function navigate(id,ref,pin=false){
    const snap=current();
    if(!page.hidden && !await flush())return;
    try{
      const place=await api("notebook",{doc:snap.doc,edition:editionScope,source:snap.source,action:"resolve",id,ref});
      if(snap.doc!==current().doc)return;
      if(editionScope && !dock.hidden){const link=rows.find(n=>n.id===id)?.lemmas?.find(l=>l.ref===ref);if(link)await visitEdition({...link,edition:editionScope});return;}
      if(place.edition){if(await exit())await visitEdition(place);return;}
      if(pin && !page.hidden && !await exit())return;
      await openPath(place.path,{line:place.line-1,character:0},pin);
    }catch(e){if(page.hidden)notify(e.message);else feedback(e.message);}
  }
  function drawLinks(){
    const row=entry(),host=el("nb-links");host.replaceChildren();
    for(const link of row.lemmas||[]){
      const wrap=make("div","","nb-lemma"),jump=button(link.uses?link.name+" → "+link.uses+" · L"+link.line:link.name,()=>navigate(row.id,link.ref));jump.title=link.path+":"+link.line;
      const unlink=button("×",()=>{row.lemmas=row.lemmas.filter(l=>l.ref!==link.ref);changed(row);drawLinks();});
      unlink.setAttribute("aria-label","Unlink "+link.name);wrap.append(jump,unlink);host.append(wrap);
    }
  }
  async function chatWith(items){
    if(!items.length||!await flush())return;
    const text=items.map(n=>[n.kind+" — "+titleOf(n),n.text,...(n.lemmas||[]).map(l=>l.name+" ("+l.path+")")].filter(Boolean).join("\n")).join("\n\n");
    if(!compose(text)){feedback("These notes exceed the chat message limit. Shorten the note or select fewer entries.");return;}
    await exit();el("question").focus();
  }
  function insert(before,after,placeholder){writer.insert(before,after,placeholder);}
  title.oninput=()=>{const row=entry();row.title=title.value;changed(row);drawList();writingChanged();};
  body.oninput=()=>{const row=entry();row.text=body.value;changed(row);drawList();clearTimeout(renderTimer);if(mode!=="write")renderTimer=setTimeout(paintPreview,120);};

  el("nb-kind").onchange=()=>{const row=entry();row.kind=el("nb-kind").value;changed(row);drawList();};
  el("nb-math").onclick=()=>insert("$","$","x^2");el("nb-equation").onclick=()=>insert("\n\n$$\n","\n$$\n\n","x^2");
  el("nb-code").onclick=()=>insert("\n\n```lean\n","\n```\n\n","example (P : Prop) (h : P) : P := h");
  for(const m of ["write","preview","split"])el("nb-"+m).onclick=()=>setMode(m);
  el("nb-notes").onclick=()=>{if(doc)switchSection(false);};el("nb-outline").onclick=()=>{if(doc)switchSection(true);};
  el("nb-filter").oninput=drawList;el("nb-new").onclick=()=>create();el("nb-delete").onclick=()=>remove([entry()]);
  el("nb-clear").onclick=()=>remove(section());el("nb-up").onclick=()=>move(-1);el("nb-down").onclick=()=>move(1);
  el("nb-select").onclick=()=>{selecting=!selecting;selected.clear();drawList();};
  el("nb-chat").onclick=()=>chatWith([entry()]);el("nb-chat-selected").onclick=()=>chatWith(rows.filter(n=>selected.has(n.id)));
  el("nb-verso").onclick=async()=>{
    if(!await flush())return;
    try{const result=await call("verso");if(await exit())await openVerso(result.path);}catch(e){if(page.hidden)notify(e.message);else feedback(e.message);}
  };
  el("nb-retry").onclick=async()=>{if(await flush())feedback("Saved.");};
  el("nb-recover").onclick=async()=>{
    try{
      const out=await call("read"), remote=out.entries||[], latest=structuredClone(remote);
      const old=new Map(base.map(n=>[n.id,n])),local=serialize(rows);
      for(const row of local){
        const prior=old.get(row.id),index=latest.findIndex(n=>n.id===row.id);
        if(equal(row,prior))continue;
        if(index>=0&&equal(latest[index],prior)){latest[index]=row;continue;}
        if(index>=0&&equal(latest[index],row))continue;
        latest.push({...row,id:crypto.randomUUID(),title:titleOf(row)+(prior?" (recovered)":"")});
      }
      const kept=new Set(local.map(n=>n.id));rows=latest.filter(n=>kept.has(n.id)||!old.has(n.id)||!equal(old.get(n.id),n));
      base=remote;revision=out.revision;conflict=false;changed();switchSection(outline);if(await flush())feedback("Saved both versions.");
    }catch(e){feedback(e.message);}
  };
  page.addEventListener("keydown",e=>{if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==="s"){e.preventDefault();e.stopPropagation();flush();}
    if(e.key==="Escape" && !e.defaultPrevented){e.preventDefault();e.stopPropagation();exit();}});
  window.addEventListener("pagehide",()=>{
    if(!page.hidden && saved!==version && !conflict)sendOnExit("notebook",{doc,edition:editionScope,action:"save",revision,entries:serialize(rows)});
  });
  document.addEventListener("visibilitychange",()=>{if(document.hidden&&!page.hidden)flush();});
  el("open-notebook").onclick=()=>open(undefined,readerScope?.()||{});el("notebook-close").onclick=exit;
  window.addEventListener("mira-outline-link",e=>{const m=/^#mira-lemma-([\w-]+)\.([\w-]+)$/.exec(e.detail);if(m)navigate(m[1],m[2],true);});
  async function appendSelection(text,path,line){
    if(page.hidden && !await open())return false;
    if(!doc||doc!==current().doc)return false;
    if(!entry())create({title:path.split("/").at(-1)+" · line "+line});
    const row=entry();let width=3;
    for(const m of text.matchAll(/^\s*(~+)/gm))width=Math.max(width,m[1].length+1);
    const fence="~".repeat(width);
    row.text+=(row.text.trim()?"\n\n":"")+fence+"lean\n"+text+"\n"+fence+"\n";
    if(path && !row.lemmas?.some(l=>l.capture && l.path===path && l.line===line)){(row.lemmas||=[]).push({ref:crypto.randomUUID(),path,line,name:path.split("/").at(-1)+" · line "+line,capture:true});}
    changed(row);show(row.id);return flush();
  }
  function offerAnchor(anchor){
    pendingAnchor=anchor;
    const bar=el("nb-attachment");bar.hidden=!anchor;if(!anchor)return;
    const select=bar.querySelector("select");select.replaceChildren(new Option("New note",""),...rows.map(r=>new Option(titleOf(r),r.id)));
    select.value=entry()?.id||"";bar.querySelector("span").textContent=(anchor.uses||anchor.name).split(".").at(-1)+" · L"+anchor.line;
  }
  el("nb-attachment").querySelector("button").onclick=async()=>{
    if(!pendingAnchor)return;
    const seed=noteSeed(pendingAnchor),id=el("nb-attachment").querySelector("select").value;
    const row=rows.find(n=>n.id===id);
    if(row){if(!(row.lemmas||[]).some(a=>sameAnchor(a,pendingAnchor))){(row.lemmas||=[]).push(seed.lemmas[0]);changed(row);}
      switchSection(isStep(row),row.id);writer.focus();}
    else{switchSection(false);create(seed);}
    offerAnchor(null);await flush();
  };
  function targets(){
    if(page.hidden||!doc)return [];
    const key=projectKey,row=entry(), guard=()=>{if(page.hidden||projectKey!==key||conflict)throw Error("Reopen the original notebook and resolve any unsaved changes.");};
    const out=[];
    if(row)out.push({key:"note:"+key+":"+row.id,label:"Notebook › "+titleOf(row),format:"Markdown notebook entry",text:row.text,
      selection:writer.selection(),links:row.lemmas,commit(expected,next){
        guard();if(!rows.includes(row)||row.text!==expected)throw Error("This note changed. Ask Chat for a fresh edit.");
        row.text=next;changed(row);if(entry()===row)show(row.id);else drawList();
      }});
    out.push({key:"new-note:"+key,label:"Notebook › New note",format:"new Markdown notebook entry",text:"",newNote:true,
      prepare(anchor){const seed=anchor?noteSeed(anchor):{id:crypto.randomUUID(),title:"New note",lemmas:[]};let created;
        return {commit(expected,next,revert){
          guard();if(!revert){
            if(rows.some(n=>n.id===seed.id))throw Error("This note already exists.");
            const heading=next.match(/^#{1,3} (.+)$/m)?.[1];
            switchSection(false);create({...seed,title:heading?.slice(0,120)||seed.title,text:next});created=structuredClone(entry());return;
          }
          const found=rows.find(n=>n.id===seed.id);
          if(!found||!equal(found,created)||found.text!==expected)throw Error("The new note has changed. Undo would remove later work.");
          rows=rows.filter(n=>n!==found);changed();switchSection(false);offerAnchor(null);
        }};
      }});
    return out;
  }
  el("nb-write-chat").onclick=()=>{const t=targets()[0];if(t)writeChat(t.key);};
  el("nb-blueprint").onclick=async()=>{
    const row=entry();if(!row||!await flush())return;
    const selected=writer.selection();
    try{await addBlueprint({title:titleOf(row),text:selected?.text||row.text,links:structuredClone(row.lemmas||[]),edition:editionScope});}catch(e){feedback(e.message);}
  };
  return {capture:open,targets,appendSelection,flush,exit,lock:on=>{page.inert=on;},async rebind(){
    if(page.hidden)return;
    const snap=current(),key=snap.edition?"grh:"+snap.edition:snap.projectKey;if(doc && projectKey && projectKey===key){doc=snap.doc;return;}
    if(doc && projectKey!==key){lastNote="";await exit();return;}
    if(snap.projectKey){page.hidden=true;await open();}
  }};

}
