import {api} from "./desktop.mjs";

export function mountTerminal({el,current}){
  const panel=el("terminal-panel"),screen=el("terminal-screen"),menu=el("project-terminal");
  const status=el("terminal-status"),again=el("terminal-new"),end=el("terminal-end");
  let active=null,term,fit,loading,opening=0,requestedSize="",viewDoc="";
  const call=(action,data={},signal)=>api("project/terminal",{action,...data},signal);
  function theme(){
    const style=getComputedStyle(panel);
    const color=name=>style.getPropertyValue(name).trim();
    const light = document.documentElement.dataset.palette === "light";
    const palette = light ? {
      black:"#202825",red:"#9d3034",green:"#35632c",yellow:"#805314",blue:"#245990",magenta:"#834579",cyan:"#186363",white:"#4e5b57",
      brightBlack:"#5b6761",brightRed:"#ad323c",brightGreen:"#367138",brightYellow:"#885815",brightBlue:"#2861a2",brightMagenta:"#8e438b",brightCyan:"#106d73",brightWhite:"#35453f"
    } : {};
    return {...palette,background:color("--editor"),foreground:color("--ink"),cursor:color("--accent"),selectionBackground:color("--selection")};
  }
  function resize(){
    if(!term||panel.hidden||!screen.clientWidth)return;
    fit.fit();
    const id=active?.id, size=term.cols+"x"+term.rows;
    if(id&&!active.ended&&requestedSize!==size){
      requestedSize=size;call("resize",{id,cols:term.cols,rows:term.rows}).catch(()=>{if(active?.id===id)requestedSize="";});
    }
  }
  function queueInput(input){
    const s=active;if(!s||s.ended)return;
    s.input=s.input.then(async()=>{
      // Keep UTF-16 pairs together across JSON requests, including pasted Unicode.
      for(let i=0;i<input.length && active===s;){
        let to=Math.min(i+12000,input.length);
        if(to<input.length && /[\uD800-\uDBFF]/.test(input[to-1]))to--;
        await call("input",{id:s.id,input:input.slice(i,to)});i=to;
      }
    }).catch(e=>{if(active===s)status.textContent=e.message;});
  }
  async function load(){
    if(!loading)loading=(async()=>{
      const dir="/vendor/xterm/";
      const [{Terminal},{FitAddon}]=await Promise.all([import(dir+"xterm.mjs"),import(dir+"fit.mjs")]);
      term=new Terminal({fontFamily:'"IBM Plex Mono",Consolas,monospace',fontSize:13,minimumContrastRatio:5,scrollback:2500,theme:theme(),allowProposedApi:false});
      fit=new FitAddon();term.loadAddon(fit);term.open(screen);term.onData(queueInput);
      term.attachCustomKeyEventHandler(e=>!(e.ctrlKey&&e.code==="Backquote"));
      new ResizeObserver(resize).observe(screen);
      new MutationObserver(()=>{term.options.theme=theme();}).observe(document.documentElement,{attributes:true,attributeFilter:["data-palette"]});
    })().catch(e=>{loading=null;throw e;});
    await loading;
  }
  function detach(){
    if(active)active.abort.abort();active=null;requestedSize="";end.hidden=true;again.hidden=true;
    el("terminal-name").textContent="";status.textContent="";term?.reset();
  }
  async function output(s){
    let offset=0;
    while(active===s){
      try{
        const r=await call("output",{id:s.id,offset},s.abort.signal);
        if(active!==s)return;
        if(r.reset)term.reset();
        if(r.data){
          const bytes=Uint8Array.from(atob(r.data),c=>c.charCodeAt(0));
          await new Promise(resolve=>term.write(bytes,resolve));
        }
        if(active!==s)return;
        offset=r.offset;status.textContent="";
        if(r.ended){s.ended=true;status.textContent="Session ended";end.hidden=true;again.hidden=false;return;}
      }catch(e){
        if(s.abort.signal.aborted||active!==s)return;
        status.textContent=e.message;
        if(e.message.includes("session has closed")){s.ended=true;again.hidden=false;end.hidden=true;return;}
        await new Promise(resolve=>setTimeout(resolve,900));
      }
    }
  }
  function hide(){
    panel.hidden=true;menu.setAttribute("aria-expanded","false");
    document.querySelector(".cm-content")?.focus({preventScroll:true});
  }
  async function show(){
    const seq=++opening;viewDoc=current();
    if(!viewDoc)return;
    panel.hidden=false;el("tools-menu").open=false;menu.setAttribute("aria-expanded","true");
    try{
      await load();if(seq!==opening||panel.hidden)return;resize();
      const session=await call("open",{doc:viewDoc,cols:term.cols,rows:term.rows});
      if(seq!==opening)return;
      if(active?.id!==session.id){
        detach();active={id:session.id,input:Promise.resolve(),abort:new AbortController(),ended:false};
        el("terminal-name").textContent=[session.project,session.file,session.shell].filter(Boolean).join(" · ");
        el("terminal-name").title="Closing "+session.file+" ends this session.";
        end.hidden=false;output(active);
      }
      resize();if(!panel.hidden)term.focus();
    }catch(e){if(seq===opening){status.textContent=e.message;again.hidden=false;}}
  }
  async function documentChanged(){
    const seq=++opening;const doc=current();viewDoc=doc;
    if(!doc){detach();hide();return;}
    if(!active&&panel.hidden)return;
    try{
      const existing=await call("inspect",{doc});
      if(seq===opening && (!existing || active?.id!==existing.id)){detach();hide();}
    }catch{if(seq===opening){detach();hide();}}
  }
  async function finish(restart=false){
    const s=active;if(!s){if(restart)show();return;}
    try{await call("end",{id:s.id});}
    catch(e){if(!s.ended){status.textContent=e.message;return;}}
    if(s!==active)return;detach();
    if(restart)show();else hide();
  }
  menu.onclick=show;el("terminal-hide").onclick=hide;end.onclick=()=>finish();again.onclick=()=>finish(true);
  document.addEventListener("keydown",e=>{
    if(e.ctrlKey&&!e.altKey&&!e.metaKey&&e.code==="Backquote"&&!document.querySelector("dialog[open]")){
      e.preventDefault();e.stopPropagation();if(!e.repeat){if(panel.hidden)show();else hide();}
    }
  },true);
  const grip=el("terminal-grip");
  function height(n){panel.style.setProperty("--terminal-height",Math.max(100,Math.min(panel.parentElement.clientHeight*.65,n))+"px");}
  grip.onpointerdown=e=>{if(e.button!==0)return;const y=e.clientY,h=panel.clientHeight;grip.setPointerCapture(e.pointerId);
    grip.onpointermove=ev=>height(h+y-ev.clientY);};
  grip.onlostpointercapture=()=>{grip.onpointermove=null;};
  grip.onkeydown=e=>{if(["ArrowUp","ArrowDown"].includes(e.key)){e.preventDefault();height(panel.clientHeight+(e.key==="ArrowUp"?24:-24));}};
  return {documentChanged};
}
