import {api} from "./desktop.mjs";
import {areaNames as areas} from "./subject-tabs.mjs";
import {mountProjectReader} from "./project-reader.mjs";


function element(tag,text,cls){const n=document.createElement(tag);if(text)n.textContent=text;if(cls)n.className=cls;return n;}
function button(label,run){const b=element("button",label);b.type="button";b.onclick=run;return b;}
const tail=n=>n.split(".").slice(-2).join(".");
export function connectionMap({el,current,openLocal,openCatalog,openProject,openPublication,bookmark,explorerBridge}){
 const reader=mountProjectReader({el,current,openLocal,openCatalog,openPublication,bookmark,explorerBridge,openProof:q=>load(q)});
 el("menu-recording").onclick=()=>reader.openPack();
 el("atlas-open").onclick=()=>reader.toggle();
 const dialog=el("connections"),canvas=el("map-canvas"),detail=el("map-detail"),search=el("map-search"),matches=el("map-matches");
 let data,source={},focus="",controller,related=new Map(),batch=40;
 const nodes=()=>data?.Nodes||{};
 const name=k=>nodes()[k]?.Name||nodes()[k]?.Module||k;
 function index(){
   related=new Map();
   for(const edge of data.Edges||[]){
     for(const key of [edge.From,edge.To]){
       if(!related.has(key))related.set(key,[]);
       related.get(key).push(edge);
     }
   }
 }
 function select(k){
   queueMicrotask(()=>dialog.dispatchEvent(new CustomEvent("page-context",{bubbles:true})));
   focus=k;paint();
   const n=nodes()[k];
   if((source.repository||data.Large&&n?.Path&&source.module!==n.Module)&&n?.Name &&
      (source.name!==n.Name||source.module!==n.Module))load({...source,module:n.Module,name:n.Name,file:n.Path},false);
 }
 function renderDiagram(keys,links,selected,choose){
   canvas.replaceChildren();if(!keys.length)return;
   const center=keys[0],others=keys.slice(1);
   const w=canvas.clientWidth||640, compact=w<480;
   const cols=compact?2:Math.min(4,Math.max(2,Math.floor(w/150)));
   const ring=!compact && others.length>2;
   const rows=Math.ceil(others.length/cols);
   const height=ring?Math.min(460,Math.max(290,w*.66)):others.length?116+rows*64:98;
   canvas.style.height=height+"px";
   const pos=new Map([[center,[w/2,ring?height/2:43]]]);
   others.forEach((k,i)=>{
     if(ring){const angle=(i/others.length)*2*Math.PI-Math.PI/2;
       pos.set(k,[w/2+Math.cos(angle)*w*.325,height/2+Math.sin(angle)*(height/2-26)]);}
     else{const row=Math.floor(i/cols),count=Math.min(cols,others.length-row*cols);pos.set(k,[(i%cols+.5)*w/count,124+row*64]);}
   });
   const ns="http://www.w3.org/2000/svg",svg=document.createElementNS(ns,"svg");svg.classList.add("map-lines");svg.setAttribute("aria-hidden","true");canvas.append(svg);
   for(const [a,b] of links){
     if(!pos.has(a)||!pos.has(b))continue;
     const [x,y]=pos.get(a),[u,v]=pos.get(b),p=document.createElementNS(ns,"path");
     p.classList.toggle("active",a===selected||b===selected);p.setAttribute("d","M "+x+" "+y+" C "+x+" "+(y+30)+" "+u+" "+(v-34)+" "+u+" "+v);svg.append(p);
   }
   for(const [k,[x,y]] of pos){
     const full=name(k),b=button(tail(full),()=>choose(k));b.className="map-node";
     const area=areas.get(nodes()[k]?.Areas?.[0])||"Unclassified";
     b.dataset.tone=String([...areas.values()].indexOf(area)%4);b.classList.toggle("central",k===selected);b.title=full+(area!=="Unclassified"?" · "+area:"");b.setAttribute("aria-label",full);b.style.left=x+"px";b.style.top=y+"px";
     b.style.maxWidth=(k===center?w*.65:w/cols-10)+"px";canvas.append(b);
   }
 }
 function sourceButton(n){
   if(!n?.Path)return null;
   return button("Read source",()=>reader.open({...source,catalog:!!source.repository,module:n.Module,name:n.Name,line:n.Line}));
 }
 function paint(){
   if(!data||!dialog.open)return;
   const all=Object.entries(nodes());
   el("map-status").textContent=data.Note;
   detail.replaceChildren();matches.replaceChildren();
   if(!nodes()[focus])focus=data.Focus||all.find(([,n])=>n.Name)?.[0]||all[0]?.[0]||"";
   const q=search.value.trim().toLowerCase(),options=all.filter(([,n])=>!!n.Name).map(([k,n])=>[k,n.Name]);
   options.sort((a,b)=>a[1].localeCompare(b[1]));
   if(q){const filtered=options.filter(([,label])=>label.toLowerCase().includes(q));
     for(const [k,label] of filtered.slice(0,12))matches.append(button(label,()=>{search.value="";select(k);}));
     if(!filtered.length)matches.textContent="No matches in this view.";
   }
     const n=nodes()[focus],edges=related.get(focus)||[];
     const peers=[...new Set(edges.map(e=>e.From===focus?e.To:e.From))].filter(k=>k!==focus&&nodes()[k]).slice(0,8);
     renderDiagram(focus?[focus,...peers]:[],peers.map(k=>[focus,k]),focus,select);
     if(!n)return;
     detail.append(element("small",[n.Kind,n.State,n.Module].filter(Boolean).join(" · "),"subtle"),element("h3",n.Name||n.Module));
     if(n.Statement&&n.Statement!==n.Name)detail.append(element("pre",n.Statement,"map-statement"));
     const labels=(n.Areas||[]).map(id=>areas.get(id)).filter(Boolean);if(labels.length)detail.append(element("p",labels.join(" · "),"subtle"));
     const jump=sourceButton(n);if(jump)detail.append(jump);
     if(!edges.length)detail.append(element("p","No dependency links recorded for this selection.","subtle"));
     for(const direction of ["Uses","Used by"]){
       const subset=edges.filter(e=>direction==="Uses"?e.From===focus:e.To===focus);
       if(!subset.length)continue;
       const list=element("details");list.open=true;list.append(element("summary",direction+" ("+subset.length+")"));
       for(const e of subset.slice(0,batch)){const k=direction==="Uses"?e.To:e.From;list.append(button(name(k)+" · "+e.Reason,()=>select(k)));const at=data.Sites?.[e.From+"\n"+e.To],owner=nodes()[e.From];if(at&&owner?.Path)list.append(button("Read use on line "+at,()=>reader.open({...source,catalog:!!source.repository,name:"",module:owner.Module,line:at})));}
       if(subset.length>batch)list.append(button("Show more",()=>{batch+=40;paint();}));detail.append(list);
     }
 }
 async function load(query,reset=true,action=""){
   controller?.abort();const ctrl=new AbortController();controller=ctrl;source=query;
   if(!dialog.open)dialog.showModal();el("map-status").textContent=action?"Analyzing with Lean…":"Reading project connections…";
   if(reset){data=null;focus="";batch=40;search.value="";canvas.replaceChildren();matches.replaceChildren();detail.replaceChildren();}
   el("map-analyze").hidden=el("map-analyze-file").hidden=el("map-open-project").hidden=true;el("map-cancel").hidden=false;
   try{
     const out=await api("connections",{doc:current().doc,source:current().source,line:current().line,...query,action},ctrl.signal);
     if(ctrl.signal.aborted||!dialog.open)return;data=out;
     if(out.Focus&&(reset||!focus||query.repository))focus=out.Focus;
     el("map-title").textContent="Connections · "+out.Title;source.revision=out.Revision;index();paint();
   }catch(e){if(!ctrl.signal.aborted)el("map-status").textContent=e.message;}
   finally{if(controller===ctrl){controller=null;el("map-cancel").hidden=true;el("map-analyze").hidden=el("map-analyze-file").hidden=!data?.Analyzable;el("map-open-project").hidden=!query.repository||!data||data.Revision===current().bundledRevision && query.repository.endsWith("/leanprover-community/mathlib4");}}
 }
 el("map-close").onclick=()=>dialog.close();dialog.onclose=()=>{controller?.abort();data=null;related.clear();canvas.replaceChildren();detail.replaceChildren();matches.replaceChildren();};
 el("map-cancel").onclick=()=>{controller?.abort();el("map-status").textContent="Canceled.";};
 el("map-project").onclick=()=>reader.open({...source, catalog:!!source.repository,module:nodes()[focus]?.Module||source.module,name:nodes()[focus]?.Name});
 search.oninput=()=>{batch=40;paint();};
 el("map-analyze").onclick=()=>load(source,false,"analyze");el("map-analyze-file").onclick=()=>load(source,false,"analyze-file");
 el("map-open-project").onclick=async()=>{try{el("map-open-project").disabled=true;el("map-status").textContent="Opening project source…";if(await openProject(source,nodes()[focus])){el("proof-browser").close();dialog.close();await reader.open();}}catch(e){el("map-status").textContent=e.message;}finally{el("map-open-project").disabled=false;}};
 let lastWidth=0;new ResizeObserver(()=>{if(canvas.clientWidth!==lastWidth){lastWidth=canvas.clientWidth;if(data)paint();}}).observe(canvas);
 return {edition:reader.edition,visitAnchor:reader.visitAnchor,activeAnchor:reader.activeAnchor,readerContext:reader.chatContext,editorChanged:reader.editorChanged,graphContext:()=>{
  const item=nodes()[focus],range=item?.Name||item?.Module||"Connections",passage=detail.innerText.slice(0,8000);
  const saved={...source},key=focus;
  return {repository:saved.repository,chatTitle:saved.repository?.split("/").at(-1),page:true,scope:"file",doc:current().doc,file:item?.Path||range,range,passage,nearby:passage,readings:passage+"\n"+(data?.Edges||[]).filter(e=>e.To===focus||e.From===focus).slice(0,45).map(e=>name(e.From)+" uses "+name(e.To)+" "+e.Reason).join("\n"),revisit:async()=>{await load(saved);if(nodes()[key])select(key)}};
 },open:query=>query?.project?reader.open(query):load(query||{}),close:()=>{if(dialog.open)dialog.close();}};
}
