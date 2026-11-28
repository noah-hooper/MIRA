import {subjectTabs} from "./subject-tabs.mjs";
import {api} from "./desktop.mjs";
import {offsetAt} from "./lean-editor.mjs";
import {EditorView} from "@codemirror/view";

const words = {parameter:"Parameter",instance:"Typeclass",hypothesis:"Hypothesis",conclusion:"Conclusion"};
const samePoint = (a,b) => a && b && a.key === b.key && a.anchor === b.anchor && a.head === b.head;
const inRange = (line, character, span) => span && (line > span.start.line || line === span.start.line && character >= span.start.character) &&
  (line < span.end.line || line === span.end.line && character < span.end.character);

function reading(row, make) {
  const fragment = document.createDocumentFragment();
  const code = t => make("code",t);
  const e = row.expr, n = row.name;
  if (row.role === "parameter") {
    const type = {natType:"a natural number",intType:"an integer",propType:"a proposition"}[e.kind];
    fragment.append("Let ",code(n),type ? " be "+type+"." : " have type ",...(type ? [] : [code(e.exact),"."]));
  } else if (row.role === "instance") {
    fragment.append("Use an instance of ",code(e.exact),".");
  } else {
    const join = {eq:" equals ",ne:" differs from ",lt:" is less than ",le:" is at most ",and:" and ",or:" or ",iff:" if and only if "}[e.kind];
    if (join) fragment.append(code(e.lhs),join,code(e.rhs));
    else if (e.kind === "not") fragment.append("It is false that ",code(e.rhs));
    else if (e.kind === "if") fragment.append("If ",code(e.domain),", then ",code(e.rhs));
    else if (["exists","forall"].includes(e.kind)) {
      fragment.append(e.kind === "exists" ? "There exists " : "For every ",code(e.var)," of type ",code(e.domain),e.kind === "exists" ? " such that " : ", ",code(e.rhs));
    } else fragment.append(row.role === "hypothesis" ? "Assume " : "The claim is ",code(e.exact));
  }
  return fragment;
}

export function mountResearch({el,make,current,openTab,openPath,newVariation,notify}) {
  let request = null, pending = null, rows = [], state = "", rowKey = null, active = null;
  let lastSource = null, hash = null;
  const past = [], future = [];
  function snapshot() {
    const {view,key} = current();
    if (!view) return null;
    const {anchor,head} = view.state.selection.main;
    return {key,anchor,head,scroll:view.scrollDOM.scrollTop};
  }

  function remember(old) {
    if (!old || samePoint(old,snapshot())) return;
    if (!samePoint(old,past.at(-1))) past.push(old);
    if (past.length>150) past.shift();
    future.length=0;
  }
  function restore(at) {
    const {view} = current();
    if (!view || !at) return;
    const len = view.state.doc.length;
    view.dispatch({selection:{anchor:Math.min(at.anchor,len),head:Math.min(at.head,len)},scrollIntoView:true});
    if (at.scroll != null) view.requestMeasure({read:()=>at.scroll,write:top=>{view.scrollDOM.scrollTop=top;}});
    view.focus();
  }
  let navigating = false;
  async function traverse(from,to) {
    if (navigating || !from.length) return;
    navigating=true;
    try {
      const old = snapshot(), target = from.at(-1);
      if (current().key !== target.key && !await openTab(target.key)) return;
      restore(target);from.pop();if(old)to.push(old);
    } finally {navigating=false;}
  }
  document.addEventListener("keydown",e=>{
    if (!document.body.classList.contains("notebook-open") && e.altKey && ["ArrowLeft","ArrowRight"].includes(e.key) && !document.querySelector("dialog[open]")) {
      const back=e.key==="ArrowLeft"; if((back?past:future).length){e.preventDefault();traverse(back?past:future,back?future:past);}
    }
  });
  el("try-variation").onclick=async()=>{
    const old=snapshot(), s=current();
    if (s.view && await newVariation(s.source)) {restore(old);remember(old);notify("Variation opened. Use Save as… to keep it as a file.");}
  };
  function selectSpan(span) {
    const {view,prefix}=current();
    if (!view || !span) return false;
    const offset = p => offsetAt(view.state.doc,{line:p.line-prefix,character:p.character});
    const anchor=offset(span.start),head=offset(span.end);
    if (anchor==null || head==null) return false;
    view.dispatch({selection:{anchor,head},effects:EditorView.scrollIntoView(anchor,{y:"center"})});
    view.focus();
    return true;
  }
  function pick(items,line,col) {
    return items.find(s=>inRange(line,col,s.span));
  }
  function showPart(role,name,expr) {
    el("expression-name").textContent=(words[role] || role)+(name ? " · "+name : "");
    el("expression-value").textContent=expr;
    el("expression-dialog").showModal();
  }
  el("close-expression").onclick=()=>el("expression-dialog").close();
  function table(parts) {
    const list=make("div",null,"statement-parts");
    for (const part of parts) {
      const title=words[part.role] || part.role;
      const block=make("button",null,"statement-part");
      block.type="button";block.title=part.span?"Select this expression in the source":"Show the exact expression from Lean";
      block.onclick=()=>{if(!selectSpan(part.span))showPart(part.role,part.name,part.expr.exact);};
      const tag=make("small",title+(part.implicit?" · implicit":""));
      if(part.role==="hypothesis" && part.name && !part.name.includes("✝"))tag.append(" ",make("code",part.name));
      const line=make("span",null,"statement-reading");
      line.append(reading(part,make));block.append(tag,line);
      list.append(block);
    }
    return list;
  }
  function paint() {
    const s=current(), view=s.view;
    if (!view) return;
    const sel=view.state.selection.main, l=view.state.doc.lineAt(sel.from);
    const line=l.number-1+s.prefix, col=sel.from-l.from;
    active=pick(rows,line,col);
    const key=active || state;
    if (key===rowKey) return;
    rowKey=key;
    const host=el("statement-content");host.replaceChildren();
    
    el("statement-label").textContent=active?.name || "Theorem statement";
    if(active) {
      if(active.proofState==="unfinished")host.append(make("p",active.proofOrigin || "Lean reports a dependency on sorryAx.","subtle"));
      if(active.proofState==="checked")host.append(make("p","Lean accepted this declaration. Its kernel axiom report is free of sorryAx.","subtle"));
      else if(s.status==="incomplete")host.append(make("p","Lean checked this type. The file contains an admitted proof.","subtle"));
      host.append(table(active.rows));
      if(active.application?.length){
        const a=make("details",null,"statement-detail");
        a.append(make("summary","When applied"),table(active.application));host.append(a);
      }
      const raw=make("details",null,"statement-detail");
      raw.append(make("summary","Full Lean type"),make("pre",active.full,"math"));host.append(raw);

    } else {
      host.append(make("p",state || "Check in Lean to read the statement of a named theorem.","subtle"));
    }
  }
  function reset() {
    request?.abort();request=null;pending=null;active=null;rows=[];state="";rowKey=null;
  }
  async function checked() {
    const s=current();
    if(!s.preview || !["accepted","incomplete"].includes(s.status)) return;
    if(pending?.key===s.preview)return pending.promise;
    reset();request=new AbortController();
    const controller=request;
    state="Reading the checked theorem types…";paint();
    const promise=api("editor/statements",{doc:s.preview},controller.signal).then(list=>{
      if(controller!==request || current().preview!==s.preview)return;
      rows=list || [];state="Place the cursor inside a named theorem to inspect its statement.";
    }).catch(e=>{if(!controller.signal.aborted)state=e.message;}).finally(()=>{if(controller===request)paint();});
    pending={key:s.preview,promise};return promise;
  }
  el("statement-details").ontoggle=()=>{if(el("statement-details").open)checked();};
  async function fingerprint(source) {
    if(lastSource!==source || !hash){
      lastSource=source;
      hash=crypto.subtle.digest("SHA-256",new TextEncoder().encode(source)).then(b=>Array.from(new Uint8Array(b),c=>c.toString(16).padStart(2,"0")).join(""));
    }
    return hash;
  }
  async function evidence(c, question) {
    const s=current();
    if(!s.preview || s.id!==c.doc) return [];
    await checked();
    if(current().id!==s.id || current().preview!==s.preview || !rows.length) return [];
    const point = c.exact ? {line:c.first-1, last:c.last-1} : null;
    const q=question.toLowerCase();
    const named=rows.filter(t=>[t.name,t.name.split(".").at(-1)].some(n=>n.length>2 && q.includes(n.toLowerCase())));
    const atCursor=rows.find(t=>c.cursorLine>=t.span.start.line && c.cursorLine<=t.span.end.line);
    const currentQuestion=/\b(this|current|here|the hypotheses|the assumptions|the conclusion)\b/i.test(question);
    const matches=point ? rows.filter(t=>point.line<=t.span.end.line && point.last>=t.span.start.line)
      : named.length ? named : currentQuestion && atCursor ? [atCursor] : rows.length<=3 ? rows : [];
    const digest=await fingerprint(s.source), out=[];
    for(const t of matches.slice(0,3)) {
      for(const part of t.rows){
        if (out.length>=40 || part.expr.exact.length>2800)continue;
        out.push({id:"S"+(out.length+1),theorem:t.name,role:part.role,name:part.name,expr:part.expr.exact,span:part.span || null,implicit:part.implicit,key:s.key,digest});
      }
    }
    return out;
  }
  async function followRef(ref) {
    if(current().key!==ref.key && !await openTab(ref.key))return;
    const s=current();
    let span=ref.span;
    if(await fingerprint(s.source)!==ref.digest){
      await checked();
      const t=rows.find(t=>t.name===ref.theorem);
      span=t?.rows.find(p=>p.role===ref.role && p.name===ref.name && p.expr.exact===ref.expr)?.span;
      if(!span){notify("This draft changed. Check the theorem again to locate that expression.");return;}
    }
    if(current().source!==s.source)return;
    if(!selectSpan(span))showPart(ref.role,ref.name,ref.expr);
  }
  el("copy-citation").onclick=async()=>{
    const s=current();if(!s.view)return;
    const from=s.view.state.selection.main,doc=s.view.state.doc;
    const start=active ? active.nameSpan.start.line+1-s.prefix : doc.lineAt(from.from).number;
    const end=active ? active.span.end.line+1-s.prefix : doc.lineAt(from.to).number;
    try {
      const v=await api("citation",{doc:s.id,name:active?.name || "",source:s.source,line:Math.max(1,start),end:Math.min(doc.lines,end)});
      try {await navigator.clipboard.writeText(v.text);notify("Citation copied.");}
      catch {el("citation-value").value=v.text;el("citation-dialog").showModal();el("citation-value").select();}
    }catch(e){notify(e.message);}
  };
  el("close-citation").onclick=()=>el("citation-dialog").close();
  let mode="files", controller, timer, shown=0, lastProject=null;
  const subjects=subjectTabs(el("content-subjects"),()=>{
    el("subject-active").textContent=(Array.from(el("content-subjects").querySelectorAll("select")).reverse().find(s=>s.value)?.selectedOptions[0].textContent || "All");
    contents();
  });
  async function contents(append=false) {
    clearTimeout(timer);controller?.abort();
    const s=current(), host=el("content-results"), more=el("content-more"), status=el("content-status");
    if(mode!=="contents" || el("project-pane").hidden || !s.view)return;
    controller=new AbortController();const signal=controller.signal;
    if(!append){host.replaceChildren();shown=0;}
    more.hidden=true;status.textContent="Searching…";
    try {
      const response=await api("folder/contents",{doc:s.id,source:s.source,query:el("content-query").value,subject:subjects.value(),offset:shown},signal);
      if(signal.aborted || current().id!==s.id)return;
      for (const r of response.rows || []) {
        const b=make("button",null,"contents-hit");b.type="button";
        const title=r.title.replace(/\{[\w.]+\}`([^`]+)`/g,"$1").replace(/`([^`]+)`/g,"$1");
        b.append(make("span",title),make("small",r.name && r.name!==title ? r.name : r.path+" · "+r.line));
        b.title=title+"\n"+r.path+" · line "+r.line;
        b.onclick=async()=>{const old=snapshot();if(await openPath(r.path,{line:r.line-1,character:0}))remember(old);};
        host.append(b);
      }
      shown=host.childElementCount;status.textContent=(response.total ? shown+" of "+response.total : "No matches")+(response.partial?" · some files omitted":"");more.hidden=shown>=response.total;
    } catch(e){if(!signal.aborted) status.textContent=e.message;}
  }
  function setMode(val) {
    mode=val;el("file-tree").hidden=val!=="files";el("project-contents").hidden=val!=="contents";
    for(const s of ["files","contents"])el("view-"+s).setAttribute("aria-pressed",String(s===val));
    if(val==="contents"){contents();el("content-query").focus();}
    else controller?.abort();
  }
  el("view-files").onclick=()=>setMode("files");el("view-contents").onclick=()=>setMode("contents");
  el("content-query").oninput=()=>{clearTimeout(timer);timer=setTimeout(contents,135);};
  el("content-more").onclick=()=>contents(true);
  new MutationObserver(()=>{if(!el("project-pane").hidden)contents();}).observe(el("project-pane"),{attributes:true,attributeFilter:["hidden"]});
  return {paint,reset,checked,snapshot,remember,evidence,followRef,
    edited(){reset();clearTimeout(timer);if(mode==="contents")timer=setTimeout(contents,420);},
    opened(project){if(project!==lastProject){lastProject=project;subjects.reset();el("subject-active").textContent="All";el("content-query").value="";}if(mode==="contents")contents();}
  };
}

export function linkStatements(parent,refs,open) {
  if(!refs?.length)return;
  const byID=new Map(refs.map(r=>[r.id,r]));
  const walk=document.createTreeWalker(parent,NodeFilter.SHOW_TEXT);
  const nodes=[];
  while(walk.nextNode())if(!walk.currentNode.parentElement.closest("a,button,pre,code,.katex") && /\[\[S\d+\]\]/.test(walk.currentNode.data))nodes.push(walk.currentNode);
  for(const n of nodes){
    const value=n.data;let start=0;const fragment=document.createDocumentFragment();
    for(const m of value.matchAll(/\[\[(S\d+)\]\]/g)){
      const r=byID.get(m[1]);if(!r)continue;
      const b=document.createElement("button");b.type="button";b.className="statement-link";
      b.textContent=r.name && !r.name.includes("✝") ? r.name : words[r.role];b.title=r.theorem+" · "+r.expr;
      b.onclick=()=>open(r);fragment.append(value.slice(start,m.index),b);start=m.index+m[0].length;
    }
    fragment.append(value.slice(start));n.replaceWith(fragment);
  }
}
