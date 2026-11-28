import {search,SearchQuery,getSearchQuery,setSearchQuery,findNext,findPrevious,replaceNext,replaceAll,closeSearchPanel} from "@codemirror/search";

function findPanel(view) {
  const dom=document.createElement("div");dom.className="mira-find";dom.setAttribute("role","search");
  const row=document.createElement("div"),extra=document.createElement("div");
  row.className=extra.className="find-row";extra.hidden=true;
  function input(label) {
    const i=document.createElement("input");i.type="text";i.spellcheck=false;i.placeholder=label;i.setAttribute("aria-label",label);return i;
  }
  function button(label,symbol,action) {
    const b=document.createElement("button");b.type="button";b.title=label;b.setAttribute("aria-label",label);b.textContent=symbol;b.onclick=action;return b;
  }
  const q=input("Find in file"),replacement=input("Replace with");q.setAttribute("main-field","true");
  const count=document.createElement("output");count.setAttribute("aria-label","Search matches");
  const options=[["caseSensitive","Match case","Aa"],["wholeWord","Whole word","Word"],["regexp","Regular expression",".*"]];
  const toggles={};
  function commit(){
    view.dispatch({effects:setSearchQuery.of(new SearchQuery({search:q.value,replace:replacement.value,...Object.fromEntries(options.map(([k])=>[k,toggles[k].getAttribute("aria-pressed")==="true"]))}))});
  }
  for(const [k,label,text] of options){
    toggles[k]=button(label,text,()=>{toggles[k].setAttribute("aria-pressed",String(toggles[k].getAttribute("aria-pressed")!=="true"));commit();q.focus();});
  }
  const expand=button("Find options and replace","⋯",()=>{
    extra.hidden=!extra.hidden;expand.setAttribute("aria-expanded",String(!extra.hidden));
  });expand.setAttribute("aria-expanded","false");
  row.append(q,count,button("Previous match","↑",()=>findPrevious(view)),button("Next match","↓",()=>findNext(view)),expand,button("Close find","×",()=>closeSearchPanel(view)));
  extra.append(...Object.values(toggles),replacement,button("Replace next","Replace",()=>replaceNext(view)),button("Replace all","All",()=>replaceAll(view)));
  dom.append(row,extra);
  q.oninput=replacement.oninput=commit;
  dom.onkeydown=e=>{
    if(e.key==="Escape"){e.preventDefault();e.stopPropagation();closeSearchPanel(view);}
    if(e.key==="Enter" && [q,replacement].includes(e.target)){e.preventDefault();(e.target===replacement?replaceNext:e.shiftKey?findPrevious:findNext)(view);}
  };
  let prev,doc,matches=[],capped=false;
  function update(){
    const query=getSearchQuery(view.state);
    if(!prev||!query.eq(prev)||doc!==view.state.doc){
      prev=query;doc=view.state.doc;q.value=query.search;replacement.value=query.replace;
      for(const [k] of options)toggles[k].setAttribute("aria-pressed",String(query[k]));
      matches=[];capped=false;
      if(query.valid)for(const hit of query.getCursor(view.state)){if(matches.length===1000){capped=true;break;}matches.push(hit);}
    }
    const sel=view.state.selection.main;
    const i=matches.findIndex(m=>m.from===sel.from && m.to===sel.to);
    count.textContent=!query.search?"":!query.valid?"Invalid":(i>=0?(i+1)+" / ":"")+matches.length+(capped?"+":"");
  }
  update();
  return {dom,top:true,pos:80,update,mount(){q.focus();q.select();}};
}
export const fileFind=search({top:true,createPanel:findPanel});
