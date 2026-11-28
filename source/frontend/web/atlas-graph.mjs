import {fields,groupFile,fmt,bytes} from "./atlas-map.mjs";
const ns="http://www.w3.org/2000/svg";
function svg(tag,attrs,text){const n=document.createElementNS(ns,tag);for(const [k,v] of Object.entries(attrs))n.setAttribute(k,v);if(text)n.textContent=text;return n}
export function directoryGraph(host,model,{highlight,inspect,edge}){
 const groups=model.groups.filter(g=>g.count>0);
 const links=model.data.Links||[],total=links.reduce((v,e)=>v+e.Count,0);
 const entryID=groups.find(g=>g.name===model.entry)?.id;
 const entryLinks=links.filter(e=>e.From===entryID||e.To===entryID).slice(0,3);
 // Keep the strongest outgoing import of each directory so small entry modules
 // remain connected to the body of the proof even when their counts are low.
 const strongest=groups.map(g=>links.find(e=>e.From===g.id)).filter(Boolean);
 const visible=Array.from(new Set([...entryLinks,...strongest,...links])).slice(0,55).sort((a,b)=>b.Count-a.Count);const drawn=visible.reduce((v,e)=>v+e.Count,0);
 const max=Math.max(1,...groups.map(g=>g.size||g.count)),compact=groups.length<=9,w=compact?660:1000;
 const connected=new Set(visible.flatMap(e=>[e.From,e.To])),main=groups.filter(g=>connected.has(g.id)),rest=groups.filter(g=>!connected.has(g.id));
 const bottom=compact?Math.max(220,main.length*34):(rest.length?366:440)+Math.max(0,main.length-28)*5;
 const columns=6, shelfRows=Math.ceil(rest.length/columns), h=bottom+40+(shelfRows?shelfRows*66:0);

 const byID=new Map(),container=svg("svg",{viewBox:"0 0 "+w+" "+h,role:"group","aria-label":"Project imports. Arrows point from a file or directory to the one it imports."});
 const defs=svg("defs",{}),marker=svg("marker",{id:"directory-head",viewBox:"0 0 10 8",refX:9,refY:4,markerWidth:7,markerHeight:6,orient:"auto",markerUnits:"userSpaceOnUse"});marker.append(svg("path",{d:"M0 0L10 4L0 8Z",fill:"currentColor"}));defs.append(marker);container.append(defs);
 for(const [i,g] of groups.entries()){
   const j=main.indexOf(g),a=Math.PI*2*Math.max(j,0)/Math.max(1,main.length),id=rest.indexOf(g);
   const x=j<0?35+(w-70)*((id%columns)+.5)/Math.min(columns,rest.length-Math.floor(id/columns)*columns):w*.5+Math.cos(a)*w*.31;
   const y=j<0?bottom+40+Math.floor(id/columns)*66:bottom*.5+Math.sin(a)*(bottom*.36);
   const file=groupFile(model,g);
   byID.set(g.id,{g,file,x,y,r:compact?(file?12:19):6+18*Math.sqrt((g.size||g.count)/max),field:[...g.fields].sort((a,b)=>b[1]-a[1])[0]?.[0]||"other"});
 }
 // A finite relaxation on the visible directories ends before the graph is drawn.
 for(let t=0;t<125;t++){
   const f=new Map(main.map(g=>[g.id,[0,0]]));
   for(let i=0;i<main.length;i++){
    const a=byID.get(main[i].id);for(const g of main.slice(i+1)){const b=byID.get(g.id),dx=b.x-a.x,dy=b.y-a.y,ds=Math.max(10,Math.hypot(dx,dy)),force=3300/(ds*ds);f.get(a.g.id)[0]-=dx/ds*force;f.get(a.g.id)[1]-=dy/ds*force;f.get(b.g.id)[0]+=dx/ds*force;f.get(b.g.id)[1]+=dy/ds*force}
   }
   for(const e of visible){const a=byID.get(e.From),b=byID.get(e.To);if(!a||!b)continue;const dx=b.x-a.x,dy=b.y-a.y,k=.005*Math.log2(2+e.Count);f.get(e.From)[0]+=dx*k;f.get(e.From)[1]+=dy*k;f.get(e.To)[0]-=dx*k;f.get(e.To)[1]-=dy*k}
   for(const g of main){const n=byID.get(g.id),v=f.get(g.id);n.x=Math.min(w-83,Math.max(83,n.x+v[0]));n.y=Math.min(bottom-15,Math.max(38,n.y+v[1]))}
 }
 // Fit the connected region to the available plot before clearing label collisions.
 if(main.length>2){
   const active=main.map(g=>byID.get(g.id)),xs=active.map(n=>n.x),ys=active.map(n=>n.y);
   const left=Math.min(...xs),top=Math.min(...ys),dx=Math.max(1,Math.max(...xs)-left),dy=Math.max(1,Math.max(...ys)-top);
   const xOrder=new Map(active.slice().sort((a,b)=>a.x-b.x).map((n,i)=>[n,i/(active.length-1)]));
   const yOrder=new Map(active.slice().sort((a,b)=>a.y-b.y).map((n,i)=>[n,i/(active.length-1)]));
   for(const n of active){n.x=80+(w-160)*(.55*xOrder.get(n)+.45*(n.x-left)/dx);n.y=39+(bottom-83)*(.40*yOrder.get(n)+.60*(n.y-top)/dy)}
 }
 // Spread adjacent labels after relaxation. Horizontal distance includes text.
 const nodes=[...byID.values()],layout=main.map(g=>byID.get(g.id));for(let k=0;k<35;k++)for(let i=0;i<layout.length;i++)for(let j=i+1;j<layout.length;j++){const a=layout[i],b=layout[j], dx=b.x-a.x,dy=b.y-a.y;
  const gap=Math.min(130,38+(a.g.name.split(".").at(-1).length+b.g.name.split(".").at(-1).length)*2.3);
  if(Math.abs(dx)<gap&&Math.abs(dy)<Math.max(32,a.r+b.r+12)){
    const sign=dy>=0?1:-1;a.y=Math.max(34,a.y-sign*1.3);b.y=Math.min(h-33,b.y+sign*1.3);
    a.x=Math.max(65,Math.min(w-65,a.x-(dx>=0?1:-1)*.6));b.x=Math.max(65,Math.min(w-65,b.x+(dx>=0?1:-1)*.6));
  }}
 // In small acyclic graphs, read imports left to right, placing dependencies in the next column.
 if(compact&&main.length){
   const incoming=new Map(main.map(g=>[g.id,0])),depth=new Map(main.map(g=>[g.id,0]));
   for(const e of visible)incoming.set(e.To,incoming.get(e.To)+1);
   const queue=main.filter(g=>!incoming.get(g.id)).map(g=>g.id);
   for(let i=0;i<queue.length;i++)for(const e of visible.filter(e=>e.From===queue[i])){
     depth.set(e.To,Math.max(depth.get(e.To),depth.get(e.From)+1));incoming.set(e.To,incoming.get(e.To)-1);
     if(!incoming.get(e.To))queue.push(e.To);
   }
   const last=Math.max(...depth.values());
   if(queue.length===main.length&&last>0&&last<=4){
     for(let d=0;d<=last;d++){
       const level=main.filter(g=>depth.get(g.id)===d).sort((a,b)=>b.count-a.count||a.name.localeCompare(b.name));
       level.forEach((g,i)=>{const n=byID.get(g.id);n.x=75+(w-150)*d/last;n.y=24+(bottom-38)*(i+.5)/level.length;});
     }
   }
 }
 const paths=[],marks=[],linkLayer=svg("g",{});container.append(linkLayer);let pinned=null,drag=null;
 function emphasize(id){for(const {e,line} of paths)line.classList.toggle("dim",id!=null&&e.From!==id&&e.To!==id);for(const {n,el} of marks)el.classList.toggle("dim",id!=null&&n.g.id!==id&&!visible.some(e=>(e.From===id&&e.To===n.g.id)||(e.To===id&&e.From===n.g.id)))}
 for(const e of visible){
  const line=svg("g",{class:"network-edge",role:"button",tabindex:"0","aria-label":model.data.Groups[e.From]+" imports "+model.data.Groups[e.To]});
  const path=svg("path",{"marker-end":"url(#directory-head)","stroke-width":.8+3*Math.sqrt(e.Count/(visible[0]?.Count||1))}),hit=svg("path",{class:"wide-target"});
  line.append(svg("title",{},model.data.Groups[e.From]+" → "+model.data.Groups[e.To]+" · "+fmt(e.Count)+" imports"),hit,path);line.onclick=()=>edge(e);line.onkeydown=ev=>{if(ev.key==="Enter"||ev.key===" "){ev.preventDefault();edge(e)}};linkLayer.append(line);paths.push({line,e,path,hit});
 }
 function draw(){for(const {n,el} of marks)el.setAttribute("transform","translate("+n.x+" "+n.y+")");
  for(const {e,path,hit} of paths){const a=byID.get(e.From),b=byID.get(e.To),dx=b.x-a.x,dy=b.y-a.y,d=Math.max(1,Math.hypot(dx,dy)),ux=dx/d,uy=dy/d,offset=Math.min(17,d*.12);
   const cmd="M"+(a.x+ux*a.r)+" "+(a.y+uy*a.r)+" Q"+((a.x+b.x)/2-uy*offset)+" "+((a.y+b.y)/2+ux*offset)+" "+(b.x-ux*(b.r+3))+" "+(b.y-uy*(b.r+3));path.setAttribute("d",cmd);hit.setAttribute("d",cmd)}}
 function select(id){
  pinned=id;emphasize(id);
  for(const {n,el} of marks){el.classList.toggle("active",n.g.id===id);el.setAttribute("aria-expanded",String(n.g.id===id));}
 }
 function pin(n){highlight(n.g.id);inspect(n.g)}
 for(const n of nodes){
  const base=n.g.name.split(".").at(-1),label=base+(n.file?".lean":"/");
  const kind=n.file?"file":"directory",g=svg("g",{class:"network-node",tabindex:"0",role:"button","aria-label":label+" — "+kind,
    "aria-expanded":"false","aria-controls":"atlas-edge-files","data-name":n.g.name,"data-kind":kind});
  const color=fields.get(n.field)?.color||"#898778";
  const mark=svg("circle",{r:n.r,fill:color,class:"network-disc"});
  if(n.g.name===model.entry)g.append(svg("circle",{r:n.r+3,class:"entry-ring"}));
  g.append(svg("title",{},label+" · "+(n.file?"Lean source file":fmt(n.g.count)+" Lean files")+" · "+bytes(n.g.size)),mark,
    svg("text",{y:n.r+16,"text-anchor":"middle"},label));
  if(compact&&!n.file)g.append(svg("text",{y:n.r+31,"text-anchor":"middle",class:"network-count"},fmt(n.g.count)+(n.g.count===1?" file":" files")));
  container.append(g);marks.push({n,el:g});
  let dragged=false;
  g.onclick=()=>{if(!dragged)pin(n);dragged=false;};
  g.onpointerenter=()=>{if(!drag){emphasize(n.g.id);highlight(n.g.id)}};
  g.onpointerleave=()=>{if(!drag){emphasize(pinned);highlight(pinned)}};
  g.onpointerdown=e=>{if(e.button!==0)return;dragged=false;drag={n,x:e.clientX,y:e.clientY,moved:false};g.setPointerCapture(e.pointerId)};
  g.onpointermove=e=>{if(!drag||drag.n!==n)return;if(Math.abs(e.clientX-drag.x)+Math.abs(e.clientY-drag.y)>3)drag.moved=true;if(drag.moved){const p=new DOMPoint(e.clientX,e.clientY).matrixTransform(container.getScreenCTM().inverse());n.x=Math.max(38,Math.min(w-38,p.x));n.y=Math.max(30,Math.min(h-29,p.y));draw()}};
  g.onpointerup=()=>{dragged=!!drag?.moved;drag=null};
  g.onpointercancel=()=>{dragged=true;drag=null};
  g.onkeydown=e=>{if(e.key==="Enter"||e.key===" "){e.preventDefault();pin(n)}};
 }
 host.classList.toggle("compact-network",compact);
 draw();host.replaceChildren(container);
 return {total,drawn,shown:visible.length,select,clear(){select(null)}};
}
