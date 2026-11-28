export function mountChatDock({el,chat,editorContext,readerContext,libraryContext,graphContext,publicationContext,blueprintContext}){
 const dock=el("chat-dock"), preview=el("context-preview"), toggle=el("global-chat");
 const library=el("proof-browser"), graph=el("connections"), home=toggle.parentElement;
 const homeSlot=document.createComment("Chat toolbar position");toggle.before(homeSlot);
 let open=false, queued=false, preferEditor=false,preferBlueprint=true;
 const bp=el("blueprint-panel");
 const blueprintFocus=()=>{preferBlueprint=true;changed();};
 bp.addEventListener("focusin",blueprintFocus);bp.addEventListener("pointerdown",blueprintFocus);
 for(const id of ["atlas","notebook"])el(id).addEventListener("pointerdown",()=>{preferBlueprint=false;changed();});
 new MutationObserver(()=>{preferBlueprint=!bp.hidden;changed();}).observe(bp,{attributes:true,attributeFilter:["hidden"]});
 function useEditor(){preferEditor=true;preferBlueprint=false;changed();}
 el("editor").addEventListener("focusin",useEditor);
 el("editor").addEventListener("pointerdown",useEditor);
 function usePreview(){preferEditor=false;changed();}
 el("verso-pane").addEventListener("pointerdown",usePreview);
 el("tab-verso").addEventListener("click",usePreview);
 window.addEventListener("blur",()=>setTimeout(()=>{if(el("verso-pane").contains(document.activeElement))usePreview();},0));
 function host(){return graph.open ? graph : library.open ? library : document.body;}
 function page(){if(!bp.hidden && (preferBlueprint||el("writing-layout").classList.contains("bp-expanded")))return blueprintContext();if(graph.open)return graphContext();if(library.open)return libraryContext();if(!el("atlas").hidden)return readerContext();return preferEditor?null:publicationContext();}
 function sync(){
  queued=false;
  const parent=host(), header=parent===document.body ? home : parent.querySelector("header.pane-head");
  if(toggle.parentElement!==header){
    if(header===home) homeSlot.after(toggle);
    else header.insertBefore(toggle, parent===graph ? el("map-close") : el("library-expand"));
  }
  if(dock.parentElement!==parent){
    dock.parentElement?.classList.remove("with-chat-dock");
    parent.append(dock);
  }
  parent.classList.toggle("with-chat-dock",open);
  dock.hidden=!open;
  toggle.setAttribute("aria-expanded",String(open));
  if(preview.parentElement!==parent)parent.append(preview);
  if(open)chat.attach(page() || (el("atlas").hidden && !library.open && !graph.open ? editorContext() : null));
 }
 function changed(){if(!queued){queued=true;queueMicrotask(sync);}}
 function close(){open=false;chat.hideContext();sync();toggle.focus({preventScroll:true});}
 function show(){if(!open){open=true;chat.open();}sync();chat.focus();}
 toggle.onclick=()=>{if(open)close();else show();};
 el("chat-close").onclick=close;document.addEventListener("page-context",changed);
 for(const dialog of [graph,library])new MutationObserver(changed).observe(dialog,{attributes:true,attributeFilter:["open"]});
 new MutationObserver(changed).observe(el("atlas"),{attributes:true,attributeFilter:["hidden"]});
 const grip=el("chat-grip");
 function size(w){document.documentElement.style.setProperty("--chat-width",Math.max(260,Math.min(innerWidth*.52,w))+"px")}
 grip.onpointerdown=e=>{grip.setPointerCapture(e.pointerId);e.preventDefault()};
 grip.onpointermove=e=>{if(grip.hasPointerCapture(e.pointerId))size(dock.getBoundingClientRect().right-e.clientX)};
 grip.onkeydown=e=>{if(e.key==="ArrowLeft"||e.key==="ArrowRight"){e.preventDefault();size(dock.clientWidth+(e.key==="ArrowLeft"?24:-24))}};
 return {show,useEditor,usePreview,refresh:changed,isOpen:()=>open,context:()=>open?page():null};
}
