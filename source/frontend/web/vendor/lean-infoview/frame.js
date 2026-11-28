import {loadRenderInfoview} from "./loader.production.min.js";

window.addEventListener("message",function attach(event){
  if(event.source!==parent||event.data?.kind!=="mira-infoview"||!event.ports[0])return;
  window.removeEventListener("message",attach);
  const port=event.ports[0], pending=new Map(),persistent=new Map();
  let next=0,info,version,chain=Promise.resolve();
  const rpc=(op,params={})=>new Promise((resolve,reject)=>{
    const id=++next;pending.set(id,{resolve,reject});port.postMessage({id,op,...params});});
  const fail=e=>port.postMessage({fault:e?.message||String(e)});
  window.addEventListener("unhandledrejection",e=>fail(e.reason));
  port.onmessage=({data})=>{
    if(data.id){const promise=pending.get(data.id);if(!promise)return;pending.delete(data.id);
      if(data.error)promise.reject(Object.assign(new Error(data.error.message),data.error));else promise.resolve(data.value);
      return;
    }
    chain=chain.then(async()=>{
      if(data.event==="palette"){
        for(const node of [document.documentElement,document.body])node.className=data.dark?"vscode-dark":"vscode-light";return;
      }
      if(data.event==="cursor"){await info.changedCursorLocation(data.loc);return;}
      if(data.event!=="state")return;
      const s=data.state;
      if(s.initialize){await info.initialize(data.loc);await info.serverRestarted(s.initialize);await info.changedCursorLocation(data.loc);}
      if(version!==undefined && version!==s.version)await info.sentClientNotification("textDocument/didChange",{textDocument:{uri:s.uri,version:s.version},contentChanges:[]});
      version=s.version;
      if(s.progress)await info.gotServerNotification("$/lean/fileProgress",s.progress);
      if(s.diagnostics)await info.gotServerNotification("textDocument/publishDiagnostics",s.diagnostics);
    }).catch(fail);
  };
  const noop=async()=>{}, unsupported=async()=>{throw Error("Use the MIRA editor for this action.");};
  const api={
    saveConfig:async config=>info.changedInfoviewConfig(config),
    sendClientRequest:(uri,method,params)=>rpc("request",{uri,method,params}),
    sendClientNotification:(uri,method,params)=>rpc("notify",{uri,method,params}),
    subscribeServerNotifications:noop,unsubscribeServerNotifications:noop,
    subscribeClientNotifications:noop,unsubscribeClientNotifications:noop,
    createRpcSession:uri=>rpc("connect",{uri}),closeRpcSession:session=>rpc("close",{session}),
    showDocument:({uri,selection})=>rpc("goto",{uri,pos:selection?.start}),
    copyToClipboard:text=>rpc("copy",{text}),
    applyEdit:edit=>rpc("edit",{edit}),insertText:(text,kind,position)=>rpc("insert",{text,kind,position,uri:position?.textDocument?.uri}),restartFile:unsupported,
    readPersistentState:async(c,k)=>persistent.get(c+"/"+k),
    savePersistentState:async(c,k,value)=>{persistent.set(c+"/"+k,{value});},
    deletePersistentState:async(c,k)=>{persistent.delete(c+"/"+k);}
  };
  const base=new URL(".",import.meta.url).href;
  const modules={"@leanprover/infoview":"index","react":"react","react-dom":"react-dom","react/jsx-runtime":"react-jsx-runtime"};
  const imports=Object.fromEntries(Object.entries(modules).map(([key,name])=>[key,base+name+".production.min.js"]));
  loadRenderInfoview(imports,[api,document.getElementById("root")],result=>{info=result;port.postMessage({ready:true});});
});
