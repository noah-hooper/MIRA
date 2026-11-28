import {api} from './desktop.mjs';

import {selectLibrarySection} from "./library-sections.mjs";

export function mountBookmarks({el, make, getDoc, openRecord, openFile, location}) {
  const dialog=el('bookmark-dialog'), title=el('bookmark-title'), body=el('bookmark-body'), status=el('bookmark-status');
  let shelf={folders:[],entries:[]}, folder='', selected='', epoch=0, listEpoch=0;
  const button=(label,action)=>{const b=make('button',label);b.type='button';b.onclick=action;return b;};
  const folders=el("bookmark-folders"), filter=el("bookmark-filter"), pageStatus=el("bookmark-page-status"), detail=el("saved-detail"), library=el("proof-browser");
  const labels={"reader-location":"Proof location","repository-proof":"Theorem",proof:"Mathlib theorem",file:"File location",project:"Project",directory:"Library record",online:"Repository",package:"Package"};
  async function read(){return api('bookmarks',{action:'list'});}
  function display(heading){title.textContent=heading;body.replaceChildren();status.textContent='';if(!dialog.open)dialog.showModal();}
  function field(label,value){const box=make('label',label),input=make('input');input.value=value||'';box.append(input);return [box,input];}
  async function update(q){shelf=await api('bookmarks',{doc:getDoc(),...q});}
  async function form(record,existing=false){
    const turn=++epoch;display(existing?'Edit bookmark':'Save bookmark');
    try{const result=await read();if(turn!==epoch||!dialog.open)return;shelf=result;
      const f=make('form'),[nameBox,name]=field('Name',record.title),[folderBox,path]=field('Folder',existing?record.folder:folder),choices=make('datalist');
      choices.id='saved-folder-options';for(const value of shelf.folders){const opt=make('option');opt.value=value;choices.append(opt);}
      path.setAttribute('list',choices.id);path.placeholder='Bookmarks';name.required=true;name.maxLength=1000;path.maxLength=500;
      const note=make('small','Use / to create subfolders, for example Algebra/Number theory.','subtle');const save=make('button','Save');save.type='submit';save.className='primary';
      f.append(nameBox,folderBox,choices,note,save);f.onsubmit=async e=>{e.preventDefault();save.disabled=true;
        try{await update({...record,action:existing?'move':'save',title:name.value.trim(),folder:path.value.trim()});folder=path.value.trim().split('/').map(x=>x.trim()).join('/');dialog.close();if(library.open && library.dataset.section==='bookmarks')paint();}
        catch(error){status.textContent=error.message;}finally{save.disabled=false;}};
      body.append(f);name.focus();name.select();
    }catch(e){status.textContent=e.message;}
  }
  function paint(){
    const counts=new Map();
    for(const entry of shelf.entries){
      let path="";
      for(const part of entry.folder.split("/").filter(Boolean)){
        path=path?path+"/"+part:part;counts.set(path,(counts.get(path)||0)+1);
      }
    }
    folders.replaceChildren(new Option("All bookmarks ("+shelf.entries.length+")",""),...shelf.folders.map(p=>new Option(p+" ("+(counts.get(p)||0)+")",p)));
    folders.value=folder;
    const query=filter.value.trim().toLowerCase();
    const items=shelf.entries.filter(b=>(!folder || b.folder===folder || b.folder.startsWith(folder+"/")) && [b.title,b.folder,b.item?.module,b.item?.name,b.item?.file,b.path,labels[b.kind]].filter(Boolean).join(" ").toLowerCase().includes(query));
    if(!items.some(b=>b.key===selected))selected=items[0]?.key||"";
    const list=el("saved-list");list.replaceChildren();
    for(const b of items){
      const row=button(b.title,()=>select(b));
      row.dataset.key=b.key;row.append(make("small",[labels[b.kind]||b.kind,b.folder].filter(Boolean).join(" · ")));list.append(row);
    }
    pageStatus.textContent=items.length===0?(query?"No matching bookmarks.":folder?"This folder is empty.":"Save a proof or a file location to see it here.") : items.length+" bookmark"+(items.length===1?"":"s");
    select(items.find(b=>b.key===selected));
  }
  function select(entry){
    selected=entry?.key||"";
    for(const row of el("saved-list").children)row.setAttribute("aria-pressed",String(row.dataset.key===selected));
    detail.replaceChildren();detail.hidden=!entry;
    if(entry){
      const item=entry.item||{}, location=entry.kind==="file"?entry.path+" · line "+entry.line:item.module||item.file||item.repository||item.code||item.authors;
      detail.append(make("h3",entry.title),make("p",[labels[entry.kind],entry.folder].filter(Boolean).join(" · "),"subtle"));
      if(location)detail.append(make("p",location));
      if(item.description)detail.append(make("p",item.description));
      detail.append(button("Open",async()=>{try{if(entry.kind==="file")await openFile(entry);else await openRecord(entry);}catch(e){pageStatus.textContent=e.message;}}),
        button("Edit",()=>form(entry,true)),button("Remove",async()=>{try{await update({action:"remove",key:entry.key});paint();}catch(e){pageStatus.textContent=e.message;}}));
    }
    document.dispatchEvent(new Event("page-context"));
  }
  el("bookmark-folder-new").onclick=()=>{
    display("New bookmark folder");
    const f=make("form"),[box,input]=field("Folder name",folder?folder+"/":""),save=make("button","Create folder");
    input.required=true;save.type="submit";f.append(box,save);body.append(f);input.focus();
    f.onsubmit=async e=>{e.preventDefault();save.disabled=true;
      try{await update({action:"folder",folder:input.value.trim()});folder=input.value.trim().split("/").map(x=>x.trim()).join("/");filter.value="";dialog.close();paint();}
      catch(err){status.textContent=err.message;}finally{save.disabled=false;}};
  };
  folders.onchange=()=>{folder=folders.value;paint();};filter.oninput=paint;
  async function open(){
    const turn=++listEpoch;el("open-menu").open=false;selectLibrarySection(el,"bookmarks");
    if(!library.open)library.showModal();filter.focus();
    try{const result=await read();if(turn===listEpoch && library.open && library.dataset.section==="bookmarks"){shelf=result;paint();}}
    catch(e){if(turn===listEpoch)pageStatus.textContent=e.message;}
  }
  el('open-bookmarks').onclick=open;el('catalog-bookmarks').onclick=open;el('close-bookmarks').onclick=()=>dialog.close();dialog.addEventListener('close',()=>epoch++);
  el('bookmark-file').onclick=()=>{el('open-menu').open=false;const item=location();if(item)form({kind:'file',title:item.title,line:item.line});};
  return {save:(item,kind)=>form({kind,item,title:item.title||item.name}),open};
}
