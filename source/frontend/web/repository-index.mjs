import {api} from "./desktop.mjs";

const nameOf = repo => new URL(repo).pathname.slice(1);
const collator = new Intl.Collator(undefined, {sensitivity:"base"});
function sourceKey(address) {
  try {
    const url = new URL(address);
    if (url.protocol !== "https:" || !["github.com","gitlab.com","codeberg.org"].includes(url.host)) return "";
    const path = url.pathname.replace(/\/$/, "").replace(/\.git$/, "");
    return url.origin + (url.host === "github.com" ? path.toLowerCase() : path);
  } catch { return ""; }
}
function node(tag, text, cls) {
  const n=document.createElement(tag); if(text) n.textContent=text; if(cls) n.className=cls; return n;
}
function button(label, click, cls) {
  const b=node("button",label,cls); b.type="button"; b.onclick=click; return b;
}
function displayName(repo) {
  return repo.endsWith("/leanprover-community/mathlib4") ? "Mathlib" : nameOf(repo).split("/").at(-1);
}

const collections={
  Papers:["Papers with Lean","new papers","Papers added to the Papers with Lean directory."],
  Community:["Lean community projects","new projects","Projects added to the Lean community’s curated list."],
  Packages:["Lean packages (Reservoir)","new packages","Reusable Lean libraries and tools published in the Reservoir registry."],
  Dependents:["Packages using mathlib","new dependents","Packages newly listed as users of mathlib in Reservoir."]
};
const groupCount=data=>Object.values(data?.collections||{}).filter(s=>s.following&&s.added?.length).length;
import {selectLibrarySection} from "./library-sections.mjs";

export function repositoryIndex(el,browse,changed,openListing) {
  const page=el("repo-manager"), library=el("proof-browser"), list=el("repo-list"), status=el("repo-status");
  const choices=new Map();
  let data, view="updates", limit=16, busy=false, loading, automaticCheck;
  const call=(action,repository="",extra={})=>api("catalog/repositories",{action,repository,...extra});
  function load(){
    if(!loading) loading=call("list").then(result=>{data=result;sync();}).finally(()=>{loading=null;});
    return loading;
  }
  function sync(){
    for(const b of document.querySelectorAll("[data-follow-repo]")){
      const key=b.dataset.followRepo, followed=!!data?.follow[key];
      b.textContent=displayName(key)==="Mathlib"?(followed?"Unfollow releases":"Follow mathlib releases"):(followed?"Unfollow repository":"Follow repository");
      b.setAttribute("aria-label",b.textContent+" "+nameOf(key));b.disabled=busy||!data;
      b.title=followed?"Stop checking this repository for new proofs":"Include this repository when checking for new proofs";
    }
    for(const b of document.querySelectorAll("[data-follow-collection]")){
      const k=b.dataset.followCollection, followed=data?.collections?.[k]?.following;
      b.textContent=followed?"Unfollow directory":"Follow "+collections[k][1];b.disabled=busy||!data;b.setAttribute("aria-pressed",String(!!followed));
    }
    const count=Object.keys(data?.offers||{}).length+groupCount(data);
    el("repo-count").textContent=String(count);el("repo-count").hidden=!count;
    el("repo-apply").hidden=view!=="updates"||!choices.size;
    el("repo-apply").textContent="Update selected ("+choices.size+")";
    el("repo-apply").disabled=busy;el("repo-check").disabled=busy||!(Object.values(data?.follow||{}).some(Boolean)||Object.values(data?.collections||{}).some(s=>s.following));
    for(const b of list.querySelectorAll("[data-mutation]"))b.disabled=busy;
  }
  function action(address) {
    const key=sourceKey(address);if(!key)return null;
    const follows=!!data?.follow[key];
    const b=button(displayName(key)==="Mathlib"?(follows?"Unfollow releases":"Follow mathlib releases"):(follows?"Unfollow repository":"Follow repository"),()=>run(data.follow[key]?"unfollow":"follow",key));
    b.dataset.followRepo=key;b.disabled=busy||!data;b.setAttribute("aria-label",b.textContent+" "+nameOf(key));
    return b;
  }
  function groupAction(k){const b=button("Follow "+collections[k][1],()=>groupRun(k,data.collections[k]?.following?"unfollow":"follow"));b.dataset.followCollection=k;return b;}
  function context(k){
    const host=el("collection-context");host.replaceChildren();
    if(collections[k])host.append(node("span",collections[k][2]),groupAction(k));
    else if(["","Mathlib","Archive","Counterexamples"].includes(k)){
      host.append(node("span",k==="Archive"||k==="Counterexamples"?k+" is part of mathlib.":"Stable releases of the mathlib theorem library."),action("https://github.com/leanprover-community/mathlib4"));
    }else if(k==="Online"){host.append(node("span","Search GitHub for Lean repositories. Open a result to follow its code."));}
    host.hidden=!host.childNodes.length;sync();
  }
  function groupRun(k,op,enabled=false){
    return mutate(async()=>{
      status.textContent=op==="follow"?"Reading the current directory…":"Saving…";
      data=await call(op,"",{collection:k,enabled});
      status.textContent=data.collections[k].issue||({follow:"Following "+collections[k][0]+". Future additions will appear in Updates.",unfollow:"Directory unfollowed.",read:"Marked as read.",automatic:"Check preference saved."}[op]||"Checked.");
    });
  }
  function groupRows(filter){
    const groups=Object.entries(collections).filter(([k,meta])=>{
      const s=data.collections?.[k];
      return (view==="discover"||s?.following&&(view==="following"||s?.added?.length||s?.issue))&&(!filter||meta.join(" ").toLowerCase().includes(filter));
    });
    if(groups.length)list.append(node("h3","Directories","source-group"));
    for(const [k,[label,what,help]] of groups){
      const s=data.collections?.[k]||{},row=node("article","","source-row"),info=node("div","","source-info"),controls=node("div","","source-controls");
      info.append(node("h3",label),node("small",help));row.append(info,controls);
      if(view==="updates"){
        if(s.added?.length){
          const det=node("details","","collection-items");det.append(node("summary",s.added.length+" "+(s.added.length===1?what.replace(/s$/,""):what)));
          const show=(start)=>{for(const r of s.added.slice(start,start+40)){det.append(button(r.title,()=>{browseView();openListing(k,r);}));}
            if(start+40<s.added.length){const more=button("Show more",()=>{more.remove();show(start+40);});det.append(more);}};
          show(0);info.append(det);controls.append(button("Mark as read",()=>groupRun(k,"read")));
        }
        if(s.issue){info.append(node("p",s.issue,"source-error"));controls.append(button("Retry",()=>groupRun(k,"check")));}
      }else{
        if(view==="following"){const pref=node("select");pref.add(new Option("Check manually","manual"));pref.add(new Option("Check automatically","auto"));
          pref.setAttribute("aria-label","Check preference for "+label);pref.value=s.automatic?"auto":"manual";pref.disabled=busy;
          pref.onchange=()=>groupRun(k,"automatic",pref.value==="auto");controls.append(pref);}
        controls.append(groupAction(k));
      }
      list.append(row);
    }
    return groups.length;
  }
  function browseView(){
    selectLibrarySection(el,"browse");
  }
  function tab(next) {
    view=next;limit=16;el("repo-filter").value="";status.textContent="";el("repo-follow-form").hidden=true;paint();
  }
  function empty(title,description,cta,click){
    const box=node("div","","source-empty"), mark=node("span",view==="updates"?"↻":"⌕","source-glyph");
    mark.setAttribute("aria-hidden","true");box.append(mark,node("h3",title),node("p",description));
    if(cta)box.append(button(cta,click));list.append(box);
  }
  function paint(){
    if(!data)return;
    const groups=new Map(), follows=data.follow, offers=data.offers||{}, issues=data.issues||{};
    for(const ed of data.editions||[]){
      const key=sourceKey(ed.repository);if(!key)continue;
      if(!groups.has(key))groups.set(key,[]);groups.get(key).push(ed);
    }
    for(const key of Object.keys(follows))if(follows[key]&&!groups.has(key))groups.set(key,[]);
    for(const [key,revision] of choices)if(offers[key]?.revision!==revision)choices.delete(key);
    const filter=el("repo-filter").value.trim().toLowerCase();
    for(const name of ["updates","following","discover"])el("repo-"+name).setAttribute("aria-pressed",String(view===name));
    el("repo-caption").textContent={updates:"Review new proofs from the sources you follow.",following:"Choose how each source updates your local Library.",discover:"Find a source to follow, or add a public repository by URL."}[view];
    el("repo-filter").hidden=view==="updates";el("repo-custom").hidden=view!=="discover";
    const keys=[...groups.keys()].filter(key=>{
      if(view==="updates")return follows[key] && (offers[key] || issues[key]);
      if(view==="following" && !follows[key])return false;
      return !filter || (nameOf(key)+" "+displayName(key)).toLowerCase().includes(filter);
    }).sort((a,b)=>Number(displayName(b)==="Mathlib")-Number(displayName(a)==="Mathlib")||collator.compare(displayName(a),displayName(b)));
    list.replaceChildren();
    const directoryCount=groupRows(filter);
    if(keys.length)list.append(node("h3","Repositories","source-group"));
    if(!keys.length&&!directoryCount){
      const following=Object.values(follows).some(Boolean)||Object.values(data.collections||{}).some(s=>s.following);
      if(filter)empty("No matching sources","Try another repository or owner name.");
      else if(!following && view!=="discover")empty("Choose sources to follow","Follow a directory, Mathlib, a paper’s code, or a project you use. Its new proofs will appear here when you check.","Find sources",()=>tab("discover"));
      else if(view==="updates")empty("No updates waiting","Check for updates to compare your saved library with the sources you follow.","View followed sources",()=>tab("following"));
      else empty("Add your first source","Paste a public Lean repository URL to follow it.");
    }
    for(const key of keys.slice(0,limit)){
      const eds=groups.get(key),offer=offers[key],article=node("article","","source-row"),info=node("div","","source-info"),controls=node("div","","source-controls");
      info.append(node("h3",displayName(key)),node("small",nameOf(key)));
      if(view==="updates"){
        if(offer){
          if(keys.length>1){
            const pick=node("input");pick.type="checkbox";pick.checked=choices.get(key)===offer.revision;
            pick.setAttribute("aria-label","Select update for "+displayName(key));
            pick.onchange=()=>{if(pick.checked)choices.set(key,offer.revision);else choices.delete(key);sync();};article.append(pick);
          }
          const prior=eds.find(ed=>ed.revision===offer.previous)?.release;
          info.append(node("p",offer.release?(prior?prior+" → "+offer.release:"New release · "+offer.release):offer.previous?"New proofs or source changes available":"Ready to add to your library","source-note"));
          const apply=button("Update library",()=>install([[key,offer.revision]]),"primary");apply.dataset.mutation="";controls.append(apply);
        } else {
          const retry=button("Check again",()=>run("check",key));retry.dataset.mutation="";controls.append(retry);
        }
        if(issues[key])info.append(node("p",issues[key],"source-error"));
      } else {
        if(view==="following"){
          const mode=node("select");mode.dataset.mutation="";mode.setAttribute("aria-label","Update preference for "+displayName(key));
          mode.add(new Option("Review updates","manual"));mode.add(new Option("Update automatically","auto"));
          mode.value=data.automatic?.[key]?"auto":"manual";mode.onchange=()=>run("automatic",key,{enabled:mode.value==="auto"});controls.append(mode);
        }
        controls.append(action(key));
        if(eds.length){
          const details=node("details","","source-editions");details.append(node("summary",eds.length===1?"Browse saved proofs":"Browse saved editions"));
          for(const ed of eds){const label=[ed.release,ed.count.toLocaleString()+" declarations",ed.revision.slice(0,8)].filter(Boolean).join(" · ");
            details.append(button(label,()=>{browseView();browse(ed);}));}
          info.append(details);
        }
      }
      article.append(info,controls);list.append(article);
    }
    if(keys.length>limit)list.append(button("Show more sources",()=>{limit+=24;paint();}));
    sync();
  }
  async function mutate(task){
    if(busy)return;busy=true;sync();let installed=false;
    try{
      if(automaticCheck)await automaticCheck;if(loading)await loading;
      await task(()=>{installed=true;});
    }catch(e){status.textContent=e.message;try{await load();}catch{}}
    finally{busy=false;paint();if(installed)changed();}
  }
  function install(items){
    return mutate(async didInstall=>{
      for(const [key,revision] of items){
        status.textContent="Updating "+displayName(key)+"…";data=await call("apply",key,{revision});
        choices.delete(key);didInstall();
      }
      status.textContent=items.length===1?displayName(items[0][0])+" updated.":"Selected sources updated.";
    });
  }
  function run(op,key="",extra={}){
    return mutate(async()=>{
      status.textContent=op==="check"?"Checking for updates…":"Saving…";
      data=await call(op,key,extra);
      if(op==="check"){
        view="updates";el("repo-follow-form").hidden=true;
        const total=Object.keys(data.offers||{}).length+groupCount(data);
        status.textContent=Object.keys(data.issues||{}).length||Object.values(data.collections||{}).some(s=>s.issue)?"Some sources could not be checked.":total?"Check complete.":"Checked just now. Your library is up to date.";
      }else if(op==="follow"){
        el("repo-address").value="";el("repo-follow-form").hidden=true;
        status.textContent="Following "+displayName(sourceKey(key))+".";
      }else status.textContent=op==="unfollow"?"Source unfollowed. Your saved proofs are still available.":"Update preference saved.";
    });
  }
  function auto(){
    if(automaticCheck)return automaticCheck;
    automaticCheck=(async()=>{
      await load();if(!Object.values(data.automatic||{}).some(Boolean)&&!Object.values(data.collections||{}).some(s=>s.automatic))return false;
      data=await call("auto");if(!page.hidden)paint();else sync();return data.changed;
    })().catch(()=>false).finally(()=>{automaticCheck=null;});
    return automaticCheck;
  }
  el("manage-repos").onclick=async()=>{
    selectLibrarySection(el,"updates");
    tab("updates");
    try{if(!data)await load();paint();}catch(e){status.textContent=e.message;}
  };
  el("browse-proofs").onclick=()=>{browseView();el("proof-query").focus();};
  for(const name of ["updates","following","discover"])el("repo-"+name).onclick=()=>tab(name);
  el("repo-filter").oninput=()=>{limit=16;paint();};
  el("repo-custom").onclick=()=>{const form=el("repo-follow-form");form.hidden=!form.hidden;if(!form.hidden)el("repo-address").focus();};
  el("repo-follow-form").onsubmit=e=>{e.preventDefault();const key=sourceKey(el("repo-address").value.trim());if(key)run("follow",key);else status.textContent="Enter a public GitHub, GitLab, or Codeberg repository URL.";};
  el("repo-check").onclick=()=>run("check");el("repo-apply").onclick=()=>install([...choices]);
  return {action,auto,browseView,context};
}