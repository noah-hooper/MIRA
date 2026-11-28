"use strict";
const $=id=>document.getElementById(id);
const search=$("search"), results=$("results"), article=$("article"), content=$("book-text");
const element=(tag,value)=>{const n=document.createElement(tag);if(value!=null)n.textContent=value;return n;};
if(parent!==window)document.body.classList.add("embedded");
document.documentElement.dataset.palette=new URLSearchParams(location.search).get("theme")==="dark"?"dark":"light";
let manual,pages,current,timer;
const mobile=matchMedia("(max-width:680px)");
const numbered=/^\s*([0-9]+(?:\.[0-9]+)*)\.\s*/u;
const titleOf=p=>p.title.replace(numbered,"").trim();
function menu(open) {
  document.body.classList.toggle("show-index",open);
  $("book-menu").setAttribute("aria-expanded",String(open));
}
$("book-menu").onclick=()=>{menu(!document.body.classList.contains("show-index"));if(document.body.classList.contains("show-index"))search.focus();};
function route() {
  const q=new URLSearchParams(location.hash.slice(1));
  return {page:q.get("page") || "",at:q.get("at") || ""};
}
const href=(path,anchor="")=>"#"+new URLSearchParams({page:path,at:anchor});
function markMatches(words) {
  if(!words.length)return;
  const walker=document.createTreeWalker(content,NodeFilter.SHOW_TEXT);
  const hits=[];
  while(walker.nextNode()){
    const n=walker.currentNode;if(n.parentElement.closest(".katex,.formula") || !n.data.trim())continue;
    if(words.some(w=>n.data.toLowerCase().includes(w)))hits.push(n);
  }
  let first=null;
  for(const n of hits){
    const value=n.data,hay=value.toLowerCase(),frag=document.createDocumentFragment();
    let cursor=0;
    while(cursor<hay.length){
      let start=-1,word="";
      for(const w of words){const at=hay.indexOf(w,cursor);if(at!==-1&&(start===-1||at<start)){start=at;word=w;}}
      if(start<0)break;
      const m=element("mark",value.slice(start,start+word.length));
      frag.append(value.slice(cursor,start),m);first??=m;cursor=start+word.length;
    }
    frag.append(value.slice(cursor));n.replaceWith(frag);
  }
  return first;
}
function reveal(n) {
  if(!n)return;
  for(let p=n.parentElement;p && p!==article;p=p.parentElement)if(p.tagName==="DETAILS")p.open=true;
  n.scrollIntoView({block:"start"});
}
const pageNotes={
  "Definitions/Theorems/":"In `theorem swap (P Q : Prop) (h : P ∧ Q) : Q ∧ P`, P and Q name two propositions. The argument h supplies an assumption that both hold. The expression after the final colon asks you to prove them in reverse order. Select either expression in Proof step to find it in the editor.",
  "Basic-Propositions/Quantifiers/":"Read `∀ x : α, P x` as a claim about every x of type α. To prove `∃ x : α, P x`, give a witness and prove that P holds for it. The order matters. In `∀ x, ∃ y, R x y`, the witness y may depend on x.",
  "Source-Files-and-Modules/":"An `import` makes another module’s declarations available to this file. To read the module, put the cursor on its name and choose Open import. Back returns you to the same place in the calling file.",
  "Tactic-Proofs/Reading-Proof-States/":"Read the line beginning with `⊢` as the current goal. The entries above it give the objects and hypotheses available at this step. In Proof step, compare Before and After to see which goals a tactic solved or introduced."
};
function display(page,words=[],anchor=""){
  current=page;
  for(const b of results.querySelectorAll("button"))b.setAttribute("aria-current",String(b.dataset.path===page.path));
  const chapter=page.title.match(numbered)?.[1];
  const parent=pages.get(page.path.split("/")[0]+"/");
  $("chapter-name").textContent=chapter ? "§ "+chapter+(parent && parent!==page ? "  /  "+titleOf(parent) : "") : "Lean "+manual.version;
  $("official").href=manual.base+page.path+(anchor?"#"+encodeURIComponent(anchor):"");
  document.title=titleOf(page)+" · Lean reference";
  // This HTML is generated from the bundled manual by the build-time allowlist.
  content.innerHTML=page.html;
  const h=content.querySelector("h1");
  if(h)h.textContent=titleOf(page);
  for(const f of content.querySelectorAll(".formula")){
    if(!window.katex)continue;
    try {katex.render(f.textContent,f,{displayMode:f.dataset.display==="true",throwOnError:true,trust:false,strict:"ignore"});}
    catch {f.classList.add("formula-source");}
  }
  const note=pageNotes[page.path];
  if(note && h){
    const aside=element("aside");aside.className="reader-note";
    const tag=element("strong","Reading this in MIЯA");aside.append(tag);
    const p=element("p");for(const [i,part] of note.split("\u0060").entries())p.append(i%2?element("code",part):part);
    aside.append(p);h.after(aside);
  }
  const hit=markMatches(words);
  article.scrollTop=0;
  if(anchor)reveal(document.getElementById("ref-"+anchor));
  else if(hit)reveal(hit);
}
function navigate(page,anchor="",words=[]){
  if(location.hash!==href(page.path,anchor))history.pushState(null,"",href(page.path,anchor));
  display(page,words,anchor);menu(false);
  article.focus({preventScroll:true});
}
function searchPages(initial=false) {
  const words=search.value.trim().toLowerCase().split(/\s+/u).filter(Boolean);
  const sorted=[...pages.values()].filter(p=>words.every(w=>p.index.includes(w))).map(p=>{
    const title=titleOf(p).toLowerCase();
    const score=words.reduce((a,w)=>a+(title===w?100:0)+(title.includes(w)?16:0)+(p.headings.includes(w)?4:0)+(p.terms.has(w)?8:0),0);
    return {p,score};
  }).sort((a,b)=>b.score-a.score || a.p.order-b.p.order);
  results.replaceChildren();$("count").textContent=sorted.length+" "+(sorted.length===1?"page":"pages");
  for(const {p} of sorted){
    const b=element("button");b.type="button";b.dataset.path=p.path;
    if(!words.length)b.className=p.path.split("/").filter(Boolean).length<=1?"chapter-group":"chapter-page";
    const nr=p.title.match(numbered)?.[1];if(nr)b.append(element("span",nr));
    b.append(element("strong",titleOf(p)));
    if(words.length){
      const line=p.blocks.find(([k,t])=>k!=="h" && words.every(w=>t.toLowerCase().includes(w)));
      if(line){const at=Math.max(0,line[1].toLowerCase().indexOf(words[0])-28);b.append(element("small",(at?"…":"")+line[1].slice(at,at+110)));}
    }
    b.onclick=()=>navigate(p,"",words);results.append(b);
  }
  if(!sorted.length){results.append(element("p","No entries. Try a shorter term or a Lean symbol."));return;}
  const initialRoute=route();
  if(words.length)display(sorted[0].p,words);
  else if(initial && pages.has(initialRoute.page))display(pages.get(initialRoute.page),[],initialRoute.at);
  else display(current || pages.get("") || sorted[0].p);
}
async function init(){
  const response=await fetch("/reference.json.gz");
  if(!response.ok)throw Error("The offline manual could not be opened.");
  manual=await new Response(response.body.pipeThrough(new DecompressionStream("gzip"))).json();
  const sorted=manual.pages.sort((a,b)=>{
    if(!a.path || !b.path)return Number(!!a.path)-Number(!!b.path);
    const x=a.title.match(numbered)?.[1],y=b.title.match(numbered)?.[1];
    return x&&y?x.localeCompare(y,undefined,{numeric:true}):x?-1:y?1:a.title.localeCompare(b.title);
  });
  pages=new Map(sorted.map((p,order)=>{
    p.order=order;p.index=(p.title+" "+(pageNotes[p.path]||"")+" "+p.blocks.map(b=>b[1]).join(" ")).toLowerCase();
    p.headings=p.blocks.filter(b=>b[0]==="h").map(b=>b[1]).join(" ").toLowerCase();
    p.terms=new Set(p.blocks.filter(b=>b[0]==="code" && b[1].length<=80).map(b=>b[1].trim().toLowerCase()));
    return [p.path,p];
  }));
  $("edition").textContent="Lean "+manual.version+" · Offline";searchPages(true);
  search.oninput=()=>{clearTimeout(timer);timer=setTimeout(searchPages,90);};
  search.onkeydown=e=>{if(e.key==="ArrowDown" || e.key==="Enter"){const b=results.querySelector("button");if(b){e.preventDefault();if(e.key==="Enter")b.click();else b.focus();}}};
  content.addEventListener("click",e=>{
    const a=e.target.closest('a[href^="#"]');if(!a)return;e.preventDefault();
    const params=new URLSearchParams(a.hash.slice(1));const p=pages.get(params.get("page"));
    if(p)navigate(p,params.get("at")||"");
  });
  window.addEventListener("popstate",()=>{const r=route();if(pages.has(r.page))display(pages.get(r.page),[],r.at);});
  document.addEventListener("keydown",e=>{
    if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==="k" || e.key==="/"&&e.target!==search){
      e.preventDefault();if(mobile.matches)menu(true);search.focus();search.select();
    } else if(e.key==="Escape"&&mobile.matches&&document.body.classList.contains("show-index")){e.preventDefault();menu(false);article.focus();}
  });
}
init().catch(e=>{$("count").textContent=e.message;content.textContent=e.message;});
