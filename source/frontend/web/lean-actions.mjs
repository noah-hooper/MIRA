import {StateEffect, StateField} from "@codemirror/state";
import {Decoration, EditorView, WidgetType, GutterMarker, gutter, keymap} from "@codemirror/view";
import {api} from "./desktop.mjs";

const setOffer = StateEffect.define();
const setProcessing = StateEffect.define();

class InlineOffer extends WidgetType {
  constructor(label, apply) { super(); this.label=label; this.apply=apply; }
  toDOM() {
    const b=document.createElement("button");
    b.type="button"; b.className="lean-inline-offer"; b.textContent=this.label;
    b.title=this.label; b.setAttribute("aria-label",this.label);
    b.onmousedown=e=>e.preventDefault();
    b.onclick=e=>{e.preventDefault();this.apply();};
    return b;
  }
}
const offer = StateField.define({
  create:()=>Decoration.none,
  update(value,tr) {
    if(tr.docChanged || tr.selection)value=Decoration.none;
    for(const e of tr.effects)if(e.is(setOffer)) {
      const v=e.value;
      value=v?Decoration.set([Decoration.widget({widget:new InlineOffer(v.label,v.click),side:1}).range(v.pos)]):Decoration.none;
    }
    return value;
  },
  provide:f=>EditorView.decorations.from(f)
});
const processing = StateField.define({
  create:()=>[],
  update(value,tr) {
    if(tr.docChanged)value=[];
    for(const e of tr.effects)if(e.is(setProcessing))value=e.value;
    return value;
  }
});
const runningMark = new class extends GutterMarker {elementClass="lean-line-running";};
const stoppedMark = new class extends GutterMarker {elementClass="lean-line-stopped";};
export function nativeExtensions(tools) {
  return [offer,processing,gutter({
    class:"lean-progress",renderEmptyElements:false,
    lineMarker(view,line) {
      const n=view.state.doc.lineAt(line.from).number-1;
      const r=view.state.field(processing).find(r=>r.from<=n && n<=r.to);
      return r ? (r.fatal?stoppedMark:runningMark) : null;
    },
    lineMarkerChange:u=>u.startState.field(processing)!==u.state.field(processing)
  }), keymap.of([{key:"Mod-.",run:()=>{tools.quickFixes();return true;}}])];
}

// Keep each range bounded to the visible file. Lean's end position is exclusive.
export function processingRanges(rows, prefix, last) {
  return (rows||[]).map(r=>{
    const {start,end}=r.range;
    return {from:Math.max(0,start.line-prefix),to:Math.min(last,end.line-prefix-(end.character===0&&end.line>start.line?1:0)),fatal:r.kind===2};
  }).filter(r=>r.to>=r.from);
}

export function watchProcessing(view, id, prefix, isCurrent, showPhase, showMessages) {
  const control=new AbortController();
  let timer,previous="",sequence=-1,dependency=""; const started=Date.now();
  async function poll() {
    try {
      const result=await api("editor/progress",{doc:id,since:sequence},control.signal);
      if(control.signal.aborted || !isCurrent())return;
      if(result.messages){
        sequence=result.sequence;const rows=result.messages.messages||[];
        const builds=rows.map(x=>x.message.match(/\[(\d+)\/(\d+)\]\s*(?:Built|Building|Replayed)\s+([^\s]+)/i));
        const last=builds.filter(Boolean).at(-1);dependency=last?"Building dependencies · "+last[1]+"/"+last[2]+" · "+last[3]:"";
        const proofMessages=rows.filter((_,i)=>!builds[i]);showMessages?.({...result.messages,messages:proofMessages,messageTotal:result.messages.messageTotal-(rows.length-proofMessages.length)});
      }
      const ranges=processingRanges(result.ranges,prefix,view.state.doc.lines-1);
      const key=JSON.stringify(ranges);
      if(key!==previous){view.dispatch({effects:setProcessing.of(ranges)});previous=key;}
      const elapsed=Math.floor((Date.now()-started)/1000),time=elapsed>=2?" · "+elapsed+" s":"";
      if(result.phase==="Starting Lean"){const last=(result.output||"").split(/[\r\n]+/).filter(Boolean).at(-1)||"";showPhase((/download|fetch|install/i.test(last)?last.slice(0,150):"Starting Lean…")+time);}
      else if(dependency)showPhase(dependency+time);
      else if(ranges.length)showPhase("Lean is checking line "+(ranges[0].from+prefix+1)+(ranges[0].to>ranges[0].from?"–"+(ranges[0].to+prefix+1):"")+"…"+time);
      else showPhase("Checking with local Lean…");
    } catch { /* The diagnostics request reports setup and server errors. */ }
    if(!control.signal.aborted && isCurrent())timer=setTimeout(poll,180);
  }
  poll();
  return ()=>{control.abort();clearTimeout(timer);if(!view.destroyed && isCurrent())view.dispatch({effects:setProcessing.of([])});};
}

// Target a selected step, a tactic on its own line, a placeholder, or the body after 'by'.
export function stepTarget(state) {
  const d=state.doc,s=state.selection.main,line=d.lineAt(s.from);
  if(!s.empty && !/^\s*$/.test(d.sliceString(s.from,s.to))) {
    const word=d.sliceString(s.from,s.to);
    const before=line.text.slice(0,s.from-line.from);
    return {from:s.from,to:s.to,prefix:/^(?:sorry|admit|_|\?_)$/.test(word) && /(?::=|=>)\s*$/.test(before)?"by ":""};
  }
  const code=(line.text.split("--")[0]).trimEnd(), indent=line.text.match(/^\s*/)[0];
  let pos=s.head-line.from;
  const placeholders=[...code.matchAll(/\b(?:sorry|admit)\b|\?_\b/g)];
  const placeholder=placeholders.find(m=>m.index<=pos && pos<=m.index+m[0].length);
  if(placeholder){
    const at=line.from+placeholder.index;
    return {from:at,to:at+placeholder[0].length,prefix:/(?::=|=>)\s*$/.test(code.slice(0,placeholder.index))?"by ":""};
  }
  const by=[...code.matchAll(/\bby\b/g)].at(-1);
  if(by){
    const start=by.index+2,tail=code.slice(start),ws=tail.match(/^\s*/)[0].length;
    return {from:line.from+start+ws,to:line.from+code.length,prefix:tail?"":" "};
  }
  if(!code){
    let suggested=indent;
    for(let n=line.number-1;n>0;n--){
      const prev=d.line(n).text.split("--")[0].trimEnd();
      if(!prev.trim())continue;
      const wanted=prev.match(/^\s*/)[0]+(/(?:\bby|=>|·)\s*$/.test(prev)?"  ":"");
      if(wanted.length>suggested.length)suggested=wanted;
      break;
    }
    return {from:line.from+indent.length,to:line.from+indent.length,prefix:suggested.slice(indent.length)};
  }
  const bullet=code.slice(indent.length).match(/^[·•]\s*/)?.[0]||"";
  return {from:line.from+indent.length+bullet.length,to:line.from+code.length,prefix:""};
}

export function mountLeanActions({el,current,enable,notify}) {
  const box=el("lean-action-box"),host=el("lean-action-results"),title=el("lean-action-title"),toggle=el("lean-fixes");
  let request,timer,lastKey="",ticket=0,previousFocus;
  const snapshot=()=>{
    const s=current(); if(!s.editor)return null;
    const v=s.editor.view, sel=v.state.selection.main;
    return {...s,view:v,doc:v.state.doc,from:sel.from,to:sel.to,head:sel.head};
  };
  const valid=(s,t)=>t===ticket && !s.view.destroyed && current().editor?.view===s.view && s.view.state.doc===s.doc && s.view.state.selection.main.from===s.from && s.view.state.selection.main.to===s.to && current().enabled;
  function cancel(){ticket++;request?.abort();clearTimeout(timer);}
  function dismiss(focus=false){
    cancel();box.hidden=true;toggle.setAttribute("aria-expanded","false");
    if(focus){if(previousFocus===toggle)toggle.focus();else current().editor?.view.focus();}
  }
  function display(name,text){
    title.textContent=name;box.hidden=false;toggle.setAttribute("aria-expanded","true");host.replaceChildren();
    if(text){const p=document.createElement("p");p.setAttribute("role","status");p.textContent=text;host.append(p);}
  }
  function changeSet(s,action){
    if(!action.changes?.length)return null;
    const edits=action.changes.map(e=>({from:e.from-s.prefix,to:e.to-s.prefix,insert:e.insert}));
    return edits.every(e=>e.from>=0 && e.from<=e.to && e.to<=s.doc.length)?edits:null;
  }
  async function apply(s,t,action,at) {
    if(!valid(s,t))return;
    try{
      if(action.resolve){
        const resolved=await api("editor/actions",{doc:s.live.preview,offset:at+s.prefix,resolve:action.resolve},request.signal);
        if(!valid(s,t))return;
        action=resolved?.[0]||{};
      }
      const edits=changeSet(s,action);
      if(!edits){display("Lean suggestions","This action is unavailable for the current draft.");return;}
      dismiss();s.editor.applyEdits(edits,"input.lean");s.view.focus();notify("Applied Lean suggestion.");
    }catch(e){if(valid(s,t))display("Lean suggestions",e.message);}
  }
  function choices(s,t,actions,at,step) {
    display(step?"Suggested proof steps":"Lean quick fixes");
    if(!actions.length){
      display(title.textContent,step?"Lean found no suggestion here. Select a tactic, a blank proof line, or a sorry.":"Lean has no quick fix at this position.");
      return;
    }
    actions.forEach(a=>{
      const b=document.createElement("button");b.type="button";b.className="lean-choice";
      b.textContent=a.title;b.onclick=()=>apply(s,t,a,at);host.append(b);
    });
    host.querySelector("button")?.focus({preventScroll:true});
  }
  async function load(manual,step=false) {
    cancel();
    const s=snapshot(),t=ticket;
    if(!s)return;
    if(manual)previousFocus=document.activeElement;
    if(!s.enabled || !s.live?.preview){
      if(manual){
        display("Lean suggestions",s.enabled?"Lean is checking this draft. Try again when it finishes.":"Enable Lean for this file to get suggestions.");
        if(!s.enabled){const b=document.createElement("button");b.type="button";b.textContent="Check in Lean";b.onclick=()=>{dismiss();enable();};host.append(b);}
      }
      return;
    }
    if(!s.editable){if(manual)display("Lean suggestions","Open a variation to apply edits to this source.");return;}
    const ctrl=request=new AbortController(),at=s.head;
    if(manual) display(step?"Suggested proof steps":"Lean quick fixes",step?"Lean is trying tactics on this goal…":"Looking for suggestions…");
    try{
      let rows;
      if(step){
        const p=stepTarget(s.view.state);
        rows=await api("editor/suggest",{doc:s.live.preview,offset:p.from+s.prefix,end:p.to+s.prefix,prefix:p.prefix},ctrl.signal);
      }else rows=await api("editor/actions",{doc:s.live.preview,offset:at+s.prefix},ctrl.signal);
      if(!valid(s,t))return;
      const actions=(rows||[]).filter(a=>a.resolve || changeSet(s,a));
      if(manual){choices(s,t,step?actions:[...(s.repairs||[]),...actions],at,step);return;}
      if(actions.length){
        const one=actions.length===1;
        s.view.dispatch({effects:setOffer.of({pos:s.doc.lineAt(at).to,
          label:one?actions[0].title:"Lean suggestions ("+actions.length+")",
          click:()=>{if(!valid(s,t)){load(true);return;}if(one)apply(s,t,actions[0],at);else choices(s,t,actions,at,false);}
        })});
      }
    }catch(e){if(manual && valid(s,t))display("Lean suggestions",e.message);}
  }
  function refresh(force=false){
    const s=snapshot();
    const key=s?[s.id,s.revision,s.from,s.to,s.live?.preview,s.auto].join("|"):"";
    if(!force && key===lastKey)return;
    lastKey=key;dismiss();
    if(!s)return;
    queueMicrotask(()=>{
      if(s.view.destroyed || s.view.state.doc!==s.doc)return;
      if(s.view.state.field(offer).size)s.view.dispatch({effects:setOffer.of(null)});
    });
    if(!s.enabled || !s.live || !s.auto || s.from!==s.to || !s.editable)return;
    const n=s.doc.lineAt(s.head).number-1+s.prefixLines;
    const diag=[...(s.live.diagnostics||[]),...(s.live.messages||[])];
    if(diag.some(x=>x.range.start.line<=n && n<=x.range.end.line))timer=setTimeout(()=>load(false),120);
  }
  el("close-lean-actions").onclick=()=>dismiss(true);
  box.onkeydown=e=>{
    if(e.key==="Escape"){e.preventDefault();e.stopPropagation();dismiss(true);}
    else if(e.key==="ArrowDown"||e.key==="ArrowUp"){
      const buttons=[...host.querySelectorAll("button")];if(!buttons.length)return;
      e.preventDefault();buttons[(buttons.indexOf(document.activeElement)+(e.key==="ArrowDown"?1:-1)+buttons.length)%buttons.length].focus();
    }
  };
  document.addEventListener("pointerdown",e=>{if(!box.hidden && !box.contains(e.target) && !toggle.contains(e.target))dismiss();});
  window.addEventListener("mira-typing",()=>refresh(true));
  toggle.onclick=()=>box.hidden?load(true):dismiss(true);

  return {refresh,open:()=>load(true),close:dismiss};
}
