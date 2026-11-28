export function repositoryScope(url) {
  if (!url) return "";
  try {
    const u = new URL(url);
    if (!["https:", "http:"].includes(u.protocol)) return "";
    const parts = u.pathname.split("/").filter(Boolean);
    if (parts.length < 2) return "";
    const github = u.hostname.toLowerCase() === "github.com";
    const path = (github ? parts.slice(0, 2) : parts).join("/").replace(/\.git$/i,"");
    return "repo:" + u.hostname.toLowerCase() + "/" + (github ? path.toLowerCase() : path);
  } catch { return ""; }
}

// Only live conversations hold executable editor actions. Restored transcripts contain plain messages.
export function conversationStore() {
  const providers=new Map();
  function collection(provider){
    if(!providers.has(provider))providers.set(provider,new Map());
    return providers.get(provider);
  }
  function group(provider,key,title){
    const scopes=collection(provider);
    if(!scopes.has(key))scopes.set(key,{provider,key,title,chats:[],current:null});
    const p=scopes.get(key);if(title)p.title=title;return p;
  }
  function create(project,source,automatic=false){
    const messages=source?source.messages.filter(m=>m.text).map(({role,text,range,by})=>({role,text,range,by})):[];
    const chat={id:crypto.randomUUID(),messages,draft:"",title:source?.title||"",version:0,updated:Date.now(),count:messages.length,loaded:true,automatic};
    project.chats.push(chat);project.current=chat;return chat;
  }
  function shelf(provider,key,title){
    const project=group(provider,key,title);if(!project.current)create(project,null,true);return project;
  }
  function projects(provider){return [...collection(provider).values()];}
  function merge(provider,rows){
    for(const row of rows){
      const p=group(provider,row.key,row.project),local=p.chats.find(c=>c.id===row.id);
      if(!local)p.chats.push({...row,messages:[],draft:"",loaded:false});
      else if(!local.loaded)Object.assign(local,row);
    }
  }
  function others(provider,key){
    return projects(provider).filter(p=>p.key!==key).flatMap(p=>p.chats.filter(c=>c.count||c.messages.length).map(chat=>({project:p.title,chat})));
  }
  return {shelf,create,others,projects,merge,forget:provider=>providers.delete(provider)};
}
