import {api,sendOnExit} from "./desktop.mjs";

export function mountChatHistory({el,store,make,active,resume,copy}){
  const nav=el("chat-history"),list=el("chat-history-list"),query=el("chat-search"),toggle=el("chat-history-toggle");
  const status=el("chat-history-status"),form=el("chat-form");
  const writes=new Map(),expanded=new Set(),collapsed=new Set(),fetches=new Map();
  let reading=null,readingProject=null,serial=0;
  const title=c=>c.title||"New conversation";
  function feedback(text){status.textContent=text;status.hidden=!text;}
  function remote(provider){
    const [engine,scope]=provider.split("|");return scope?{provider:engine,scope}:null;
  }
  function documentOf(project,c){
    return {id:c.id,key:project.key,project:project.title,title:c.title,draft:c.draft||"",version:c.version,
      messages:c.messages.filter(m=>m.text).map(({role,text,by,range})=>({role,text,by,range}))};
  }
  function dirty(project,c){
    if(!project||!c?.loaded||!remote(project.provider)||(!c.messages.length&&!c.draft&&!c.version))return;
    let w=writes.get(c);if(!w){w={project,c,running:false,timer:0,mark:""};writes.set(c,w);}
    const last=c.messages.at(-1),mark=JSON.stringify([c.title,c.draft,c.messages.length,last?.text]);
    if(w.mark===mark||c.lastArchived===mark){if(!w.mark)writes.delete(c);return;}
    w.mark=mark;clearTimeout(w.timer);w.timer=setTimeout(()=>save(w),330);
  }
  async function save(w){
    if(w.running)return;w.running=true;
    const {project,c}=w,scope=remote(project.provider);let mark;
    try{
      do{
        mark=w.mark;
        const result=await api("chat/history",{...scope,action:"save",id:c.id,chat:documentOf(project,c)});
        if(result.conflict){c.id=crypto.randomUUID();c.version=0;w.mark+=" ";feedback("Another window saved this chat. Your changes were kept in a separate conversation.");}
        else{c.version=result.version;c.updated=result.updated;c.count=result.count;}
      }while(w.mark!==mark);
      c.lastArchived=mark;writes.delete(c);
    }catch(e){if(active().provider===project.provider)feedback(e.message);w.mark="";}
    finally{w.running=false;}
  }
  window.addEventListener("pagehide",()=>{
    for(const w of writes.values())if(!w.running)sendOnExit("chat/history",{...remote(w.project.provider),action:"save",id:w.c.id,chat:documentOf(w.project,w.c)});
  });
  async function hydrate(p,c){
    if(c.loaded)return;
    const cacheKey=p.provider+":"+c.id;
    if(!fetches.has(cacheKey)){
      fetches.set(cacheKey,api("chat/history",{...remote(p.provider),action:"read",id:c.id}).then(data=>{
        Object.assign(c,data,{messages:data.messages||[],loaded:true});
        c.lastArchived=JSON.stringify([c.title,c.draft||"",c.messages.length,c.messages.at(-1)?.text]);
        c.draft=c.draft||"";
      }).finally(()=>fetches.delete(cacheKey)));
    }
    await fetches.get(cacheKey);
  }
  function showMenu(on){
    nav.hidden=!on;el("chat-pane").hidden=on;
    toggle.setAttribute("aria-expanded",String(on));toggle.title=on?"Back to conversation":"Chat history";
    toggle.setAttribute("aria-label",toggle.title);el("chat-heading").textContent=on?"Chat history":"Chat";
    if(on){paint();query.focus();}else{query.value="";if(nav.contains(document.activeElement))toggle.focus({preventScroll:true});}
  }
  async function refresh(restore=false){
    const {provider,p,c}=active(),scope=remote(provider);if(!scope)return;
    try{
      const rows=await api("chat/history",{...scope,action:"list"});
      if(active().provider!==provider)return;store.merge(provider,rows);paint();
      if(restore&&nav.hidden&&!reading&&p&&c?.automatic&&!c.draft&&!c.messages.length&&active().c===c){
        const last=p.chats.filter(t=>t.version>0).sort((a,b)=>b.updated-a.updated)[0];
        if(last){
          await hydrate(p,last);
          if(active().c===c&&active().provider===provider&&nav.hidden&&!reading&&!c.draft&&!c.messages.length)resume(p,last);
        }
      }
    }catch(e){if(active().provider===provider)feedback(e.message);}
  }
  function host(){
    const {p,c}=active();if(!p||!c)return;
    const shown=reading||c,where=readingProject||p;
    el("chat-project").textContent=where.title;el("chat-current-title").textContent=title(shown);
    form.hidden=!!reading;
    const fork=el("chat-continue");fork.hidden=!reading;fork.textContent="Continue in "+p.title;
  }
  function reset(preserveMenu=false){serial++;reading=readingProject=null;if(!preserveMenu||nav.hidden)showMenu(false);host();}
  async function choose(p,c){
    const ticket=++serial;
    try{
      await hydrate(p,c);if(ticket!==serial||p.provider!==active().provider)return;
      if(p===active().p){reading=readingProject=null;resume(p,c);}
      else{reading=c;readingProject=p;resume(null,c);}
      showMenu(false);host();el("chat-log").scrollTop=el("chat-log").scrollHeight;
    }catch(e){feedback(e.message);const msg=make("p",e.message,"ch-empty");list.prepend(msg);}
  }
  function paint(){
    host();if(nav.hidden)return;const {provider,p,c}=active(),q=query.value.trim().toLocaleLowerCase();
    const groups=store.projects(provider).map(group=>{
      const rows=group.chats.filter(row=>(row===c||row.count||row.messages.length||row.draft)&&(!q||(group.title+" "+title(row)).toLocaleLowerCase().includes(q)))
        .sort((a,b)=>b.updated-a.updated);
      return {group,rows};
    }).filter(g=>g.rows.length).sort((a,b)=>Number(b.group===p)-Number(a.group===p)||b.rows[0].updated-a.rows[0].updated);
    list.replaceChildren();
    for(const {group,rows} of groups){
      const details=make("details",null,"ch-project"),summary=make("summary",group.title);
      details.open=!!q||expanded.has(group.key)||group===p&&!collapsed.has(group.key);
      summary.addEventListener("click",()=>{if(details.open){expanded.delete(group.key);collapsed.add(group.key);}else{expanded.add(group.key);collapsed.delete(group.key);}});
      details.append(summary);
      for(const row of rows){
        const btn=make("button",null,"ch-row");btn.type="button";btn.title=title(row);
        btn.setAttribute("aria-current",String((reading||c)===row));
        btn.append(make("span",title(row)));
        if(row.updated){const d=new Date(row.updated),time=make("time",d.toLocaleDateString(undefined,{month:"short",day:"numeric"}));time.dateTime=d.toISOString();btn.append(time);}
        btn.onclick=()=>choose(group,row);details.append(btn);
      }
      list.append(details);
    }
    if(!groups.length)list.append(make("p",q?"No matching chats.":"Your conversations will appear here.","ch-empty"));
  }
  toggle.onclick=()=>{showMenu(nav.hidden);if(!nav.hidden)refresh();};query.oninput=paint;
  el("chat-continue").onclick=()=>{if(reading){const c=reading;reset();copy(c);}};
  nav.onkeydown=e=>{if(e.key==="Escape"){e.preventDefault();e.stopPropagation();showMenu(false);}};
  return {paint,reset,refresh,dirty,archived:()=>reading,showMenu,hydrate};
}
