import assert from "node:assert/strict";
import test from "node:test";
import {sourceLink,bundleLinks} from "../web/grh-map-links.mjs";
import {readFile} from "node:fs/promises";
import {adjacentRows, declarationQuery} from "../web/grh-neighborhood.mjs";
import {dependencyColors, loadProofIndex, sourceAtlas, sourceRows, traceToResult} from "../web/grh-model.mjs";

test("both edition indexes retain source positions, nested frames and direct dependency routes", async t => {
  t.mock.method(globalThis, "fetch", async path => new Response(await readFile(new URL("../web"+path, import.meta.url))));
  for(const [edition,count] of [["grh-compact",11000],["grh",23865]]){
    const model=await loadProofIndex(edition);
    assert.deepEqual(sourceRows("x".repeat(95)+"\tZ"),["x".repeat(95)+" ","Z"]);
    assert.equal(model.g.name.length,count);
    const result=model.find("riemannHypothesis");
    const start=model.find(edition==="grh"?"New.grh":"DividedSplitting.theta_pointForm");
    const path=traceToResult(model,start,result);
    assert.equal(path[0],start);assert.equal(path.at(-1),result);
    for(let i=1;i<path.length;i++)assert.ok(model.deps[path[i]].some(d=>d.id===path[i-1]));
    const [frame,slot]=model.layout.loc[start];
    assert.equal(model.layout.frames[frame].it[slot][1],start);
    const map=sourceAtlas(model),loc=map.lineBox(model.g.file[start],model.g.kw[start]);
    assert.ok(loc.x>=0 && loc.x<map.root.w && loc.y<map.root.h);
    for(const file of map.files){
      let previousEnd=0;
      for(const col of file.columns){
        assert.equal(col.start,previousEnd+1);previousEnd=col.end;
        for(const span of col.spans){
          const first=map.lineBox(file.index,span.start),last=map.lineBox(file.index,span.end);
          assert.equal(first.x,last.x);assert.ok(last.y+last.h<=file.y+file.h);
        }
      }
      assert.equal(previousEnd,Math.max(1,model.g.files[file.index].lines));
    }
    const compact=edition==="grh-compact";
    const example=compact?"IsStep.exists_selfAdjoint_of_norm":"New.Orbital.exists_norm_offOrbitIntegral_le";
    const selected=model.find(declarationQuery("https://math.mit.edu/~drew/grhexplorer/#d="+example));
    assert.equal(model.g.kw[selected],compact?27:523);
    const prerequisites=adjacentRows(model,selected,"in");
    assert.equal(new Set(prerequisites.map(r=>r.id)).size,compact?53:25);
    assert.deepEqual(adjacentRows(model,selected,"out").map(r=>model.g.name[r.id]),[compact?"exists_global_root":"New.Orbital.coeff_eq_zero_of_low_level"]);
    assert.ok(prerequisites[0].flags&4);
    const named=prerequisites.filter(r=>(r.flags&4)&&!(r.flags&1));
    const first=model.g.kw[selected]+2, last=model.g.kw[selected]+6;
    const sample={byLine:new Map([[first,[{id:named[1].id}]], [last,[{id:named[0].id},{id:named[1].id}]]])};
    assert.deepEqual(adjacentRows(model,selected,"in",sample).slice(0,2).map(r=>[r.id,r.line]),[[named[1].id,first],[named[0].id,last]]);
    if(edition==="grh-compact"){
      assert.equal(path.length-1,11);
      assert.equal(model.g.name[path[1]],"DividedSplitting.theta_productForm");
      assert.equal(model.deps[start].length,115);
      assert.equal(dependencyColors(model,start,false)[path[1]],3);
      assert.equal(dependencyColors(model,start,true)[result],4);
      assert.ok(model.layout.frames[frame].up);
    }
  }
});

test("whole-proof source links stay with nearby declarations through pan and zoom",()=>{
  const p={l:421,r:431,y:385}, q={l:481,r:491,y:342};
  const {a,b,c1,c2,offscreen}=sourceLink(p,q,962,812);
  for(const [x,y] of [a,b,c1,c2]){assert.ok(x>=421&&x<=491);assert.ok(y>=342&&y<=385);}
  assert.equal(offscreen,null);
  const translate=n=>({l:n.l+101,r:n.r+101,y:n.y-140});
  const moved=sourceLink(translate(p),translate(q),962,812);
  for(const key of ["a","b","c1","c2"]){
    const [x,y]=sourceLink(p,q,962,812)[key];assert.deepEqual(moved[key],[x+101,y-140]);
  }
  const same=sourceLink({l:100,r:280,y:220},{l:100,r:280,y:300},800,610);
  for(const [x,y] of [same.a,same.b,same.c1,same.c2]){assert.ok(x>=96&&x<=100);assert.ok(y>=220&&y<=300);}
});
test("offscreen continuations point toward their endpoint and bundles retain every neighbor",()=>{
  const p={l:120,r:145,y:70},q={l:1640,r:1665,y:1970};
  assert.equal(sourceLink(p,q,800,700),null);
  for(const reverse of [true,false]){
    const line=reverse?sourceLink(q,p,800,700,true):sourceLink(p,q,800,700,true);
    assert.equal(line.offscreen,reverse?"from":"to");const near=reverse?line.b:line.a,far=reverse?line.a:line.b;
    assert.ok(far[0]>near[0]&&far[1]>near[1]);assert.ok(Math.hypot(far[0]-near[0],far[1]-near[1])<=36.01);
  }
  const rows=[{id:1,incoming:true,geometry:{a:[2,5]}},{id:2,incoming:true,geometry:{a:[5,6]}},
    {id:3,incoming:false,geometry:{b:[2,5]}},{id:4,incoming:true,geometry:{a:[21,18]}}];
  assert.deepEqual(bundleLinks(rows,9).map(g=>g.map(e=>e.id)),[[1,2],[3],[4]]);
  assert.equal(bundleLinks(rows,0).length,4);
});
