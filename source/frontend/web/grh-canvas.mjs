import {sourceAtlas, sourceRows, dependencyColors, PAGE_LINES, LINE_HEIGHT, COLUMN_WIDTH, COLUMN_GAP, FILE_HEADER, COLUMN_HEADER, FILE_PAD} from "./grh-model.mjs";

import {sourceLink, bundleLinks} from "./grh-map-links.mjs";

export function proofCanvas(canvas, model, hooks) {
  const {g,layout}=model, ctx=canvas.getContext("2d");
  let aspect=canvas.clientWidth/Math.max(1,canvas.clientHeight),atlas=sourceAtlas(model,aspect),atWhole=true;
  const camera={x:0,y:0,s:1,frame:layout.root}, hits=[];
  let mode="map", selected=-1, connection=null, transitive=true, lines=true, width=0,height=0;
  let colors=dependencyColors(model,-1,true), raf=0,drag=null,lastTap=0,disposed=false,initial=true;
  const markers=document.createElement("div");markers.className="gx-markers";canvas.after(markers);
  const markerButtons=new Map();
  let noteIds=new Map(), noteEdges=new Map(), badges=[], hover=null, hoverId=-1, mapWires=[], mapCaption="", lastTarget="";
  const screen=(x,y,s,w,h)=>({x,y,w:w*s,h:h*s});
  const visible=r=>r.x+r.w>=0 && r.y+r.h>=0 && r.x<width && r.y<height;
  const inside=(r,x,y)=>x>=r.x && y>=r.y && x<=r.x+r.w && y<=r.y+r.h;
  const sx=x=>(x-camera.x)*camera.s+width/2, sy=y=>(y-camera.y)*camera.s+height/2;
  const invalidate=()=>{if(!raf&&!disposed)raf=requestAnimationFrame(draw)};
  function fit(box) {
    if (!box) return;
    atWhole=false;camera.x=box.x+box.w/2;camera.y=box.y+box.h/2;
    camera.s=Math.min(Math.max(100,width-34)/Math.max(1,box.w),Math.max(110,height-34)/Math.max(1,box.h));
    invalidate();
  }
  function whole(){camera.frame=layout.root;fit(mode==="map"?atlas.root:frameBox(camera.frame));atWhole=true;}
  function frameBox(fi){const f=layout.frames[fi];return {x:0,y:0,w:f.W,h:f.H};}
  function childSpace(it) {
    const child=layout.frames[it[6]], s=Math.min((it[4]-12)/(child.W+16),(it[5]-33)/(child.H+16));
    return {s,x:it[2]+(it[4]-child.W*s)/2,y:it[3]+23+(it[5]-25-child.H*s)/2};
  }
  function up(fitParent=false) {
    const parent=layout.frames[camera.frame].up;
    if(!parent)return false;
    const p=parent[0],it=layout.frames[p].it[parent[1]],loc=childSpace(it);
    camera.x=loc.x+camera.x*loc.s;camera.y=loc.y+camera.y*loc.s;camera.s/=loc.s;camera.frame=p;
    if(fitParent)fit(frameBox(p));invalidate();return true;
  }
  function zoom(factor,x=width/2,y=height/2) {
    atWhole=false;const wx=camera.x+(x-width/2)/camera.s, wy=camera.y+(y-height/2)/camera.s;
    const box=mode==="map"?atlas.root:frameBox(layout.root);
    const minimum=mode==="graph"&&camera.frame!==layout.root?1e-9:.35*Math.min(width/box.w,height/box.h);
    camera.s=Math.min(20,Math.max(minimum,camera.s*factor));
    camera.x=wx-(x-width/2)/camera.s;camera.y=wy-(y-height/2)/camera.s;
    if(mode==="graph"){
      if(factor>1){
        const f=layout.frames[camera.frame], child=f.it.find(it=>it[6]>=0 && it[4]*camera.s>width*.8 &&
          inside({x:it[2],y:it[3]+22,w:it[4],h:it[5]-22},wx,wy));
        if(child){const loc=childSpace(child);camera.x=(camera.x-loc.x)/loc.s;camera.y=(camera.y-loc.y)/loc.s;camera.s*=loc.s;camera.frame=child[6];}
      }else {
        const f=layout.frames[camera.frame];
        if(f.W*camera.s<width*.65 && f.H*camera.s<height*.65)up();
      }
    }
    invalidate();
  }
  function focus(id,line=g.kw[id]){
    if(id<0)return whole();
    if(mode==="map"){
      const fi=g.file[id], a=atlas.lineBox(fi,line), span=Math.min(PAGE_LINES,Math.max(10,g.l1[id]-g.l0[id]+3));
      fit({x:a.x-12,y:a.y-3*LINE_HEIGHT,w:COLUMN_WIDTH+24,h:span*LINE_HEIGHT});
      if(camera.s<1.05){camera.s=1.05;camera.x=a.x+width/(2*camera.s)-16;camera.y=a.y+height/(2*camera.s)-6*LINE_HEIGHT;}
    }else{
      const [frame,k]=layout.loc[id], it=layout.frames[frame].it[k];camera.frame=frame;
      fit({x:it[2]-it[4]*.55,y:it[3]-it[5]*.55,w:it[4]*2.1,h:it[5]*2.1});
    }
  }
  function setSelected(id,edge){selected=id;connection=edge;colors=dependencyColors(model,id,transitive);invalidate();}
  function options(t,l){transitive=t;lines=l;setSelected(selected,connection);}
  function snapshot(){return {mode,...camera,atWhole,aspect};}
  function restore(saved){if(!saved||!["graph","map"].includes(saved.mode)||!layout.frames[saved.frame]||
    ![saved.x,saved.y,saved.s].every(Number.isFinite)||saved.s<=0)return;
    mode=saved.mode;atWhole=!!saved.atWhole;
    if(Number.isFinite(saved.aspect)&&saved.aspect>0&&aspect!==saved.aspect){aspect=saved.aspect;atlas=sourceAtlas(model,aspect);}
    Object.assign(camera,{frame:saved.frame,x:saved.x,y:saved.y,s:saved.s});initial=false;invalidate();}
  function setMode(value){if(value===mode)return;mode=value;if(selected>=0)focus(selected);else whole();}
  function fill(r,color){ctx.fillStyle=color;ctx.fillRect(r.x,r.y,r.w,r.h);}
  function label(str,x,y,max,color,size=11,mono=false){
    if(max<12||x>width||x+max<0||y<0||y>height+size)return;
    ctx.font=(mono?"":"600 ")+size+"px "+(mono?"'IBM Plex Mono', monospace":"'DM Sans', sans-serif");
    let text=str;
    if(ctx.measureText(text).width>max){
      let lo=0,hi=str.length;
      while(lo<hi){const mid=Math.ceil((lo+hi)/2);if(ctx.measureText(str.slice(0,mid)+"…").width<=max)lo=mid;else hi=mid-1;}
      if(!lo)return;text=str.slice(0,lo)+"…";
    }
    ctx.fillStyle=color;ctx.fillText(text,x,y);
  }
  function accent(id,pal){
    const relation=colors[id];
    if(relation)return [null,pal.dep,pal.depFar,pal.use,pal.useFar,pal.select][relation];
    if(selected>=0)return pal.quiet;
    const kind=g.kinds[g.kind[id]];
    return kind==="theorem"||kind==="lemma"?pal.proof:kind==="instance"?pal.instance:pal.definition;
  }
  function paintColor(id,pal){
    const relation=colors[id];
    if(relation)return [null,pal.depFill,pal.depSoft,pal.useFill,pal.useSoft,pal.selectFill][relation];
    if(selected>=0)return pal.card;
    const kind=g.kinds[g.kind[id]];
    return kind==="theorem"||kind==="lemma"?pal.proofFill:kind==="instance"?pal.card:pal.defFill;
  }
  function mapLabel(name,x,y,w,h,pal) {
    if(w<72||h<18)return;
    ctx.font="11px 'IBM Plex Mono', monospace";
    const full=name.split(".").at(-1), max=w-12;
    const pieces=full.split(/(?<=_)/u), rows=[];let row="";
    for(const part of pieces){
      if(ctx.measureText(part).width>max)return;
      if(row && ctx.measureText(row+part).width>max){rows.push(row);row="";}
      row+=part;
    }
    if(row)rows.push(row);
    if(rows.length>Math.min(3,Math.floor((h-4)/14)))return;
    ctx.fillStyle=pal.text;rows.forEach((t,i)=>ctx.fillText(t,x+6,y+13+i*14));
  }
  function drawMapWires(pal) {
    if(selected<0||!lines)return;
    const candidates=[...model.deps[selected].map(r=>({caller:selected,callee:r.id,id:r.id,incoming:true})),
      ...model.callers[selected].map(r=>({caller:r.id,callee:selected,id:r.id,incoming:false}))];
    const pinned=candidates.find(e=>connection?.caller===e.caller&&connection?.callee===e.callee);
    const pointed=candidates.find(e=>e.id===hoverId),primary=pinned||pointed,links=[];
    function port(id,line){const a=atlas.lineBox(g.file[id],line??g.kw[id]);return {l:sx(a.x),r:sx(a.x+a.w),y:sy(a.y+a.h/2)};}
    for(const e of primary?[primary]:candidates){
      const from=port(e.callee),to=port(e.caller,e===pinned?connection.line:undefined);
      const geometry=sourceLink(from,to,width,height,!!primary);
      if(geometry)links.push({...e,geometry});
    }
    const column=COLUMN_WIDTH*camera.s,overview=column<55;
    const bundles=bundleLinks(links,overview&&!primary?9:0);
    for(const group of bundles){
      const e=group[0],{a,b,c1,c2,offscreen}=e.geometry;
      const distance=Math.hypot(b[0]-a[0],b[1]-a[1]),path=new Path2D();
      path.moveTo(...a);path.bezierCurveTo(...c1,...c2,...b);
      const tangent=c2[0]===b[0]&&c2[1]===b[1]?a:c2,angle=Math.atan2(b[1]-tangent[1],b[0]-tangent[0]);
      const color=e.incoming?pal.dep:pal.use;
      const weight=primary?2.1:overview?Math.min(2.4,1+.35*Math.log2(group.length)):1.55;
      const head=Math.min(primary?7:overview?4:6,distance*.26);
      ctx.save();ctx.lineCap="round";ctx.lineJoin="round";ctx.globalAlpha=primary?1:overview?.75:.85;
      ctx.strokeStyle=pal.bg;ctx.lineWidth=weight+1.8;ctx.stroke(path);
      ctx.strokeStyle=ctx.fillStyle=color;ctx.lineWidth=weight;
      if(offscreen)ctx.setLineDash([3.5,3]);ctx.stroke(path);ctx.setLineDash([]);
      if(head>=1.2){
        ctx.beginPath();ctx.moveTo(b[0],b[1]);
        ctx.lineTo(b[0]-head*Math.cos(angle-.51),b[1]-head*Math.sin(angle-.51));
        ctx.lineTo(b[0]-head*Math.cos(angle+.51),b[1]-head*Math.sin(angle+.51));ctx.closePath();ctx.fill();
      }
      const radius=primary?2.5:overview?1.2:1.8;
      ctx.beginPath();ctx.arc(a[0],a[1],radius,0,Math.PI*2);ctx.fill();ctx.restore();
      mapWires.push({path,group});
      for(const link of group){
        const note=noteEdges.get(link.callee+">"+link.caller);
        if(note){const pos=link.geometry.offscreen==="from"?link.geometry.b:link.geometry.a;badges.push({x:pos[0],y:pos[1],note});}
      }
      if(offscreen)mapCaption=(offscreen==="to"?"Used by ":"Uses ")+g.name[offscreen==="to"?e.caller:e.callee]+" · off screen";
    }
    if(!mapCaption){
      if(primary&&links.length)mapCaption=g.name[primary.callee]+" → "+g.name[primary.caller];
      else mapCaption=links.length+" of "+candidates.length+" connections in view"+(bundles.length<links.length?" · "+bundles.length+" paths":"");
    }
  }
  function frameDeclarations(locations){
    const boxes=locations.map(([id,line])=>atlas.lineBox(g.file[id],line??g.kw[id]));
    if(!boxes.length)return;
    const left=Math.min(...boxes.map(r=>r.x)),right=Math.max(...boxes.map(r=>r.x+r.w));
    const top=Math.min(...boxes.map(r=>r.y)),bottom=Math.max(...boxes.map(r=>r.y+r.h));
    const padX=Math.max(18,(right-left)*.08),padY=Math.max(LINE_HEIGHT*3,(bottom-top)*.08);
    fit({x:left-padX,y:top-padY,w:right-left+2*padX,h:bottom-top+2*padY});
    camera.s=Math.min(3,camera.s);
  }
  function paintMap(pal){
    const s=camera.s,showCode=10.8*s>=7.6,files=[],directories=[];
    const rect=n=>screen(sx(n.x),sy(n.y),s,n.w,n.h);
    function collect(n,depth){
      const r=rect(n);if(!visible(r))return;
      if(n.children){
        fill(r,depth%2?pal.surface:pal.bg);
        if(n.path&&r.w>7&&r.h>5){
          ctx.strokeStyle=pal.border;ctx.lineWidth=1;ctx.strokeRect(r.x+.5,r.y+.5,r.w-1,r.h-1);
          hits.push({r,dir:n,title:n.path});directories.push({r,n,depth});
        }
        for(const child of n.children)collect(child,depth+1);
      }else{
        fill(r,pal.file);files.push({n,r});
        if(r.w>5&&r.h>3)hits.push({r,fi:n.index,title:n.path+".lean"});
      }
    }
    collect(atlas.root,0);
    const titles=[];
    for(const {r,n} of files){
      // At whole-project scale group outlines communicate more than thousands of subpixel strokes.
      if(r.w<2||r.h<3)continue;
      const fi=n.index;
      for(const [ci,col] of n.columns.entries()){
        const x=sx(n.x+FILE_PAD+ci*(COLUMN_WIDTH+COLUMN_GAP)),cw=COLUMN_WIDTH*s;
        if(x+cw<0||x>width)continue;
        const y=sy(n.y+FILE_HEADER+COLUMN_HEADER);
        const header=COLUMN_HEADER*s;
        if(header>=12 && cw>=80){
          fill({x,y:y-header,w:cw,h:header},pal.file);
          label("L"+col.start+"–"+col.end,x+5,y-4,cw-10,pal.muted,Math.min(12,header-3),true);
        }
        for(const span of col.spans){
          const {id,start,end}=span,top=y+n.offsets[start]*LINE_HEIGHT*s;
          const bottom=y+(n.offsets[end]+1+n.extra[end])*LINE_HEIGHT*s,h=bottom-top;
          if(bottom<0||top>height||h<.35)continue;
          const block={x,y:top,w:cw,h:Math.max(.3,h-Math.min(s,h*.12))};
          fill(block,id<0?pal.file:paintColor(id,pal));
          if(id<0)continue;
          if(cw>6){fill({...block,w:Math.min(cw,Math.max(1,Math.min(4*s,8)))},accent(id,pal));}
          if(cw>8&&h>2)hits.push({r:block,id,title:g.name[id]});
          if(!showCode)mapLabel(g.name[id],x,top,cw,h,pal);
          if(id===selected&&cw>8&&h>3){ctx.strokeStyle=pal.select;ctx.lineWidth=1.4;ctx.strokeRect(x+.7,top+.7,cw-1.4,block.h-1.4);}
        }
        if(showCode){
          const data=hooks.peek(fi);
          if(!data){hooks.load(fi).then(invalidate).catch(()=>{});continue;}
          ctx.save();ctx.beginPath();ctx.rect(x+5*s,y,cw-9*s,col.rows*LINE_HEIGHT*s);ctx.clip();
          for(const span of col.spans){
            const {id,start,end}=span;
            for(let line=start;line<=end;line++){
              const top=y+n.offsets[line]*LINE_HEIGHT*s;
              if(top+(n.extra[line]+1)*LINE_HEIGHT*s<0||top>height)continue;
              const raw=data.lines[line-1]||"";
              const comment=id>=0&&line<g.sl[id]||/^\s*(?:--|\/[-!])/.test(raw);
              const statement=id>=0&&!comment&&line<=g.bl[id];
              if(line===connection?.line&&g.file[connection.caller]===fi){
                fill({x:x+4*s,y:top,w:cw-4*s,h:(n.extra[line]+1)*LINE_HEIGHT*s},pal.selectFill);
              }
              ctx.fillStyle=comment?pal.muted:statement?pal.text:pal.body;
              ctx.font=(statement?"600 ":"")+(10.8*s)+"px 'IBM Plex Mono', monospace";
              for(const [row,text] of sourceRows(raw).entries())ctx.fillText(text,x+9*s,top+(11+row*LINE_HEIGHT)*s);
            }
          }
          ctx.restore();
        }
      }
      if(FILE_HEADER*s>=13&&r.w>=50){
        const y=r.y+Math.min(FILE_HEADER*s-3,18*s);
        fill({x:r.x+1,y:r.y+1,w:r.w-2,h:FILE_HEADER*s-2},pal.file);
        label(n.name+".lean",r.x+FILE_PAD*s,y,r.w-2*FILE_PAD*s,pal.text,Math.min(16,Math.max(10,13*s)));
      }else if(r.w>=68&&r.h>=22){titles.push({r,text:n.name,size:10});}
    }
    // Protect header hit areas and decline labels that would cover a more important name.
    const used=[];
    function plate(r,text,size){
      ctx.font="600 "+size+"px 'DM Sans', sans-serif";
      const box={x:r.x+2,y:r.y+2,w:Math.min(r.w-4,ctx.measureText(text).width+12),h:size+6};
      if(box.w<36||!visible(box)||used.some(b=>box.x<b.x+b.w+3&&box.x+box.w+3>b.x&&box.y<b.y+b.h+2&&box.y+box.h+2>b.y))return;
      used.push(box);fill(box,pal.surface);label(text,box.x+5,box.y+size+1,box.w-9,pal.text,size);
    }
    for(const {r,n} of directories){
      if(r.w>85&&r.h>35&&(!showCode||32*s>20))plate(r,n.name,11);
    }
    for(const t of titles)plate(t.r,t.text,t.size);
    drawMapWires(pal);
    for(const [id,note] of noteIds){const a=atlas.lineBox(g.file[id],g.kw[id]);if(a.w*s>12)badges.push({x:sx(a.x+a.w),y:sy(a.y),note});}
  }
  function paintGraph(pal){
    function frame(fi,x,y,s,depth){
      const f=layout.frames[fi],foreground=[];
      if(lines) for(const e of f.e){
        const points=e.slice(3), a=f.it[e[0]]?.[1], b=f.it[e[1]]?.[1];
        if(points.length<4)continue;
        const related=a===selected||b===selected;
        ctx.strokeStyle=selected>=0&&b===selected?pal.dep:selected>=0&&a===selected?pal.use:pal.quiet;ctx.lineWidth=related&&selected>=0?1.6:.8;
        const curve=new Path2D();ctx.setLineDash(e[2]===0?[4,3]:[]);curve.moveTo(x+points[0]*s,y+points[1]*s);
        for(let i=2;i+5<points.length;i+=6)curve.bezierCurveTo(x+points[i]*s,y+points[i+1]*s,x+points[i+2]*s,y+points[i+3]*s,x+points[i+4]*s,y+points[i+5]*s);
        ctx.stroke(curve);ctx.setLineDash([]);
        const note=noteEdges.get(a+">"+b);
        if(note&&points.length>=8){
          const k=6*Math.floor((Math.floor((points.length-2)/6)-1)/2);
          const u=(points[k]+3*points[k+2]+3*points[k+4]+points[k+6])/8;
          const v=(points[k+1]+3*points[k+3]+3*points[k+5]+points[k+7])/8;
          if(Math.hypot(points.at(-2)-points[0],points.at(-1)-points[1])*s>28)badges.push({x:x+s*u,y:y+s*v,note});
        }
        const last=points.length-2,angle=Math.atan2(points[last+1]-points[last-1],points[last]-points[last-2]);
        const u=x+points[last]*s,v=y+points[last+1]*s,size=Math.min(6,Math.max(.7,4*s));ctx.fillStyle=ctx.strokeStyle;ctx.beginPath();
        ctx.moveTo(u,v);ctx.lineTo(u-size*Math.cos(angle-.45),v-size*Math.sin(angle-.45));ctx.lineTo(u-size*Math.cos(angle+.45),v-size*Math.sin(angle+.45));ctx.fill();
        if(related&&selected>=0&&a>=0&&b>=0){
          const chosen=connection?.callee===a&&connection?.caller===b || hoverId===(a===selected?b:a);
          foreground.push({curve,u,v,angle,color:b===selected?pal.dep:pal.use,chosen});
        }
      }
      for(const it of f.it){
        const [type,id,ix,iy,w,h,child]=it,r=screen(x+ix*s,y+iy*s,s,w,h);
        if(!visible(r))continue;
        const title=id>=0?g.name[id]:layout.frames[child]?.l||"Shared declarations";
        fill(r,child>=0?pal.file:id>=0?paintColor(id,pal):pal.file);
        const header=Math.min(r.h,22*s);
        if(id>=0&&r.w>5&&r.h>4)fill({x:r.x,y:r.y,w:Math.min(3,r.w*.08),h:r.h},accent(id,pal));
        ctx.strokeStyle=id>=0&&id===selected?pal.select:pal.border;ctx.lineWidth=id>=0&&id===selected?1.6:.8;
        ctx.strokeRect(r.x,r.y,r.w,r.h);
        if(r.w>2&&r.h>2)hits.push({r,id,child,title});
        if(r.w>35&&r.h>13&&(child<0||header>=12)){
          const text=id>=0&&r.w<230?title.split(".").at(-1):title;
          label(text,r.x+6,r.y+Math.min(15,(child>=0?header:r.h)-2),r.w-12,pal.text,11);
          if(id>=0&&noteIds.has(id))badges.push({x:r.x+r.w-10,y:r.y+10,note:noteIds.get(id)});
        }
        if(child>=0 && r.w>72 && r.h>34 && depth<8){
          const a=childSpace(it);
          ctx.save();ctx.beginPath();ctx.rect(r.x+1,r.y+header,r.w-2,Math.max(0,r.h-header-1));ctx.clip();
          frame(child,x+a.x*s,y+a.y*s,s*a.s,depth+1);ctx.restore();
        }else if(child<0 && id>=0 && r.w>175 && r.h>44){
          const fi=g.file[id], source=hooks.peek(fi);
          if(!source){hooks.load(fi).then(invalidate).catch(()=>{});continue;}
          ctx.save();ctx.beginPath();ctx.rect(r.x+4,r.y+21,r.w-8,r.h-23);ctx.clip();
          const limit=Math.min(g.bl[id],g.kw[id]+10);
          for(let ln=g.l0[id],row=0;ln<=limit&&row<12;ln++,row++)label(source.lines[ln-1]||"",r.x+5,r.y+33+row*13,r.w-10,pal.text,10,true);
          ctx.restore();
        }
      }
      const marked=foreground.filter(e=>e.chosen);
      for(const e of marked.length?marked:foreground){
        ctx.save();ctx.lineCap="round";ctx.strokeStyle=pal.bg;ctx.lineWidth=e.chosen?5:3.4;ctx.stroke(e.curve);
        ctx.strokeStyle=ctx.fillStyle=e.color;ctx.lineWidth=e.chosen?2.6:1.5;ctx.stroke(e.curve);
        ctx.beginPath();ctx.moveTo(e.u,e.v);ctx.lineTo(e.u-6*Math.cos(e.angle-.48),e.v-6*Math.sin(e.angle-.48));
        ctx.lineTo(e.u-6*Math.cos(e.angle+.48),e.v-6*Math.sin(e.angle+.48));ctx.fill();ctx.restore();
      }
    }
    frame(camera.frame,sx(0),sy(0),camera.s,0);
  }
  function draw(){
    raf=0;const resized=width!==canvas.clientWidth||height!==canvas.clientHeight;
    width=canvas.clientWidth;height=canvas.clientHeight;if(!width||!height)return;
    if(resized&&atWhole&&mode==="map"){aspect=width/height;atlas=sourceAtlas(model,aspect);whole();}
    const dpr=Math.min(window.devicePixelRatio||1,2);
    if(canvas.width!==Math.round(width*dpr)||canvas.height!==Math.round(height*dpr)){canvas.width=Math.round(width*dpr);canvas.height=Math.round(height*dpr);}
    ctx.setTransform(dpr,0,0,dpr,0,0);
    if(initial){initial=false;whole();}
    const css=getComputedStyle(canvas),c=n=>css.getPropertyValue("--"+n).trim();
    const pal={bg:c("editor"),surface:c("panel"),file:c("chrome"),text:c("ink"),border:c("border"),dim:c("gx-dim"),
      proof:c("gx-proof"),definition:c("gx-definition"),instance:c("gx-instance"),dep:c("gx-dep"),depFar:c("gx-dep-far"),
      use:c("gx-use"),useFar:c("gx-use-far"),select:c("gx-select"),muted:c("gx-muted"),body:c("gx-body"),
      quiet:c("gx-quiet"),card:c("gx-card"),depFill:c("gx-dep-fill"),depSoft:c("gx-dep-soft"),
      useFill:c("gx-use-fill"),useSoft:c("gx-use-soft"),selectFill:c("gx-select-fill"),proofFill:c("gx-proof-fill"),defFill:c("gx-def-fill")};
    hits.length=0;badges=[];mapWires=[];mapCaption="";fill({x:0,y:0,w:width,h:height},pal.bg);
    if(mode==="map")paintMap(pal);else paintGraph(pal);
    const placed=new Set();
    function mark(x,y,list){
      if(!list||!visible({x:x-9,y:y-7,w:18,h:14}))return;
      for(const [index,item] of list.entries()){
        const key=item.entryID+":"+item.anchor.ref;if(placed.has(key))continue;placed.add(key);
        let marker=markerButtons.get(key);
        if(!marker){marker=document.createElement("button");marker.type="button";marker.className="gx-note-marker";markers.append(marker);markerButtons.set(key,marker);}
        marker.title=item.title+" · L"+item.line;marker.setAttribute("aria-label","Open notebook entry "+marker.title);
        marker.style.left=Math.min(width-20,Math.max(0,x-9+index*21))+"px";marker.style.top=Math.min(height-18,Math.max(0,y-8))+"px";
        marker.onclick=()=>hooks.connection(item);
      }
    }
    for(const badge of badges)mark(badge.x,badge.y,badge.note);
    // A dependency can cross graph frames. Keep its selected occurrence within reach.
    if(connection)mark(width-32,18,noteEdges.get(connection.callee+">"+connection.caller)?.filter(n=>!connection.line||n.line===connection.line));
    for(const [key,marker] of markerButtons)if(!placed.has(key)){marker.remove();markerButtons.delete(key);}
    canvas.dataset.frame=String(camera.frame);canvas.dataset.zoom=String(camera.s);canvas.dataset.view=mode;
    hooks.frame(mode==="graph"?layout.frames[camera.frame]:null,mapCaption);
  }
  function point(e){const r=canvas.getBoundingClientRect();return {x:e.clientX-r.left,y:e.clientY-r.top};}
  function hit(p){return hits.findLast(item=>inside(item.r,p.x,p.y));}
  function wireAt(p){
    ctx.save();ctx.setTransform(1,0,0,1,0,0);ctx.lineWidth=8;
    const item=mapWires.findLast(w=>ctx.isPointInStroke(w.path,p.x,p.y));ctx.restore();return item?.group;
  }
  function enter(item){
    if(item?.child>=0){camera.frame=item.child;fit(frameBox(item.child));}
    else if(item?.id>=0)focus(item.id);
    else if(item?.dir)fit(item.dir);else if(item?.fi!=null)fit(atlas.files[item.fi]);
  }
  canvas.onwheel=e=>{e.preventDefault();const p=point(e);zoom(Math.exp(-Math.max(-240,Math.min(240,e.deltaY))*.0035),p.x,p.y)};
  canvas.onpointerdown=e=>{if(e.button!==0)return;drag={...point(e),cx:camera.x,cy:camera.y,moved:false};canvas.setPointerCapture(e.pointerId)};
  canvas.onpointermove=e=>{const p=point(e);
    if(drag){const dx=p.x-drag.x,dy=p.y-drag.y;if(Math.hypot(dx,dy)>4)drag.moved=true;
      if(drag.moved){atWhole=false;camera.x=drag.cx-dx/camera.s;camera.y=drag.cy-dy/camera.s;invalidate();}return;}
    const item=hit(p),id=item?.id??-1;
    if(id!==hoverId){hoverId=id;invalidate();}
    const wire=item?.id>=0?null:mapWires.length?wireAt(p):null;
    const title=wire?.length>1?wire.length+" connections · click to zoom":wire?g.name[wire[0].callee]+" → "+g.name[wire[0].caller]:item?.title;
    if(title!==hover){hover=title;canvas.title=hover||"";}
  };
  canvas.onpointerleave=()=>{if(hoverId>=0){hoverId=-1;invalidate();}};
  canvas.onpointerup=e=>{const moved=drag?.moved;drag=null;if(moved)return;const p=point(e),item=hit(p),wire=mapWires.length?wireAt(p):null;
    if(wire && !(item?.id>=0)){
      if(wire.length===1)hooks.inspect(wire[0]);else frameDeclarations(wire.map(e=>[e.id]));
      return;
    }
    if(!item)return;
    if(item.note){hooks.connection(item.note);return;}
    const key=item.title+"|"+(item.child??"")+"|"+(item.id??"");
    if(lastTarget===key&&Date.now()-lastTap<320){enter(item);lastTap=0;return;}
    lastTarget=key;lastTap=Date.now();
    if(item.id>=0)hooks.select(item.id);else enter(item);
  };
  canvas.onpointercancel=()=>{drag=null};
  canvas.onkeydown=e=>{if(["+","=","-","Home","Backspace"].includes(e.key)){e.preventDefault();if(e.key==="Home")whole();else if(e.key==="Backspace")up(true);else zoom(e.key==="-"?.65:1.55);}};
  const resize=new ResizeObserver(invalidate);resize.observe(canvas);
  const theme=new MutationObserver(invalidate);theme.observe(document.documentElement,{attributes:true,attributeFilter:["data-palette"]});
  draw();
  return {whole,up:()=>up(true),zoom,focus,fitConnection:e=>frameDeclarations([[e.callee],[e.caller,e.line]]),setSelected,setMode,options,snapshot,restore,invalidate,
    fitFile:fi=>{
      setMode("map");const file=atlas.files[fi];fit(file);
      if(camera.s<1.05){
        camera.s=1.05;camera.x=file.x+width/(2*camera.s)-10;camera.y=file.y+height/(2*camera.s)-10;invalidate();
      }
    },fitDir:path=>{setMode("map");fit(atlas.dirs.get(path));},
    notes:(ids,edges)=>{noteIds=ids;noteEdges=edges;invalidate();},destroy(){disposed=true;markers.remove();markerButtons.clear();resize.disconnect();theme.disconnect();cancelAnimationFrame(raf);}};
}
