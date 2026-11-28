import {guideFor, projectMatches} from "./library-projects.mjs";
import {publishedGuide} from "./publications.mjs";
import {repositoryIndex} from "./repository-index.mjs";
import {subjectTabs} from "./subject-tabs.mjs";

import {api} from "./desktop.mjs";

export function mountProofBrowser({el, openPublication, showChat, getDoc, capture, connections, insertTheorem, examples, leaveExamples, bookmark, openProject, openSource, addPackage, projectInfo}) {
  const dialog = el("proof-browser"), field = el("proof-query"), list = el("proof-results"),
    detail = el("proof-detail"), status = el("proof-status"), family = el("proof-collection");
  const titleBar = dialog.querySelector(".pane-head");
  const expand = el("library-expand");
  let maximized = false, drag;
  function maximize(on) {
    maximized = on;
    dialog.classList.toggle("maximized", on);
    expand.textContent = on ? "Restore size" : "Maximize";
    expand.setAttribute("aria-pressed", String(on));
  }
  expand.onclick = () => maximize(!maximized);
  titleBar.ondblclick = e => { if (!e.target.closest("button")) maximize(!maximized); };
  titleBar.onpointerdown = e => {
    if (maximized || e.button !== 0 || e.target.closest("button")) return;
    const box = dialog.getBoundingClientRect();
    drag = {dx:e.clientX-box.left, dy:e.clientY-box.top};
    titleBar.setPointerCapture(e.pointerId);
    e.preventDefault();
  };
  titleBar.onpointermove = e => {
    if (!drag) return;
    const box = dialog.getBoundingClientRect();
    dialog.style.margin = "0";
    dialog.style.left = Math.max(0, Math.min(innerWidth-box.width, e.clientX-drag.dx)) + "px";
    dialog.style.top = Math.max(0, Math.min(innerHeight-box.height, e.clientY-drag.dy)) + "px";
  };
  titleBar.onlostpointercapture = () => { drag = null; };
  let onlineCache, selected = null;
  let focusItem=null,proofPage=null,kindNow="";
  const chat={close(){proofPage=null},open(item,page){focusItem=item;proofPage=page;showChat()}};
  const reading = new Map();
  let currentProof = "";
  function rememberProof() {
    if (currentProof) {
      const code = detail.querySelector(".catalog-full-proof");
      if (code) reading.set(currentProof,{scroll:detail.scrollTop,expanded:code.open});
      currentProof = "";
    }
  }
  const subjects=subjectTabs(el("proof-subjects"),()=>{
    if(family.value==="Online" && onlineCache?.query!==field.value.trim())onlineReady();else run();
  });
  let timer, epoch = 0, detailEpoch = 0, offset = 0;
  const make = (tag, value, cls) => {
    const node = document.createElement(tag);
    if (value) node.textContent = value;
    if (cls) node.className = cls;
    return node;
  };
  const button = (text, action) => {
    const node = make("button", text); node.type = "button"; node.onclick = action; return node;
  };
  const link = (text, url) => {
    const a = make("a", text);a.href=url;a.target="_blank";a.rel="noopener noreferrer";
    a.onclick=async e=>{e.preventDefault();try{await api("catalog/link",{url});}catch(error){status.textContent=error.message;}};
    return a;
  };
  function resetDetail() { dialog.dispatchEvent(new CustomEvent("page-context",{bubbles:true}));focusItem=null; rememberProof(); chat.close(); leaveExamples(); detailEpoch++; detail.replaceChildren(); detail.hidden = true; }
  async function show(item, target, kind) {focusItem=item;kindNow=kind;queueMicrotask(()=>dialog.dispatchEvent(new CustomEvent("page-context",{bubbles:true})));
    rememberProof(); chat.close();leaveExamples();const serial = ++detailEpoch;
    selected = {family:family.value, query:field.value.trim(), subject:subjects.value(), page:offset, id:item.edition?item.repository+"#"+item.edition:item.id || item.repository || item.name};
    for (const b of list.children) b.setAttribute("aria-pressed", String(b===target));
    detail.hidden = false; detail.replaceChildren();
    const info = make("small", item.module || item.authors || item.owner || item.family || "GitHub");
    detail.append(info,make("h3",item.title || item.name)); const actions=make("div",null,"catalog-actions");
    const noteButton=(code,url)=>button("Add to notebook",async()=>{
      const seed={title:item.name,text:"~~~lean\n"+code+"\n~~~\n\nSource: "+url};
      if(await capture(seed))dialog.close();
    });
    const savedItem=item;const save=button("Save bookmark…",()=>bookmark(savedItem,kind));
    const guide=guideFor(item);
    function startReading(){
      const repository=item.repository||item.code;
      connections({project:true,repository,edition:guide?.edition||item.edition,preferInstalled:kind==="project",revision:item.revision||guide?.revision||"",module:guide?.module||item.module,
        title:guide?.title||item.title||item.name,line:guide?.line||1,catalog:repository==="https://github.com/leanprover-community/mathlib4"});
    }
    function readingActions(){
      const start=button("Read proof",startReading);start.className="primary";
      const repository=item.repository||item.code, book=publishedGuide(repository);
      if(book) return [start,button("Open "+book.label.toLowerCase(),()=>{
        dialog.close();openPublication({repository,openBook:true,backLabel:"Back to Library",restore:()=>openSearch(null,null)});
      })];
      const guideLink=guide?.guide||item.guide;
      return guideLink?[start,link(guideLink[0],guideLink[1])]:[start];
    }
    try {
      if(kind==="repository-proof"){
        info.className="proof-origin";
        info.replaceChildren(document.createTextNode(item.repository.split("/").slice(-2).join("/")+" "),repos.action(item.repository));
        const path=item.file.split("/").map(encodeURIComponent).join("/");
        const base=item.repository.includes("gitlab.com/")?"/-/blob/":item.repository.includes("codeberg.org/")?"/src/commit/":"/blob/";
        info.append(make("span",item.module));
        const sourceURL=item.repository+base+item.revision+"/"+path+"#L"+item.line;
        actions.append(link("View source ↗",sourceURL));
        detail.append(make("p",[item.release,item.toolchain,item.revision].filter(Boolean).join(" · "),"subtle"));
        if(item.summary)detail.append(make("p",item.summary));
        const read=button("Read source",async()=>{
          read.disabled=true;
          try {
            const page=await api("catalog/repo-proof",{doc:getDoc(),name:item.name,repository:item.repository,revision:item.revision,file:item.file,line:item.line});
            if(serial!==detailEpoch||!dialog.open)return;
            const code=make("details"),summary=make("summary","Read theorem source");
            code.className="catalog-full-proof";code.open=true;code.append(summary,make("pre",page.code,"catalog-code"));
            detail.append(code);read.remove();
            const use=button("Use in editor",()=>{try{insertTheorem(item);dialog.close()}catch(e){status.textContent=e.message}});
            use.disabled=!page.available;
            detail.append(make("small",page.available?"Indexed revision and compiled module found in this project.":"Read-only here. The matching compiled module could not be confirmed in this project."));
            actions.prepend(use,button("Ask about proof",()=>chat.open(item,page,getDoc())),noteButton(page.code,sourceURL));
          }catch(e){if(serial===detailEpoch){status.textContent=e.message;read.disabled=false}}
        });
        actions.append(read);
        actions.append(button("Copy citation",async()=>{const citation=item.name+" — "+item.file+"\n"+sourceURL;
          try{await navigator.clipboard.writeText(citation);status.textContent="Citation copied."}catch{el("citation-value").value=citation;el("citation-dialog").showModal()}}));
        detail.append(actions);
      }else if(kind==="proof"){
        const s=await api("catalog/source",{name:item.name,doc:getDoc()});
        if(serial!==detailEpoch||!dialog.open)return;
        info.className="proof-origin";info.replaceChildren(make("span","mathlib"),repos.action("https://github.com/leanprover-community/mathlib4"),make("span",item.module));actions.append(link("View source ↗",s.url));
        detail.append(make("pre",s.statement,"catalog-statement"));
        const use=button("Use in editor",()=>{
          try{insertTheorem(item); dialog.close();}
          catch(e){status.textContent=e.message;}
        });
        if(s.mismatchedRevision){use.disabled=true;detail.append(make("small","This project uses another mathlib revision. Browse saved editions under Updates → Find sources."));}
        use.className="primary";actions.append(use,button("Examples of use",()=>{detail.replaceChildren();examples(item.name,detail,()=>show(item,target,kind));}),button("Ask about proof",async()=>{
          try{chat.open(item,s,getDoc());}catch(e){status.textContent=e.message;}
        }),noteButton(s.statement||s.code,s.url),button("Copy citation",async()=>{
          const citation=item.name+" — "+item.module+", lines "+item.start+"–"+item.end+"\n"+s.url;
          try {await navigator.clipboard.writeText(citation);status.textContent="Citation copied.";}
          catch {el("citation-value").value=citation;el("citation-dialog").showModal();el("citation-value").select();}
        }));detail.append(actions);
        const code=make("details"),summary=make("summary","Read full proof");
        code.className = "catalog-full-proof";
        code.append(summary,make("pre",s.code,"catalog-code"));detail.append(code);
        currentProof = item.name;
        const position = reading.get(currentProof);
        code.open = position?.expanded || false;
        detail.scrollTop = position?.scroll || 0;
      }else if(kind==="project" || kind==="directory" || kind==="online" || (kind==="package" && !item.revision)){
        if(kind==="online")item={...item,id:"repository:"+item.name,code:item.repository,url:item.repository,family:"Online"};
        if(kind==="package"){item={...item,id:"package:"+item.owner+"/"+item.name,code:item.repository,url:"https://reservoir.lean-lang.org/@"+encodeURIComponent(item.owner)+"/"+encodeURIComponent(item.name),family:"Packages"};detail.append(make("p","No successful build recorded in this catalog.","subtle"));}
        if(kind==="project"){
          info.textContent="Project · "+item.repository.split("/").slice(-2).join("/");
          if(item.description)detail.append(make("p",item.description));
          if(guide?.module)detail.append(make("small",(guide.edition?guide.edition+"/src/":"")+guide.module.replaceAll(".","/")+".lean","reading-entry-path"));
          item={...item,id:"repository:"+item.repository.split("/").slice(-2).join("/"),code:item.repository,url:item.repository};
        }
        const recordID=item.id, fileDoc=getDoc();
        if(item.date || item.tags)detail.append(make("p",[item.date,item.tags].filter(Boolean).join(" · "),"subtle"));
        const choices=make("div",null,"catalog-places");
        const current=()=>dialog.open && serial===detailEpoch && getDoc()===fileDoc;
        async function openPlace(place){
          if(!current())return;
          if(await openSource(place.key)){dialog.close();const title=item.title||item.name;if(title)await api("reader",{action:"paper-title",doc:getDoc(),title});}
        }
        async function download(l){
          choices.replaceChildren(make("p","Retrieving the source…"));status.textContent="Opening the source archive…";
          try{
            const result=await api("catalog/download-source",{doc:fileDoc,id:recordID,link:l.url,revision:item.revision||""});
            if(!current())return;
            choices.replaceChildren();
            if(result.places.length===1) {await openPlace(result.places[0]);return;}
            choices.append(make("h4","Choose a project or file"));
            for(const p of result.places)choices.append(button((p.path==="."?"Repository root":p.path)+(p.toolchain?" · "+p.toolchain.replace("leanprover/lean4:",""):""),()=>openPlace(p).catch(e=>status.textContent=e.message)));
            status.textContent=result.revision?"Commit "+result.revision.slice(0,10):"Downloaded source";
          }catch(e){if(current()){choices.replaceChildren();status.textContent=e.message;}}
        }
        async function useLink(l,reading){
          if(!current())return;
          if(!reading)return download(l);
          if(l.type==="repo" && l.url.startsWith("https://github.com/")){
            connections({project:true,repository:l.url,title:item.title||item.name,revision:item.revision||"",line:1});
          }else if(l.type==="lean"){
            const result=await api("catalog/preview-source",{doc:fileDoc,id:recordID,link:l.url});
            if(!current())return;
            proofPage={code:result.source};choices.replaceChildren(make("h4",l.label),make("pre",result.source,"catalog-code"),
              button("Ask about proof",()=>chat.open(item,proofPage)));
          }else{
            choices.replaceChildren(make("p","Reading this source requires downloading a working copy."),
              button("Open as project",()=>download(l)));
          }
        }
        async function resolveCode(reading){
          status.textContent="Finding linked source.";choices.replaceChildren();
          try{
            const links=await api("catalog/code-links",{doc:fileDoc,id:recordID});
            if(!current())return;
            if(!links.length){status.textContent="No linked Lean source found.";return;}
            if(links.length===1){status.textContent="";await useLink(links[0],reading);return;}
            choices.append(make("h4","Choose a linked source"));
            for(const l of links)choices.append(button(l.label,()=>useLink(l,reading).catch(e=>{if(current())status.textContent=e.message})));
            status.textContent="";
          }catch(e){if(current())status.textContent=e.message;}
        }
        const direct=/^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/?$/.test(item.code||"");
        if(kind!=="project" && !direct){
          const read=button("Read proof",()=>resolveCode(true));read.className="primary";actions.append(read);
        }
        const get=button("Open as project",()=>resolveCode(false));
        get.title="Download a working copy for editing and building";
        actions.append(get);
        actions.append(link(item.family==="Papers"?"Paper ↗":kind==="project" || kind==="online"?"Repository ↗":"Directory ↗",item.url));
        if(item.code && item.code!==item.url)actions.append(link("Author’s source ↗",item.code));
        detail.append(actions,choices);
      }else{
        if(item.description)detail.append(make("p",item.description));
        if(kind==="package"){
          detail.append(make("p",item.toolchain ? "Recorded build · "+item.toolchain.replace("leanprover/lean4:","Lean ")+" · "+item.revision.slice(0,8) : "No successful build recorded in this catalog.","subtle"));
          if(item.revision){
            const open=button("Open as project",async()=>{
              open.disabled=true;status.textContent="Opening the complete project…";
              try{const ok=await openProject(item);if(ok)dialog.close();else status.textContent="Project did not open.";}
              catch(e){status.textContent=e.message;}finally{open.disabled=false;}
            });open.title="Download a working copy for editing and building";actions.append(open);
          }
          actions.append(link("Reservoir ↗","https://reservoir.lean-lang.org/@"+encodeURIComponent(item.owner)+"/"+encodeURIComponent(item.name)));
        }else{
          const browse=button("Find package",()=>{family.value="Packages";field.value=item.name.split("/").at(-1);run();});actions.append(browse);
        }
        actions.append(link("Repository ↗",item.repository));detail.append(actions);
      }
      if(kind==="package" && projectInfo()?.lake && item.repository && /^[\p{L}_][\p{L}\p{M}\p{N}_'-]*$/u.test(item.name)){
        actions.append(button("Add to project…",()=>{dialog.close();addPackage(item);}));
      }
      if(serial===detailEpoch){
        const repository=item.repository||item.code;
        if(["project","directory","online","package"].includes(kind) && /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/?$/.test(repository||""))actions.prepend(button("Explore connections",()=>connections({project:true,repository,edition:item.edition,module:guide?.module,title:item.title||item.name,revision:item.revision||""})));
        if(["project","directory","online","package"].includes(kind) && /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/?$/.test(repository||"")){
          actions.querySelector(".primary")?.classList.remove("primary");
          actions.prepend(...readingActions());
        }
        if(["project","online","package","directory"].includes(kind)){
          const follow=repos.action(item.code||item.repository);if(follow)actions.append(follow);
        }
        if(kind==="proof"||kind==="repository-proof")actions.append(button("Read proof",()=>connections({project:true,catalog:true,repository:item.repository||"https://github.com/leanprover-community/mathlib4", revision:item.revision||"",module:item.module,name:item.name,line:item.line})),button("View connections",()=>connections({name:item.name,module:item.module,file:item.file,repository:item.repository||"https://github.com/leanprover-community/mathlib4",revision:item.revision||""})));
        const readButton=[...actions.children].find(n=>n.tagName==="BUTTON" && n.textContent==="Read proof");
        if(readButton){actions.querySelector(".primary")?.classList.remove("primary");readButton.classList.add("primary");actions.prepend(readButton);}
        actions.append(save);
        const links=actions.querySelectorAll(":scope > a");
        if(links.length){
          const sources=make("div",null,"catalog-links");
          sources.setAttribute("role","group");sources.setAttribute("aria-label","Source links");
          sources.append(...links);actions.append(sources);
        }
      }
    }catch(e){if(serial===detailEpoch)detail.append(make("p",e.message));}
  }
  let scopedEdition;
  const clearScope=el("clear-repo-scope");
  const repos=repositoryIndex(el,ed=>{scopedEdition=ed;family.value="Indexed";field.value="";subjects.reset();run()},()=>{if(dialog.open && family.value==="Indexed")run()},(k,r)=>openSearch(k==="Papers"?r.id.slice(6):r.title,k));
  clearScope.onclick=()=>{scopedEdition=null;run()};
  let paperRefresh, interaction = 0;
  // Avoid interrupting someone who has started reading or opening a source.
  for (const event of ["pointerdown","keydown","wheel"]) dialog.addEventListener(event,()=>interaction++,{passive:true});
  async function run(page=0){
    repos.context(family.value);
    clearTimeout(timer);const serial=++epoch; offset=page;resetDetail();list.replaceChildren();
    const q=field.value.trim(), scope=family.value;
    clearScope.hidden=scope!=="Indexed"||!scopedEdition;
    if(!clearScope.hidden)clearScope.textContent=scopedEdition.repository.split("/").slice(-2).join("/")+" · "+scopedEdition.revision.slice(0,8)+" ×";
    el("proof-prev").disabled=el("proof-next").disabled=true;
    const online=scope==="Online";el("proof-submit").hidden=!online;
    if(online&&!q){status.textContent="Enter search terms for public Lean repositories.";return;}
    status.textContent="Searching…";
    try{
      let result;
      if(online){
        if(onlineCache?.query!==q)onlineCache={query:q,request:api("catalog/online",{query:q})};
        result=await onlineCache.request;
      }else {
        const params={doc:getDoc(),query:q,family:scope,subject:subjects.value(),offset,repository:scopedEdition?.repository,revision:scopedEdition?.revision};
        const includeProjects=scope==="Indexed"&&!scopedEdition&&!params.subject&&!offset&&q.trim().length>=2;
        const [proofs,packages]=await Promise.all([api("catalog/search",params),
          includeProjects?api("catalog/search",{doc:params.doc,query:q,family:"Packages"}).catch(()=>({rows:[]})):null]);
        result={...proofs,projects:includeProjects?projectMatches(q,packages?.rows||[]):[]};
      }
      if(serial!==epoch||!dialog.open)return;
      const subject=subjects.value();
      const rows=online?(subject?result.filter(item=>item.subjects.includes(subject)):result):result.rows;
      const total=online?rows.length:result.total;
      status.textContent=online ? rows.length+" of "+result.length+" retrieved repositories" :
        total ? (page+1)+"–"+Math.min(total,page+rows.length)+" of "+total.toLocaleString() :
        subject ? "No matches in this subject. Try All or change your search." : "No results. Try a theorem name, a shorter phrase, or another collection.";
      const projects=result.projects||[];
      if(projects.length)status.textContent=projects.length+" matching project"+(projects.length===1?"":"s")+(total?" · "+total.toLocaleString()+" indexed theorem"+(total===1?"":"s"):"");
      if (scope==="Papers") status.textContent += " · " + (result.offline ? "Saved listing " : "Listing ") + result.date;
      el("proof-prev").disabled=online||!page;el("proof-next").disabled=online||page+rows.length>=total;
      let preferred = null;
      for(const item of projects){
        const row=button("",()=>show(item,row,"project"));
        row.className="catalog-row catalog-project-result";row.setAttribute("aria-pressed","false");
        row.append(make("strong",item.title),make("small","Project · "+(item.owner||item.slug?.split("/")[0]||"")));
        if(selected?.family===scope && selected.query===q && selected.page===page && selected.id===(item.edition?item.repository+"#"+item.edition:item.repository))preferred=row;
        list.append(row);
      }
      for(const item of rows){
        const row=button("",()=>show(item,row,scope==="Indexed"&&item.repository?"repository-proof":online?"online":["Packages","Dependents"].includes(scope)?"package":["Papers","Community"].includes(scope)?"directory":"proof"));
        row.className="catalog-row";row.setAttribute("aria-pressed","false");
        if (selected?.family === scope && selected.query === q && selected.subject === subject && selected.page === page &&
            selected.id === (item.id || item.repository || item.name)) preferred = row;
        row.append(make("strong",item.title || item.name),make("small",(item.file ? item.repository.split("/").slice(-2).join("/")+" · "+item.file : item.module) || item.authors || item.description || item.code || item.owner));list.append(row);
      }
      if(list.childElementCount) {
        const row = preferred || list.firstChild;
        row.click();
        if(preferred) row.scrollIntoView({block:"nearest"});
      }
      if (scope==="Papers" && (result.refreshDue || paperRefresh)) {
        const before=interaction;
        paperRefresh ||= api("catalog/papers-refresh",{}).finally(()=>{paperRefresh=null;});
        await paperRefresh;
        if (serial===epoch && dialog.open && before===interaction) run(page);
      }
    }catch(e){if(serial===epoch){if(online)onlineCache=null;status.textContent=e.message;}}
  }
  function openSearch(query,collection){
    repos.browseView();
    if(query!=null){field.value=query;subjects.reset();scopedEdition=null;}

    if(collection!=null)family.value=collection;
    repos.context(family.value);
    el("open-menu").open=false;if(!dialog.open)dialog.showModal();field.focus();field.select();run(query==null && collection==null ? offset : 0);
    const before=interaction;
    repos.auto().then(changed=>{if(changed && dialog.open && interaction===before && family.value==="Indexed")run(offset)});
  };
  el("find-proof").onclick=()=>openSearch(null,null);
  el("library-open").onclick=()=>openSearch(null,null);
  list.addEventListener("keydown", event => {
    const rows = [...list.querySelectorAll(".catalog-row")], at = rows.indexOf(document.activeElement);
    if (at < 0 || !["ArrowDown","ArrowUp","Home","End"].includes(event.key)) return;
    event.preventDefault();
    const index = event.key === "Home" ? 0 : event.key === "End" ? rows.length - 1 : at + (event.key === "ArrowDown" ? 1 : -1);
    const next = rows[Math.max(0,Math.min(rows.length-1,index))];
    next.focus(); next.click();
  });
  el("close-proof-browser").onclick=()=>dialog.close();
  dialog.addEventListener("close",()=>{if(dialog.open)return;epoch++;resetDetail();clearTimeout(timer);});
  field.oninput=()=>{clearTimeout(timer);epoch++;resetDetail();list.replaceChildren();if(family.value!=="Online")timer=setTimeout(()=>run(),140);else status.textContent="Press Enter to search public Lean repositories.";};
  el("proof-search-form").onsubmit=e=>{e.preventDefault();if(family.value==="Online")onlineCache=null;run();};
  function onlineReady(){clearTimeout(timer);epoch++;resetDetail();list.replaceChildren();el("proof-submit").hidden=false;el("proof-prev").disabled=el("proof-next").disabled=true;status.textContent="Only the search terms are sent to GitHub. Press Enter to search.";field.focus();}
  family.onchange=()=>{repos.context(family.value);scopedEdition=null;if(family.value==="Online")onlineReady();else run();};
  el("proof-prev").onclick=()=>run(Math.max(0,offset-25));
  el("proof-next").onclick=()=>run(offset+25);
  async function openRecord(entry){
    if(entry.kind==="reader-location" || entry.kind==="proof" && entry.item?.revision && entry.item?.file){
      const item=entry.item;return connections({project:true,repository:item.repository,revision:item.revision,module:item.module,file:item.file,line:item.line});
    }
    repos.browseView();repos.auto();
    clearTimeout(timer);++epoch;resetDetail();list.replaceChildren();if(!dialog.open)dialog.showModal();
    const row=button(entry.title,()=>show(entry.item,row,entry.kind));row.className="catalog-row";list.append(row);
    repos.context("Bookmarks");field.value="";status.textContent=entry.folder?"Bookmarks / "+entry.folder:"Bookmarks";el("proof-prev").disabled=el("proof-next").disabled=true;
    await show(entry.item,row,entry.kind);
  }
  return {openSearch,openRecord,chatContext(){
   const section=dialog.dataset.section;
   if(section && section!=="browse"){
     const range={books:"Books and documentation",updates:"Library updates",bookmarks:"Bookmarks"}[section];
     const pane=el({books:"book-list",updates:"repo-manager",bookmarks:"saved-detail"}[section]);
     const text=pane.hidden?"":pane.innerText.slice(0,12000);
     return {page:true,chatKey:"library",chatTitle:"Library",scope:"file",doc:getDoc(),file:range,range,passage:text.slice(0,4000),nearby:text.slice(0,3000),readings:text};
   }
   const item=focusItem,kind=kindNow,page=proofPage,range=item?.title||item?.name||("Library · "+(family.selectedOptions[0]?.text||"Browse"));
   const text=[page?.code||detail.innerText||list.innerText||status.innerText,detail.querySelector("details pre")?.textContent].filter(Boolean).join("\n").slice(0,16000);
   const repository=item?.repository || item?.code || (kind==="proof" && item ? "https://github.com/leanprover-community/mathlib4" : "");
   return {repository,chatKey:repository?undefined:"library",chatTitle:repository?repository.split("/").filter(Boolean).at(-1):"Library",page:true,scope:"file",doc:getDoc(),range,file:item?.file||range,passage:text.slice(0,4000),nearby:(page?.statement||text).slice(0,3000),readings:text,
    revisit:item?()=>openRecord({item,kind,title:range}):()=>openSearch("",family.value)};
  }};
}
