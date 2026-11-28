import {api} from "./desktop.mjs";

export function mountUses({el,make,current,showInfo,openFile,openLibraryFile,ask,check}){
  const view=el("uses-view"),body=el("uses-body"),title=el("uses-title");
  const home=view.parentElement;let request,savedContext,container=null,onReturn=null;
  function button(text,action){
    const b=make("button",text);b.type="button";b.onclick=action;return b;
  }
  function close(){
    request?.abort();
    view.hidden=true;el("info-content").hidden=false;home.append(view);container=null;onReturn=null;
  }
  function begin(heading){
    request?.abort();const ctrl=request=new AbortController();
    if(container){container.append(view);}else{showInfo();el("info-content").hidden=true;}title.textContent=heading;view.hidden=false;
    body.replaceChildren();return ctrl;
  }
  function list(result,deep=false){
    el("uses-back").onclick=()=>onReturn?onReturn():close();title.textContent=result.name;
    body.replaceChildren();
    const project=result.origin==="Open project",n=result.rows.length;
    const label=project?n+" use"+(n===1?"":"s")+" · "+(result.files-result.unindexed)+" of "+result.files+" project files indexed":
      result.origin+" · "+n+" example"+(n===1?"":"s");
    body.append(make("p",label,"uses-meta"));
    if(result.note)body.append(make("p",result.note,"subtle"));
    if(project&&result.unindexed&&!deep)body.append(button("Check all project drafts",()=>projectSearch(true)));
    if(project&&!n&&!result.unindexed)body.append(make("p","No uses in the indexed project files.","subtle"));
    let offset=0;const more=button("Show more uses",add);
    function add(){
      more.remove();
      for(const h of result.rows.slice(offset,offset+60)){
        const b=button("",()=>read(result,h,deep));b.className="uses-row";
        b.append(make("strong",h.owner||h.file),make("small",h.file+" · "+(h.range.start.line+1)+":"+(h.range.start.character+1)));body.append(b);
      }
      offset+=60;if(offset<n)body.append(more);
    }
    add();
  }
  async function read(result,h,deep){
    const s=current(),ctrl=begin(h.owner||h.file);body.append(make("p","Opening proof…","subtle"));
    try{
      const proof=await api("uses/source",{doc:s.doc,id:h.id,source:s.source},ctrl.signal);
      if(ctrl.signal.aborted||current().doc!==s.doc)return;
      body.replaceChildren(make("small",result.origin+" · "+h.file+":"+(h.range.start.line+1),"uses-meta"));
      const code=make("div",null,"uses-source");code.tabIndex=0;code.setAttribute("aria-label","Proof source");
      let chosen;
      for(const [i,line] of proof.lines.entries()){
        const n=proof.first+i,row=make("div",null,"uses-line"),c=make("code");
        if(n>=h.range.start.line&&n<=h.range.end.line){
          if(!chosen)chosen=row;row.classList.add("target");
          const a=n===h.range.start.line?h.range.start.character:0,b=n===h.range.end.line?h.range.end.character:line.length;
          c.append(line.slice(0,a),make("mark",line.slice(a,b)),line.slice(b));
        }else c.textContent=line;
        row.append(make("span",String(n+1)),c);code.append(row);
      }
      const actions=make("div",null,"uses-actions");
      actions.append(button("Open in editor",async()=>{try{const ok=h.project?await openFile(h.file,h.range):await openLibraryFile(h.id,h.range);if(ok){el("proof-browser").close();close();}}catch(e){body.append(make("p",e.message));}}));
      actions.append(button("Ask about this use",async()=>{
        const at=h.range.start.line-proof.first;
        let lo=0,hi=proof.lines.length;
        if(proof.lines.join("\n").length>11500){lo=Math.max(0,at-14);hi=Math.min(hi,at+15);}
        try{await ask({doc:s.doc,name:result.name,owner:h.owner,file:h.file,origin:result.origin,
          line:h.range.start.line+1,first:proof.first+lo+1,last:proof.first+hi,
          text:proof.lines.slice(lo,hi).join("\n"),written:proof.lines[at],range:h.range,id:h.id});}catch(e){body.append(make("p",e.message));}
      }));
      body.append(code,actions);
      requestAnimationFrame(()=>{if(chosen&&chosen.isConnected){code.scrollTop+=chosen.getBoundingClientRect().top-code.getBoundingClientRect().top-code.clientHeight/2+chosen.clientHeight/2;}});
    }catch(e){if(!ctrl.signal.aborted)body.replaceChildren(make("p",e.message));}
    el("uses-back").onclick=()=>{ctrl.abort();list(result,deep);};
  }
  async function search(kind,q,deep){
    const s=current(),ctrl=begin(kind==="examples"?"Examples of use":"Project uses");
    el("uses-back").onclick=()=>onReturn?onReturn():close();
    body.append(make("p",deep?"Checking project drafts in import order…":"Finding references…","subtle"));
    try{
      const result=await api("uses/"+kind,{doc:s.doc,...q},ctrl.signal);
      if(!ctrl.signal.aborted&&s.doc===current().doc)list(result,deep);
    }catch(e){if(!ctrl.signal.aborted)body.replaceChildren(make("p",e.message));}
  }
  function projectSearch(deep=false){
    const s=current();
    if(!deep)savedContext={doc:s.doc,preview:s.preview,offset:s.offset};
    if(!s.preview||savedContext?.doc!==s.doc||savedContext.preview!==s.preview){
      begin("Project uses");el("uses-back").onclick=close;body.append(make("p","Check this draft, then select a theorem name or one of its uses.","subtle"),button("Check in Lean",check));return;
    }
    search("project",{preview:s.preview,offset:savedContext.offset,source:s.source,deep},deep);
  }
  el("uses-close").onclick=()=>onReturn?onReturn():close();el("uses-back").onclick=close;
  el("project-uses").onclick=()=>projectSearch();
  return {project:()=>projectSearch(),examples:(name,target,back)=>{close();container=target;onReturn=back;return search("examples",{name},false);},leaveCatalog:()=>{if(container)close();},close};
}
