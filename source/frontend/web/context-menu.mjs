import {api} from "./desktop.mjs";

export function mountContextMenu({el, current, definition, references, rename, capture, connections, notify}) {
  const menu=document.createElement("div");
  menu.className="mira-context-menu"; menu.setAttribute("role","menu");menu.hidden=true;
  document.body.append(menu);
  let restore;
  function close(focus=false){menu.hidden=true;if(focus)restore?.focus();}
  async function open(target,x,y,keyboard){
    const row=target.closest("[data-project-path]"), cm=target.closest("#editor .cm-editor");
    const field=target.closest('textarea,input[type="text"],input:not([type]),input[type="search"],input[type="url"]');
    const selection=String(window.getSelection()||"");
    if(!row&&!cm&&!field&&!selection)return false;
    restore=cm?current().editor?.view.contentDOM:row||field||document.activeElement;
    menu.replaceChildren();
    const item=(label,run,enabled=true)=>{
      const b=document.createElement("button");b.type="button";b.textContent=label;b.setAttribute("role","menuitem");b.disabled=!enabled;b.tabIndex=-1;
      b.onclick=async()=>{close(true);try{await run();}catch(e){notify(e.message);}};
      menu.append(b);
    };
    if(row){
      const path=row.dataset.projectPath,doc=current().doc;
      if(row.dataset.projectDir!=="true")item("Rename file…",()=>rename(path));
      item("Copy path",async()=>{const out=await api("folder/file-tools",{doc,path,action:"path"});await navigator.clipboard.writeText(out.path);});
      item("Show in File Explorer",()=>api("folder/file-tools",{doc,path,action:"reveal"}));
    }else if(cm && current().editor){
      const {editor}=current(), view=editor.view;
      const pos=keyboard?view.state.selection.main.head:view.posAtCoords({x,y})??view.state.selection.main.head;
      const sel=view.state.selection.main;
      if(!keyboard && (pos<sel.from||pos>sel.to||sel.empty))view.dispatch({selection:{anchor:pos}});
      const range=view.state.selection.main,text=view.state.sliceDoc(range.from,range.to);
      const snapshot=view.state.doc;
      const insert=value=>{if(current().editor!==editor||view.state.doc!==snapshot)throw Error("The file changed. Select the text again.");
        view.dispatch({changes:{from:range.from,to:range.to,insert:value},selection:{anchor:range.from+value.length},userEvent:"input"});};
      item("Undo",()=>editor.undo(),editor.canUndo());item("Redo",()=>editor.redo(),editor.canRedo());
      item("Cut",async()=>{await navigator.clipboard.writeText(text);insert("");},!!text);
      item("Copy",()=>navigator.clipboard.writeText(text),!!text);item("Paste",async()=>insert(await navigator.clipboard.readText()));
      item("Select all",()=>view.dispatch({selection:{anchor:0,head:view.state.doc.length}}));
      if(capture)item("Add selection to current note",()=>capture(text,view.state.doc.lineAt(range.from).number),!!text);
      if(connections)item("View connections",()=>connections(view.state.doc.lineAt(pos).number));
      item("Go to definition",()=>definition(pos));item("Find project references",()=>{view.dispatch({selection:{anchor:pos}});references();});
    }else if(field && typeof field.selectionStart==="number"){
      const start=field.selectionStart,end=field.selectionEnd,text=field.value.slice(start,end), editable=!field.readOnly&&!field.disabled;
      const replace=v=>{field.setRangeText(v,start,end,"end");field.dispatchEvent(new Event("input",{bubbles:true}));};
      item("Cut",async()=>{await navigator.clipboard.writeText(text);replace("");},editable&&!!text);
      item("Copy",()=>navigator.clipboard.writeText(text),!!text);
      item("Paste",async()=>replace(await navigator.clipboard.readText()),editable);
      item("Select all",()=>field.select());
    }else if(selection){item("Copy",()=>navigator.clipboard.writeText(selection));}
    else return false;
    (target.closest("dialog[open]")||document.body).append(menu);
    menu.hidden=false;menu.style.left="0px";menu.style.top="0px";
    menu.style.left=Math.max(0,Math.min(x,innerWidth-menu.offsetWidth-4))+"px";
    menu.style.top=Math.max(0,Math.min(y,innerHeight-menu.offsetHeight-4))+"px";
    menu.querySelector("button:enabled")?.focus();return true;
  }
  document.addEventListener("contextmenu",e=>{
    const t=e.target;if(!(t instanceof Element))return;
    if(t.closest("#editor .cm-editor,[data-project-path],textarea,input")||String(window.getSelection()||"")){
      e.preventDefault();open(t,e.clientX,e.clientY,false).catch(err=>notify(err.message));
    }
  },true);
  document.addEventListener("keydown",e=>{
    if(!menu.hidden){
      const items=[...menu.querySelectorAll("button:enabled")],i=items.indexOf(document.activeElement);
      if(e.key==="Escape"){e.preventDefault();e.stopPropagation();close(true);}
      else if(["ArrowDown","ArrowUp","Home","End"].includes(e.key)){e.preventDefault();items[e.key==="Home"?0:e.key==="End"?items.length-1:(i+(e.key==="ArrowDown"?1:-1)+items.length)%items.length]?.focus();}
      else if(e.key==="Tab")close(true);
      return;
    }
    if(e.key!=="ContextMenu" && !(e.shiftKey&&e.key==="F10"))return;
    const t=e.target;if(!t.closest?.("#editor .cm-editor,[data-project-path],textarea,input"))return;
    e.preventDefault();const box=t.closest(".cm-editor")?current().editor.view.coordsAtPos(current().editor.view.state.selection.main.head):t.getBoundingClientRect();
    open(t,box?.left||0,box?.bottom||0,true).catch(err=>notify(err.message));
  },true);
  document.addEventListener("pointerdown",e=>{if(!menu.hidden&&!menu.contains(e.target))close();},true);
  addEventListener("blur",()=>close());addEventListener("resize",()=>close());
}
