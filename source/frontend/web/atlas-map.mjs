import subjects from "./subjects.json" with {type:"json"};
import terms from "./map-topics.json" with {type:"json"};
export {terms};
export const fmt=n=>Number(n).toLocaleString();
export const bytes=n=>n>=1e9?(n/1e9).toFixed(2)+" GB":n>=1e6?(n/1e6).toFixed(1)+" MB":n>=1000?(n/1000).toFixed(1)+" kB":n+" B";
export const pretty=s=>s.replace(/([a-z0-9])([A-Z])/g,"$1 $2").replace(/_/g," ");
const colors=["#c28b36","#479f92","#9b72a3","#5687ba","#54794e","#cb714a","#936ba7","#967142","#6888ac","#ae9341","#759694","#b55762","#7e9860","#8b7065","#909cbb"];
export const fields=new Map([["other",{name:"No field identified",color:"#9a968a",terms:""}],["unread",{name:"Source not analyzed",color:"#818893",terms:""}]]);
subjects.forEach((s,i)=>{fields.set(s.id,{name:s.label,color:colors[i%colors.length],terms:s.terms});
 s.children.forEach((c,j)=>fields.set(c.id,{name:c.label,color:colors[(i+j*3)%colors.length],parent:s.id,terms:c.terms}));});

const classifiers=new Map([...fields].filter(([,f])=>f.parent).map(([id,f])=>[id,f.terms.split(" ").filter(t=>t.length>=4)]));
function fieldFor(name,dir,tags){
 const path=(dir+"."+name).toLowerCase();
 let winner="",best=0;
 for(const id of tags){const terms=classifiers.get(id);if(!terms)continue;
   let score=0;for(const term of terms){const at=path.lastIndexOf(term);if(at>=0)score=Math.max(score,1+at/(path.length+1)+Math.min(20,term.length)*.05)}
   if(score>best){best=score;winner=id}
 }
 return winner||tags.find(id=>fields.get(id)?.parent)||tags[0]||"other";
}
export function atlasModel(data){
 data.Names??=[];const root={name:"",dir:"",kids:[],parent:null}, dirs=new Map([["",root]]), leaves=[], counts=new Map(), primary=new Map(), topicCounts=Array(terms.length).fill(0);
 const groups=(data.Groups||[]).map((name,id)=>({name,id,size:0,count:0,fields:new Map()}));
 let lines=0,size=0,declarations=0,knownLines=0,knownSize=0,knownDecl=0;
 function directory(path){
   if(dirs.has(path))return dirs.get(path);
   const i=path.lastIndexOf("."),parent=directory(i<0?"":path.slice(0,i)),d={name:path.slice(i+1),dir:path,parent,kids:[]};
   parent.kids.push(d);dirs.set(path,d);return d;
 }
 const byName=new Map();
 for(let i=0;i<data.Names.length;i++){
   const [di,b,l,decl,tag,mask,incoming,g]=data.Values[i],dir=data.Dirs[di],name=data.Names[i],full=(dir?dir+".":"")+name,tags=data.Labels[tag];
   const field=fieldFor(name,dir,tags),parent=directory(dir);
   const n={name,full,parent,field,tags,mask,b,l,decl,incoming,g,id:i};parent.kids.push(n);leaves.push(n);byName.set(full,n);
   if(b>=0){size+=b;knownSize++}if(l>=0){lines+=l;knownLines++}if(decl>=0){declarations+=decl;knownDecl++}
   primary.set(field,(primary.get(field)||0)+1);
   for(const key of tags){let row=counts.get(key);if(!row){row={count:0,lines:0,linesKnown:0,topics:new Uint32Array(terms.length)};counts.set(key,row)}row.count++;if(l>=0){row.lines+=l;row.linesKnown++}
    for(let j=0;j<terms.length;j++)if(mask&(1<<j))row.topics[j]++;}
   for(let k=0;mask && k<terms.length;k++){if(mask&(1<<k))topicCounts[k]++}
   if(groups[g]){const s=groups[g];s.size+=Math.max(0,b);s.count++;s.fields.set(field,(s.fields.get(field)||0)+1)}
 }
 return {data,root,dirs,leaves,byName,counts,primary,groups,topicCounts,size,lines,declarations,knownSize,knownLines,knownDecl};
}
export function groupFile(model,g){
 const leaf=model.byName.get(g.name);
 return g.count===1 && leaf?.g===g.id ? leaf : null;
}

// Recursively split each physical directory, preserving its full hierarchy.
// Layout is calculated only when the size measure changes.
function layout(root,w,h,metric){
 function weigh(n){if(!n.kids){n.weight=metric==="modules"?1:Math.max(1,n[metric]);return n.weight}
   n.weight=n.kids.reduce((v,c)=>v+weigh(c),0);n.kids.sort((a,b)=>b.weight-a.weight||a.name.localeCompare(b.name));return n.weight}
 weigh(root);
 function place(n,x,y,w,h,level){
   n.rect={x,y,w,h};if(!n.kids)return;
   const inset=level===0?0:Math.min(w,h)>.02?.0012:0;
   const title=level>0&&level<3&&w>.075&&h>.09?.021:0;
   n.heading=title>0;
   const kids=n.kids,sums=[0];for(const c of kids)sums.push(sums.at(-1)+c.weight);
   function split(a,b,x,y,w,h){
     if(b-a===1){place(kids[a],x,y,w,h,level+1);return}
     const sum=sums[b]-sums[a],mid=sums[a]+sum/2;let lo=a+1,hi=b-1;
     while(lo<hi){const k=(lo+hi)>>1;if(sums[k]<mid)lo=k+1;else hi=k}
     let m=lo;if(m>a+1&&mid-sums[m-1]<sums[m]-mid)m--;
     const frac=(sums[m]-sums[a])/sum;
     if(w*1.85>=h){split(a,m,x,y,w*frac,h);split(m,b,x+w*frac,y,w*(1-frac),h)}
     else{split(a,m,x,y,w,h*frac);split(m,b,x,y+h*frac,w,h*(1-frac))}
   }
   if(kids.length)split(0,kids.length,x+inset,y+inset+title,Math.max(w-2*inset,w*.45),Math.max(h-2*inset-title,h*.45));
 }
 place(root,0,0,w,h,0);
}
export function moduleCanvas(canvas,mini,tip,model,{read,summary,location}){
 let metric=model.knownSize===model.leaves.length?"b":"modules",colour="field",selection,move,hover,frame=0,destroyed=false,scale=1,ox=0,oy=0,w=1,h=1,matches=null,root=model.root;
 const ctx=canvas.getContext("2d",{alpha:false}),cache=document.createElement("canvas");
 function color(n){if(colour==="dependents"){const v=Math.min(1,Math.log1p(n.incoming)/5);return "hsl("+(190-155*v)+" 46% "+(55-18*v)+"%)"}if(colour==="directory")return colors[Math.max(0,n.g)%colors.length];return fields.get(n.field)?.color||"#8b8b81"}
 function paint(c,width,height,zoom,xo,yo,overview=false){
   c.fillStyle="#242724";c.fillRect(0,0,width,height);
   const sx=width*zoom,sy=height*zoom;
   function draw(n){
    const r=n.rect,x=r.x*sx+xo,y=r.y*sy+yo,a=r.w*sx,b=r.h*sy;
    if(x+a<0||x>width||y+b<0||y>height)return;
    if(!n.kids){c.fillStyle=matches&&!matches[n.id]?"#363a37":color(n);const gap=overview?0:a>4&&b>4?.65:0;c.fillRect(x,y,Math.max(.6,a-gap),Math.max(.6,b-gap));return}
    for(const k of n.kids)draw(k);
    if(!overview&&n!==model.root&&n.heading&&a>70&&b>18){
     c.save();c.beginPath();c.rect(x,y,a,14);c.clip();c.fillStyle="#282b27";c.fillRect(x,y,Math.min(a,c.measureText(pretty(n.name)).width+9),14);c.fillStyle="#f5f3e9";c.fillText(pretty(n.name),x+3,y+10);c.restore();
    }
   }
   c.font="600 10px system-ui";draw(root);
 }
 function redraw(){
   frame=0;if(destroyed||!canvas.clientWidth)return;const dpr=Math.min(2,window.devicePixelRatio||1);
   w=canvas.clientWidth;h=canvas.clientHeight;const aw=Math.round(w*dpr),ah=Math.round(h*dpr);
   if(canvas.width!==aw||canvas.height!==ah){canvas.width=aw;canvas.height=ah}
   ctx.setTransform(dpr,0,0,dpr,0,0);
   const margin=selection&&scale>1?Math.min(30,h*.06,w*.06):0;
   ox=Math.min(margin,Math.max(w-w*scale-margin,ox));oy=Math.min(margin,Math.max(h-h*scale-margin,oy));
   paint(ctx,w,h,scale,ox,oy);
   if(selection?.rect && (!root.dir||selection.full.startsWith(root.dir+"."))){
    const r=selection.rect,l=ox+w*scale*r.x,t=oy+h*scale*r.y,rw=w*scale*r.w,rh=h*scale*r.h;
    if(l<=w&&l+rw>=0&&t<=h&&t+rh>=0){
      // Small files can occupy less than one pixel in a source-bytes treemap.
      const px=Math.max(0,(6-rw)/2),py=Math.max(0,(6-rh)/2);
      const x=Math.max(1,Math.min(w-2,l-px)),y=Math.max(1,Math.min(h-2,t-py));
      const right=Math.max(x+1,Math.min(w-1,l+rw+px)),bottom=Math.max(y+1,Math.min(h-1,t+rh+py));
      ctx.strokeStyle="#17201e";ctx.lineWidth=4;ctx.strokeRect(x,y,right-x,bottom-y);
      ctx.strokeStyle="#ffd48a";ctx.lineWidth=2;ctx.strokeRect(x,y,right-x,bottom-y);
      const label=selection.name+".lean";ctx.font="600 13px system-ui";
      const tw=Math.min(w-8,ctx.measureText(label).width+14),tx=Math.max(4,Math.min(w-tw-4,x+5));
      const inside=right-x>=tw+10 && bottom-y>=30;
      const ty=Math.max(4,Math.min(h-25,inside?y+4:y>=28?y-26:bottom+6));
      if(!inside){ctx.strokeStyle="#ffd48a";ctx.lineWidth=1.5;const pin=Math.min(right,Math.max(x,tx+7));
        ctx.beginPath();ctx.moveTo(pin,ty<y?ty+21:ty);ctx.lineTo(pin,ty<y?y:bottom);ctx.stroke();}
      ctx.fillStyle="#202924";ctx.fillRect(tx,ty,tw,21);ctx.fillStyle="#fff4d7";ctx.fillText(label,tx+7,ty+15,tw-10);
    }
   }
   if(mini.width!==180){mini.width=180;mini.height=98}const mc=mini.getContext("2d");
   if(!cache.width||!cache.height){cache.width=180;cache.height=98;paint(cache.getContext("2d"),180,98,1,0,0,true)}
   mc.drawImage(cache,0,0);mc.strokeStyle="#fff";mc.lineWidth=1.5;mc.strokeRect(-ox/(w*scale)*180+.5,-oy/(h*scale)*98+.5,180/scale-1,98/scale-1);
 }
 function render(){if(!frame&&!destroyed)frame=requestAnimationFrame(redraw)}
 function invalidate(){cache.width=0;cache.height=0;render()}
 function hit(e){const rect=canvas.getBoundingClientRect(),x=(e.clientX-rect.left-ox)/(w*scale),y=(e.clientY-rect.top-oy)/(h*scale);
   let n=root;while(n?.kids){const next=n.kids.find(k=>{const r=k.rect;return x>=r.x&&y>=r.y&&x<=r.x+r.w&&y<=r.y+r.h});if(!next)break;n=next}return n}
 function zoom(f,x=w/2,y=h/2){const next=Math.min(900,Math.max(1,scale*f));ox=x-(x-ox)*next/scale;oy=y-(y-oy)*next/scale;scale=next;tip.hidden=true;render()}
 function directory(n){
   root=n||model.root;selection=null;layout(root,1,1,metric);scale=1;ox=oy=0;tip.hidden=true;location(root,directory);invalidate();
 }
 function fit(n){
   if(!n)return;
   if(n.kids){directory(n);return}
   directory(n.parent);selection=n;
   const r=n.rect,width=canvas.clientWidth||w,height=canvas.clientHeight||h;
   // Keep neighboring files in view, even if a small module occupies a thin strip.
   scale=Math.min(120,Math.max(1,.34/Math.max(r.w,r.h)));
   ox=width*(.5-scale*(r.x+r.w/2));oy=height*(.5-scale*(r.y+r.h/2));
   location(root,directory,n);render();
 }
 function tooltip(e,n){if(!n||n===model.root){tip.hidden=true;return}tip.textContent=n.kids?n.dir:[n.full,fields.get(n.field)?.name||"Unclassified",n.l>=0?fmt(n.l)+" lines":"",n.decl>=0?fmt(n.decl)+" declarations":""].filter(Boolean).join("\n");tip.hidden=false;const r=canvas.getBoundingClientRect();tip.style.left=Math.max(4,Math.min(r.width-tip.offsetWidth-4,e.clientX-r.left+14))+"px";tip.style.top=Math.max(4,Math.min(r.height-tip.offsetHeight-4,e.clientY-r.top+14))+"px"}
 canvas.onwheel=e=>{e.preventDefault();const r=canvas.getBoundingClientRect();zoom(Math.exp(-Math.max(-120,Math.min(120,e.deltaY))*.003),e.clientX-r.left,e.clientY-r.top)}; 
 canvas.onpointerdown=e=>{if(e.button!==0)return;move={x:e.clientX,y:e.clientY,ox,oy,drag:false};canvas.setPointerCapture(e.pointerId)};
 canvas.onpointermove=e=>{if(move){let dx=e.clientX-move.x,dy=e.clientY-move.y;if(Math.abs(dx)+Math.abs(dy)>4)move.drag=true;if(move.drag){ox=move.ox+dx;oy=move.oy+dy;tip.hidden=true;render()}return}hover=hit(e);tooltip(e,hover)};
 canvas.onpointerup=e=>{if(!move)return;const drag=move.drag;move=null;if(!drag){const n=hit(e);if(n?.kids){fit(n)}else if(n){selection=n;tip.hidden=true;render();read(n.full)}}};
 canvas.onpointercancel=()=>{move=null};canvas.onpointerleave=()=>{tip.hidden=true};
 canvas.onkeydown=e=>{if(["+","=","-","Home"].includes(e.key)){e.preventDefault();if(e.key==="Home")fit(model.root);else zoom(e.key==="-"?.6:1.7)}};
 mini.onclick=e=>{const r=mini.getBoundingClientRect();ox=w*(.5-scale*(e.clientX-r.left)/r.width);oy=h*(.5-scale*(e.clientY-r.top)/r.height);render()};
 directory(root);cache.width=0;const resize=new ResizeObserver(render);resize.observe(canvas);render();
 return {metric,zoom,fit,place:()=>({dir:root.dir,mapFile:selection?.full}),select(n){selection=n;render()},color(v){colour=v;invalidate()},size(v){metric=v;directory(root)},
  highlight(fn,report=true){matches=fn?new Uint8Array(model.leaves.length):null;let count=0;const list=[];if(fn)for(const n of model.leaves){if(fn(n)){matches[n.id]=1;count++;if(report&&list.length<12)list.push(n)}}invalidate();if(report)summary(count,list);},
  destroy(){destroyed=true;resize.disconnect();cancelAnimationFrame(frame);tip.hidden=true;for(const k of ["onwheel","onpointerdown","onpointermove","onpointerup","onpointercancel","onpointerleave","onkeydown"])canvas[k]=null;mini.onclick=null}
 };
}
