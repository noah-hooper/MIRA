const clamp=(n,lo,hi)=>Math.max(lo,Math.min(hi,n));
const center=p=>(p.l+p.r)/2;
const visible=(p,w,h)=>p.y>=0 && p.y<=h && p.r>=0 && p.l<=w;

// Orient every link from prerequisite to user. Only an inspected link can end offscreen.
export function sourceLink(from,to,width,height,inspected=false) {
  const first=visible(from,width,height),last=visible(to,width,height);
  if(!first&&!last || (!first||!last)&&!inspected)return null;
  const detail=from.r-from.l>=55, same=Math.abs(from.l-to.l)<1;
  if(!first||!last){
    const near=first?from:to,far=first?to:from;
    const left=clamp(near.l,1,width-1),right=clamp(near.r,1,width-1);
    const dx=center(far)-center(near),dy=far.y-near.y;
    const side=dx<0?-1:1;
    let x=detail?(side<0?left:right):(left+right)/2;
    // If the preferred side is clipped, start in the visible gutter when one exists.
    if(detail && (x<3||x>width-3) && (near.l>=3||near.r<=width-3))x=near.l>=3?left:right;
    const y=near.y,norm=Math.hypot(dx,dy)||1,ux=dx/norm,uy=dy/norm;
    const distance=Math.max(0,Math.min(36,norm,ux>0?(width-1-x)/ux:ux<0?(1-x)/ux:Infinity,
      uy>0?(height-1-y)/uy:uy<0?(1-y)/uy:Infinity));
    const end=[x+ux*distance,y+uy*distance];
    const a=first?[x,y]:end,b=first?end:[x,y];
    return {a,b,c1:a,c2:b,offscreen:first?"to":"from"};
  }
  const dy=to.y-from.y,dir=center(to)>center(from)?1:-1;
  const ax=detail?(same||dir<0?from.l:from.r):center(from);
  const bx=detail?(same||dir>0?to.l:to.r):center(to);
  const a=[clamp(ax,1,width-1),from.y],b=[clamp(bx,1,width-1),to.y];
  let c1,c2;
  if(detail && same){
    const gap=clamp((from.r-from.l)*.017,3,22);
    const rightSide=from.l-gap<1 && from.r+gap<width;
    if(rightSide)a[0]=b[0]=from.r;
    const bow=(rightSide?1:-1)*Math.min(gap,Math.abs(dy)*.38);
    c1=[a[0]+bow,a[1]+dy*.12];c2=[b[0]+bow,b[1]-dy*.12];
  }else{
    const dx=b[0]-a[0];
    // Monotone in both axes. These curves cannot detour outside their two endpoints.
    const rise=detail?.07:.23;
    c1=[a[0]+dx*.44,a[1]+dy*rise];c2=[b[0]-dx*.44,b[1]-dy*rise];
  }
  return {a,b,c1,c2,offscreen:null};
}

// Merge only visually coincident neighbors of the same relationship type.
// Each bundle retains all its members so zooming can resolve the individual declarations.
export function bundleLinks(links,radius) {
  if(!radius)return links.map(link=>[link]);
  const groups=[];
  for(const link of links){
    const p=link.incoming?link.geometry.a:link.geometry.b;
    const group=groups.find(g=>{
      if(g[0].incoming!==link.incoming)return false;
      const q=g[0].incoming?g[0].geometry.a:g[0].geometry.b;
      return Math.hypot(p[0]-q[0],p[1]-q[1])<=radius;
    });
    if(group)group.push(link);else groups.push([link]);
  }
  return groups;
}
