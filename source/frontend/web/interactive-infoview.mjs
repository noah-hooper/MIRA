export function mountInteractiveInfoview({el,api,check,gotoPosition,current,editorState}) {
  const mount=el("widget-mount"),status=el("widget-status"),running=el("widget-check");
  let selected=true,active=null;
  let proposal;
  function dismiss(reason="Dismissed."){
    if(!proposal)return;
    const previous=proposal;proposal=null;el("widget-edit").hidden=true;previous.reject(Error(reason));
  }
  function offer(view,data){
    if(proposal)throw Error("Review the pending Infoview action first.");
    const {editor,editable}=editorState(),snapshot=editor?.view.state.doc;
    if(!snapshot || !editable)throw Error("Open an editable project file to apply this action.");
    const rangePoint=p=>{
      const n=p?.line-current().prefix+1;
      if(!Number.isInteger(n)||n<1||n>snapshot.lines)throw Error("The edit points outside the active draft.");
      const line=snapshot.line(n);
      if(!Number.isInteger(p.character)||p.character<0||p.character>line.length)throw Error("The editor has changed.");
      return line.from+p.character;
    };
    let changes=[];
    if(data.op==="insert"){
      let from=data.position?rangePoint(data.position.position):editor.view.state.selection.main.head;
      let insert=data.text;
      if(typeof insert!=="string")throw Error("Invalid insertion.");
      if(data.kind==="above"){from=snapshot.lineAt(from).from;insert=insert+"\n";}
      changes=[{from,to:from,insert}];
    }else{
      const edit=data.edit;
      const groups=Object.entries(edit?.changes||{}).map(([uri,edits])=>({uri,edits}));
      for(const change of edit?.documentChanges||[]){
        if(!change.textDocument || (change.textDocument.version!=null&&change.textDocument.version!==view.version))throw Error("The edit targets another document version.");
        groups.push({uri:change.textDocument.uri,edits:change.edits});
      }
      for(const g of groups){
        if(g.uri!==view.uri)throw Error("This edit includes files outside the active draft.");
        for(const e of g.edits){if(typeof e.newText!=="string")throw Error("Invalid text edit.");
          changes.push({from:rangePoint(e.range.start),to:rangePoint(e.range.end),insert:e.newText});}
      }
    }
    changes.sort((a,b)=>a.from-b.from);
    if(!changes.length || changes.some((c,i)=>c.to<c.from || (i>0 && changes[i-1].to>c.from)))throw Error("Invalid edit ranges.");
    el("widget-edit-title").textContent=changes.length===1?"Apply this Infoview edit?":"Apply "+changes.length+" Infoview edits?";
    el("widget-edit-text").textContent=changes.map(c=>c.insert||"Delete selected text").join("\n").slice(0,4000);
    el("widget-edit").hidden=false;
    return new Promise((resolve,reject)=>{
      proposal={reject};
      el("widget-accept").onclick=()=>{
        if(active!==view||editorState().editor?.view.state.doc!==snapshot){dismiss("The draft changed.");return;}
        proposal=null;el("widget-edit").hidden=true;
        try{editor.applyEdits(changes,"input.lean");resolve();}catch(e){reject(e);}
      };
    });
  }
  el("widget-dismiss").onclick=()=>dismiss();
  function dispose(){
    if(!active)return;
    dismiss("The active file changed.");clearTimeout(active.timer);clearInterval(active.heartbeat);active.abort.abort();active.port?.close();active=null;mount.replaceChildren();
  }
  function locationFor(view){return {uri:view.uri,range:current().range};}
  function cursor(view){
    if(!view.ready||!view.uri||!current().range)return;
    const loc=locationFor(view), key=JSON.stringify(loc);
    if(view.location!==key){view.location=key;view.port.postMessage({event:"cursor",loc});}
  }
  function start(doc){
    dispose();
    const frame=document.createElement("iframe");
    frame.title="Lean Infoview";frame.sandbox="allow-scripts";frame.referrerPolicy="no-referrer";
    const view={doc,abort:new AbortController(),sessions:new Set(),revision:-1,uri:"",ready:false};
    active=view;
    const request=(action,extra)=>api("editor/widget",{doc,action,...extra},view.abort.signal);
    async function forward(method,params,action="request"){
      const answer=await request(action,{method,params});
      if(answer?.error)throw Object.assign(new Error(answer.error.message),{code:answer.error.code});
      return answer?.result;
    }
    async function receive({data}){
      if(active!==view)return;
      if(data.ready){view.ready=true;poll();return;}
      if(data.fault){status.textContent=data.fault;return;}
      const {id,op,uri,method,params}=data;
      try{
        if(!view.uri || (uri && uri!==view.uri))throw Error("The open Lean file changed.");
        let value;
        switch(op){
        case "request":value=await forward(method,params);break;
        case "notify":await forward(method,params,"notify");break;
        case "connect":{
          const session=await forward("$/lean/rpc/connect",{uri:view.uri});
          value=session.sessionId;view.sessions.add(value);break;}
        case "close":view.sessions.delete(data.session);break;
        case "copy":
          if(!navigator.userActivation.isActive)throw Error("Select Copy in the Infoview.");
          await navigator.clipboard.writeText(String(data.text));break;
        case "insert":case "edit":await offer(view,data);break;
        case "goto":
          if(data.pos && Number.isInteger(data.pos.line)&&Number.isInteger(data.pos.character)){
            gotoPosition({...data.pos,line:data.pos.line-current().prefix});}
          break;
        default:throw Error("Unknown Infoview operation.");
        }
        if(active===view)view.port.postMessage({id,value});
      }catch(e){if(active===view)view.port.postMessage({id,error:{message:e.message,code:e.code??-32603}});}
    }
    async function poll(){
      if(active!==view || !view.ready)return;
      if(!current().visible||doc!==current().preview){refresh();return;}
      try{
        const state=await request("state",{revision:view.revision});
        if(active!==view)return;
        view.uri=state.uri;view.revision=state.revision;
        const palette=document.documentElement.dataset.palette;
        if(view.palette!==palette){view.palette=palette;view.port.postMessage({event:"palette",dark:palette!=="light"});}
        if(state.initialize||state.progress||state.diagnostics||state.version!==view.version){
          view.version=state.version;
          view.port.postMessage({event:"state",state,loc:locationFor(view)});
          if(state.initialize)view.location=JSON.stringify(locationFor(view));
        }
        status.textContent="";cursor(view);
      }catch(e){if(active===view)status.textContent=e.message;}
      if(active===view)view.timer=setTimeout(poll,750);
    }
    frame.onload=()=>{
      if(active!==view)return;
      const channel=new MessageChannel();view.port=channel.port1;view.port.onmessage=receive;
      frame.contentWindow.postMessage({kind:"mira-infoview"},"*",[channel.port2]);
    };
    view.heartbeat=setInterval(()=>{
      for(const sessionId of view.sessions)forward("$/lean/rpc/keepAlive",{uri:view.uri,sessionId},"notify").catch(()=>view.sessions.delete(sessionId));
    },9000);
    frame.src="/vendor/lean-infoview/frame.html";mount.replaceChildren(frame);
  }
  function refresh(){
    const state=current();
    if(!selected || !state.visible){dispose();return;}
    running.hidden=!!state.preview;
    if(!state.preview){dispose();status.textContent="Check the current file to inspect its goals and widgets.";return;}
    if(active?.doc!==state.preview){status.textContent="Opening Lean Infoview…";start(state.preview);}
    else cursor(active);
  }
  function choose(on){selected=on;el("widget-area").hidden=!on;
    el("inspect-pane").classList.toggle("interactive-mode",on);
    el("summary-mode").setAttribute("aria-pressed",String(!on));el("widget-mode").setAttribute("aria-pressed",String(on));refresh();}
  el("summary-mode").onclick=()=>choose(false);el("widget-mode").onclick=()=>choose(true);
  running.onclick=()=>check();
  return {refresh};
}
