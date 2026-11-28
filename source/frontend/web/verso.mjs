import {api} from "./desktop.mjs";
import {publishedFile, publishedGuide} from "./publications.mjs";

function mountLocalVerso(el, current, active) {
  const pane = el("verso-pane"), workspace = el("workspace"), status = el("verso-status");
  const log = el("verso-log"), details = el("verso-details"), expand = el("verso-expand");
  let frame = el("verso-frame"), request, shown, attempted, incoming, timer, scrollY = 0, readiness = 0, blocked = false;
  let pinnedProject="";
  const visible = () => active() && !pane.hidden && !el("side").hidden;
  const same = (a,b) => a && b && a.doc === b.doc && a.source === b.source;
  const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
  function maximize(on) {
    workspace.classList.toggle("verso-expanded", on);
    expand.textContent = on ? "Restore split" : "Expand";
    expand.setAttribute("aria-pressed", String(on));
  }
  expand.onclick = () => maximize(!workspace.classList.contains("verso-expanded"));
  window.addEventListener("message", e => {
    if (incoming && e.source===incoming.contentWindow && e.origin===new URL(incoming.src).origin && e.data?.miraReaderReady===true) incoming.onload?.();
    if(shown && e.source===frame.contentWindow && e.origin===shown.origin && typeof e.data?.miraOutlineRef==="string")
      window.dispatchEvent(new CustomEvent("mira-outline-link",{detail:e.data.miraOutlineRef}));
    if (shown && e.source === frame.contentWindow && e.origin === shown.origin && Number.isFinite(e.data?.miraReaderY))
      scrollY = Math.max(0,e.data.miraReaderY);
  });
  function display(url, snapshot, label) {
    incoming?.remove();
    const next = frame.cloneNode(false);
    incoming = next;
    next.removeAttribute("id");
    next.hidden = false;
    next.className = "verso-incoming";
    const origin = new URL(url).origin;
    next.onload = () => {
      next.onload = null;
      if (incoming !== next || !active() || !same(current(),snapshot)) { next.remove(); return; }
      incoming = null;
      next.id = "verso-frame";
      next.className = "";
      frame.remove(); frame = next; shown = {...snapshot,origin};
      if (scrollY) next.contentWindow.postMessage({miraRestoreY:scrollY},origin);
      status.textContent = label;
    };
    next.src = url;
    pane.append(next);
  }
  function stopRequest() {
    const ticket = request;
    if (!ticket) return;
    request = null;
    attempted = null;
    if (ticket.job) api("verso/stop", {doc:ticket.doc,job:ticket.job}).catch(()=>{});
  }
  async function render(force = false) {
    clearTimeout(timer);
    if (!visible() || request || pinnedProject) return;
    const snapshot = current();
    if (!snapshot.doc) return;
    const enable = el("verso-enable");
    if (snapshot.awaiting) { enable.hidden=false; enable.textContent="Check in Lean"; status.textContent = "Check this draft in Lean to preview it."; return; }
    if (!force && same(snapshot,attempted)) return;
    attempted = snapshot;
    const ticket = request = {doc:snapshot.doc};
    const startedAt = readiness;
    blocked = false; enable.hidden = true;
    status.textContent = shown ? "Updating…" : "Opening preview…";
    try {
      let result = await api("verso/start",{doc:snapshot.doc,source:snapshot.source});
      ticket.job = result.job;
      if (request !== ticket) {
        if (!result.done) api("verso/stop",{doc:ticket.doc,job:ticket.job}).catch(()=>{});
        return;
      }
      while (request === ticket && !result.done) {
        if (result.phase) status.textContent = result.phase;
        await sleep(130);
        if (request !== ticket) return;
        result = await api("verso/status",{doc:ticket.doc,job:ticket.job});
      }
      if (request !== ticket || !same(current(),snapshot)) return;
      log.textContent = result.log || "";
      if (result.success) { details.open=false; display(result.outcome,snapshot,result.phase==="Built page"?"Built page":"Live"); }
      else {status.textContent = shown ? "Preview failed · showing previous preview" : result.phase; details.open=true;}
    } catch (error) {
      if (request !== ticket || !same(current(),snapshot)) return;
      blocked = /trust this project|setup to finish/i.test(error.message);
      enable.hidden = !/trust this project/i.test(error.message);
      if (!enable.hidden) enable.textContent = "Trust project and preview";
      status.textContent = error.message;
    } finally {
      if (request === ticket) {
        request = null;
        if (blocked && readiness !== startedAt) attempted=null;
        if (!attempted || !same(snapshot,current())) schedule();
      }
    }
  }
  function schedule() {
    clearTimeout(timer);
    if (!visible() || pinnedProject) return;
    status.textContent = "Updating…";
    timer = setTimeout(() => render(), 180);
  }
  const refresh=el("verso-refresh");
  refresh.onclick=()=>{if(pinnedProject){pinnedProject="";refresh.textContent="Refresh";frame.hidden=true;shown=attempted=null;}render(true);};
  return {
    open() { if (blocked) attempted=null; render(); },
    edited() { schedule(); },
    saved() { if (!same(attempted,current()) && !same(shown,current())) schedule(); },
    trusted() {
      readiness++;
      if (blocked) { attempted=null; if (visible()) render(); }
      else if (!attempted && visible()) render();
    },
    hide() { clearTimeout(timer); stopRequest(); maximize(false); },
    pinOutline(){if(shown?.project){pinnedProject=shown.project;clearTimeout(timer);stopRequest();status.textContent="Proof outline";refresh.textContent="Resume live preview";}},
    pinned(){return !!pinnedProject;},
    reset(project) {
      if(project && project===pinnedProject && shown)return;
      pinnedProject="";refresh.textContent="Refresh";
      clearTimeout(timer);
      stopRequest(); shown = attempted = null; blocked=false; scrollY=0; el("verso-enable").hidden=true;
      incoming?.remove(); incoming=null;
      frame.hidden=true; frame.removeAttribute("src"); status.textContent=log.textContent=""; details.open=false;
    },
  };
}

export function mountVerso(el, current) {
  const pane = el("verso-pane"), status = el("verso-status"), notice = el("verso-notice");
  const online = el("verso-online"), localButton = el("verso-local"), browser = el("verso-browser");
  const offer = el("verso-offer"), retry = el("verso-retry"), back = el("verso-back");
  let mode = "idle", options, target, controller, remote, pdf, openedURL, pendingPage;
  let excerpt="", followed=false;
  function contextChanged(){document.dispatchEvent(new Event("page-context"));}
  function pageExcerpt(html,url){
    if(!html)return "";
    const template=document.createElement("template");template.innerHTML=html;
    const content=template.content;
    content.querySelectorAll("script,style,nav,header,footer,aside,svg,noscript").forEach(n=>n.remove());
    let fragment;
    try{fragment=decodeURIComponent(new URL(url).hash.slice(1));}catch{}
    const article=(fragment && content.getElementById(fragment)?.closest("section,article,.decl")) || content.querySelector("main,article,[role=main],.document") || content;
    return (article.textContent||"").replace(/[ \t]+/g," ").replace(/\n\s*\n/g,"\n").trim().slice(0,12500);
  }
  const local = mountLocalVerso(el,current,()=>mode==="local");
  const visible = () => !pane.hidden && !el("side").hidden;
  const manual = () => current().manual;
  const guide = () => publishedGuide(options?.repository);
  const match = () => publishedFile(guide(),options?.file);
  const canRender = () => !target && (options?.local || manual());
  function cancel() {controller?.abort(); controller=null;}
  function clearRemote() {
    remote?.remove(); remote=null;
    if (pdf) URL.revokeObjectURL(pdf);
    pdf=null; openedURL=""; pendingPage=null; excerpt="";followed=false;
  }
  function controls() {
    const book=guide();
    localButton.hidden = mode==="local" || !(canRender() || (!target && options?.built && !current().dirty));
    localButton.textContent = canRender() ? "Preview my edits" : "Built page";
    online.hidden=mode!=="local" || !book;
    online.textContent=match()?.label || book?.label || "Published page";
    el("verso-details").hidden=mode!=="local";
    el("verso-refresh").hidden=mode!=="local";
    if(mode!=="local") el("verso-enable").hidden=true;
    browser.hidden=!openedURL;
    if(openedURL) browser.href=openedURL; else browser.removeAttribute("href");
    contextChanged();
    back.hidden=!target; back.textContent=target?.backLabel||"Back";
  }
  function message(text="") {notice.textContent=text; notice.hidden=!text;}
  function clearView() {
    cancel(); clearRemote(); local.reset(); mode="idle";
    offer.hidden=retry.hidden=true; message(); controls();
  }
  function useLocal() {
    clearView(); mode="local"; controls(); local.open();
  }
  function offerBook(text) {
    clearView(); mode="offer";
    const book=guide();
    status.textContent=book?.title||"";
    if (book) {
      offer.hidden=false; offer.textContent="Open "+book.label.toLowerCase();
      openedURL=book.url;
    }
    message(text); controls();
  }
  async function showPage(page) {
    const book=guide();
    if(!book || !page)return;
    clearView(); mode="published"; pendingPage=page; openedURL=page.url;
    status.textContent="Opening "+book.title+"…"; controls();
    const own=controller=new AbortController();
    try {
      const result=await api("verso/published",{url:page.url},own.signal);
      if(controller!==own)return;
      if(result.missing && page.url!==book.url) {
        offerBook("This file has no page in the published edition."); return;
      }
      if(result.missing)throw Error("The publisher could not find this guide.");
      openedURL=result.url;
      excerpt=pageExcerpt(result.excerptHTML,openedURL);
      status.textContent=(result.chapter?"Book chapter":page.label)+" · "+book.title;
      if(result.browserOnly) {
        message("The publisher requires this page to open in a browser."); controls(); return;
      }
      remote=document.createElement("iframe");
      remote.className="verso-publication"; remote.title=book.title+" — "+page.label;
      remote.referrerPolicy="no-referrer";
      if(result.pdf) {
        const bytes=Uint8Array.from(atob(result.pdf),c=>c.charCodeAt(0));
        pdf=URL.createObjectURL(new Blob([bytes],{type:"application/pdf"}));
        remote.src=pdf;
      } else {
        remote.setAttribute("sandbox",result.frameURL?"allow-scripts allow-same-origin allow-forms":"allow-scripts allow-same-origin");
        remote.src=result.frameURL || openedURL;
      }
      const frame=remote;
      let loads=0;
      frame.onload=()=>{if(remote===frame && !result.frameURL && ++loads>1){followed=true;excerpt="";contextChanged();}};
      pane.append(frame); controls();
    } catch(e) {
      if(controller!==own)return;
      status.textContent=book.title; message(e.message); retry.hidden=false;
    } finally {if(controller===own)controller=null;}
  }
  function primary(explicit=false) {
    const file=match(), book=guide();
    if(!target && (manual() || options?.built && !current().dirty && current().trusted)) {useLocal();return;}
    if(file) showPage(file);
    else if(book && explicit) showPage({url:book.url,label:book.label});
    else if(book) offerBook("This guide covers the project as a whole.");
    else if(canRender()) useLocal();
    else offerBook("This project has no configured Verso renderer or published guide.");
  }
  async function open() {
    if(!visible())return;
    if(mode==="local"){local.open();return;}
    if(controller || mode!=="idle")return;
    if(pendingPage){showPage(pendingPage);return;}
    if(target) {options=target; primary(target.openBook); return;}
    if(!current().doc)return;
    const own=controller=new AbortController();
    status.textContent="Finding preview…";
    try {
      const doc=current().doc;
      const info=await api("verso/options",{doc},own.signal);
      if(controller!==own || doc!==current().doc)return;
      options=info; controller=null; primary();
    } catch(e) {
      if(controller===own){message(e.message);status.textContent="";retry.hidden=false;}
    } finally {if(controller===own)controller=null;}
  }
  window.addEventListener("message",async event=>{
    if(!remote || event.source!==remote.contentWindow || event.origin!==new URL(remote.src).origin ||
       guide()?.format!=="module-docs")return;
    if(event.data?.type==="mathlib-link" && navigator.userActivation.isActive){
      try{await api("catalog/link",{url:event.data.href});}catch(e){message(e.message+" Use Open in browser to follow this link from the publisher’s page.");}
      return;
    }
    if(event.data?.type!=="mathlib-page" || typeof event.data.path!=="string")return;
    const book=guide(), url=new URL(event.data.path,book.url);
    if(!url.href.startsWith(book.url))return;
    openedURL=url.href;followed=false;
    pendingPage={url:openedURL,label:String(event.data.title||book.label).slice(0,300)};
    excerpt=String(event.data.passage||"").slice(0,12500);
    status.textContent=pendingPage.label+" · "+book.title; controls();
  });
  browser.onclick=async e=>{
    e.preventDefault();
    try {await api("catalog/link",{url:openedURL});}catch(err){message(err.message);}
  };
  localButton.onclick=useLocal;
  offer.onclick=()=>showPage({url:guide().url,label:guide().label});
  online.onclick=()=>{const page=match();if(page)showPage(page);else offerBook("This guide covers the project as a whole.");};
  retry.onclick=()=>{retry.hidden=true;if(pendingPage)showPage(pendingPage);else open();};
  back.onclick=()=>{const restore=target?.restore;target=options=null;clearView();restore?.();if(visible())open();};
  return {
    open, edited(){if(mode==="local")local.edited();else controls();},
    saved(){if(mode==="local")local.saved();},
    trusted(){if(mode==="local")local.trusted();else if(mode==="offer"&&!target){clearView();open();}},
    hide(){
      if(target){target.discard?.();target=options=null;clearView();}
      if(controller){cancel();if(mode==="published")mode="idle";}
      local.hide();
    },
    pinOutline(){if(mode==="local")local.pinOutline();},
    pinned:local.pinned,
    reset(project){
      if(local.pinned()){local.reset(project);if(local.pinned())return;}
      target?.discard?.();target=options=null;clearView();
    },
    publication(request){target?.discard?.();target=request;options=request;clearView();},
    chatContext(){
      const book=guide();
      if(!visible() || !book || mode==="local")return null;
      const label=followed?book.title+" · linked page":book.title+" · "+(pendingPage?.label||book.label);
      const info=[label,"Published guide: "+book.url,!followed && openedURL && "Opened page: "+openedURL,
        excerpt || "The displayed text is unavailable. Ask the reader to paste the passage for a question about exact wording."].filter(Boolean).join("\n\n");
      return {page:true,scope:"file",repository:target?.chatOwner?target.chatOwner.repository:target?.repository,chatTitle:target?.chatOwner?.chatTitle || (target?book.title:undefined),doc:current().doc,file:book.title,range:label,anchor:label,passage:excerpt.slice(0,4000),nearby:excerpt.slice(0,2800),readings:info};
    },
    browsing(){return !!target;}
  };
}
