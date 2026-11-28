import {mountTerminal} from "./terminal.mjs";
import {mountInteractiveInfoview} from "./interactive-infoview.mjs";
import {mountChatDock} from "./chat-dock.mjs";
import {connectionMap} from "./connections.mjs";
import {resolveProjectPath} from "./chat-edits.mjs";
import {mountContextMenu} from "./context-menu.mjs";
import {mountBlueprint} from "./blueprint.mjs";
import {mountNotebook} from "./notebook.mjs";
import {mountVerso} from "./verso.mjs";
import {mountShortcuts} from "./shortcuts.mjs";
import {mountBooks} from "./library-sections.mjs";
import {mountBookmarks} from "./bookmarks.mjs";
import {mountLeanActions, watchProcessing} from "./lean-actions.mjs";
import {missingImports} from "./import-repair.mjs";
import {mountUses} from "./uses.mjs";
import {mountResearch} from "./research.mjs";
import {mountProofBrowser} from "./proof-browser.mjs";
import {theoremInsertion} from "./theorem-import.mjs";
import { outline } from "./overview.mjs";
import { mountAppearance } from "./appearance.mjs";
import { editPlan, editorTarget } from "./chat-edits.mjs";
import { projectExplorer } from "./explorer.mjs";
import {
  showDiagnostics,
  importUnderCursor,
  offsetAt,
} from "./lean-editor.mjs";
import { api, leave, flushDraft, openReferencePopup } from "./desktop.mjs";
import { createProofEditor } from "./editor.mjs";
import { rangeLabel, restoreHunk, tokenAt } from "./changes.mjs";
import { mountChat } from "./chat.mjs";
import { renderInline as rich } from "./proof-markdown.mjs";
import { tacticDescription } from "./tactics.mjs";

const el = (id) => document.getElementById(id);
let chatDock,blueprint;
const proofTabs = ["inspect", "verso", "changes"];
let versoPreview, previewAfterTrust = "";
const filePanes = new Map();
const element = (tag, text, className) => {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text != null) node.textContent = text;
  return node;
};
const tokenPattern = /[\p{L}\p{N}\p{M}_'!?]+|\s+|[^\s]/gu;
let proof,
  states,
  receipts = [],
  editor,
  chat,
  filename = "",
  original = "",
  source = "",
  starter = false,
  starterSource = "",
  worked = true,
  docID = "",
  live = null,
  liveInfo = null,
  inspectEpoch = 0,
  checkEpoch = 0;
let first = 0,
  last = 0,
  picked = "",
  cardRef = null,
  pane = "inspect",
  receipt = null;
let revision = Date.now() * 1000,
  timer,
  receiptTimer,
  dirty = false;
let research, activeKey = "", variation = false, sampleContext = false;
let setupEvidence = "";
let browserQuery = null, proofBrowser = null, notebook;
let awaitingAssistantCheck = false, hasAssistantHistory = false;
let beforeAssistantEdit = null, reviewedDraft = null;
const base = () => ((worked || sampleContext) ? proof.firstLine : 1);
function label() {
  if (!editor) return "";
  const {doc,selection} = editor.view.state;
  const {from,to,empty} = selection.main, line = doc.lineAt(from);
  const col = [...doc.sliceString(line.from, from)].length + 1;
  if (empty) return "Line " + (first+base()) + ", Col " + col;
  if (first === last && !picked.includes("\n")) {
    const end = col + [...picked].length - 1;
    return "Line " + (first+base()) + ", Col " + col + (col === end ? "" : "–" + end);
  }
  return rangeLabel(first+base(),last+base()) + " · " + [...doc.sliceString(from,to)].length + " chars";
}
const published = () => worked && source === proof.source;
const wholeFile = () =>
  worked ? proof.prefix + source + proof.suffix : source;
const sameAnchor = (a, b) =>
  a &&
  b &&
  a.line === b.line &&
  a.col === b.col &&
  a.side === b.side &&
  a.goal === b.goal;
let saveQueue = Promise.resolve(),
  lastSnapshot = null,
  serial = 0;
function snapshot() {
  serial = Math.max(serial + 1, Date.now() * 1000);
  return {
    doc: docID,
    seq: serial,
    draft: { source, editor: editor.serialize(), awaitingAssistantCheck, hasAssistantHistory },
  };
}
function saveNow() {
  clearTimeout(timer);
  if (!editor || !dirty) return saveQueue;
  const id = docID,
    data = snapshot();
  lastSnapshot = data;
  dirty = false;
  saveQueue = saveQueue.then(async () => {
    try {
      await api("draft/save", data);
      if (lastSnapshot === data) lastSnapshot = null;
    } catch (e) {
      if (id === docID) {
        dirty = true;
        el("message").textContent = "Draft could not be saved. " + e.message;
      }
    }
  });
  return saveQueue;
}
function scheduleSave() {
  dirty = true;
  clearTimeout(timer);
  timer = setTimeout(saveNow, 280);
}
window.addEventListener("pagehide", () => {
  if (editor && dirty) flushDraft(snapshot());
  else if (lastSnapshot) flushDraft(lastSnapshot);
  leave();
});
window.addEventListener("blur", saveNow);
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "hidden") saveNow();
});

function meaning(node, title, values, formal = false) {
  const parts = (Array.isArray(values) ? values : [values]).filter(Boolean);
  if (!parts.length) return;
  const section = element("section", null, "meaning");
  section.append(element("h3", title));
  for (const value of parts) {
    const p = element(formal ? "pre" : "p", null, formal ? "math" : "");
    if (formal) p.textContent = value;
    else rich(p, value);
    section.append(p);
  }
  node.append(section);
}
function textButton(text, action) {
  const b = element("button", text);
  b.type = "button";
  b.addEventListener("click", action);
  return b;
}
function dropLive() {
  el("stop-check").hidden=true;checkingPreview="";partialReport=null;goalPending=false;goalLocation="";cursorRequest?.abort();
  el("live-frame").replaceChildren();
  el("live-panel").hidden = true;
  checkEpoch++;
  el("check").disabled = false;
}

function sourceCard(anchor) {
  if (!anchor) return null;
  const local = sameAnchor(liveInfo?.ref, anchor) ? liveInfo.card : null;
  if (anchor.side==="cursor" || !published() || !states || (anchor.side !== "source" && liveInfo?.evidence)) return local;
  const data = states.lines[anchor.line];
  const id =
    anchor.side === "source"
      ? data?.source[anchor.col]
      : data?.goals[anchor.side + "/" + anchor.goal + "/" + anchor.col];
  return Number.isInteger(id) ? states.cards[id] : local;
}

let checkingPreview="", partialReport=null, cursorRequest, goalPending=false, goalLocation="";
let bookmarks;
let repairSource,repairOriginal,repairList=[],uses,attachedExample;
function repairs(){
  if(repairSource!==source || repairOriginal!==original){
    repairSource=source;repairOriginal=original;repairList=missingImports(original,source);
  }
  return repairList;
}
function diagnosticRows(report){
  return [...(report?.diagnostics||[]),...(report?.messages||[])];
}
function jumpMessage(d){
  const pos={...d.range.start,line:d.range.start.line-prefixLines()};
  gotoPosition(pos);
  if(/(?:Try (?:this|these):|\[apply\])/i.test(d.message))leanActions.open();
}
function messageRows(host,rows){
  host.replaceChildren();
  for(const d of rows){
    const level=["","Error","Warning","Info","Hint"][d.severity]||"Info";
    const b=textButton("",()=>jumpMessage(d));b.className="info-message";
    b.append(element("span",level,"severity level-"+d.severity),
      element("span",(d.range.start.line-prefixLines()+base())+":"+(d.range.start.character+1),"msg-position"),
      element("code",d.message.replace(/\[apply\]\s*/g,"")));
    host.append(b);
  }
}
function goalText(g, loc) {
  const pre=element("pre", null, "info-goal");
  let offset=0;
  for (const [index,target] of (g.targets||[]).entries()) {
    if (!target) continue;
    const marker=["⊢ ","∣ "].map(s=>g.text.indexOf(s+target,offset)).filter(n=>n>=0);
    if (!marker.length) continue;
    const at=Math.min(...marker)+2;
    pre.append(g.text.slice(offset,at));
    for (const token of target.matchAll(tokenPattern)) {
      const word=token[0];
      if (/^\s+$/.test(word)) {pre.append(word);continue;}
      const b=textButton(word,async()=>{
        const snapshot=live?.preview||checkingPreview, view=editor.view;
        if(!snapshot||g!==cursorGoal||goalPending||goalLocation!==loc)return;
        const point=view.state.selection.main.head+((worked||sampleContext)?proof.prefix.length:0);
        const serial=++inspectEpoch;
        try{
          const card=await api("symbol",{doc:snapshot,offset:point,goal:{kind:g.kind,index,text:target,offset:token.index}});
          if(serial!==inspectEpoch||snapshot!==(live?.preview||checkingPreview)||g!==cursorGoal)return;
          const ref={line:first,side:"cursor",goal:index,col:token.index,word};
          liveInfo={ref,card:card?.mode==="live"?card:null};inspect(ref);
          el("symbol-details").open=true;
          el("symbol-details").scrollIntoView({block:"nearest"});
        }catch(e){if(serial===inspectEpoch)message(e.message);}
      });
      b.className="goal-token";b.setAttribute("aria-label","Inspect "+word+" in goal");pre.append(b);
    }
    offset=at+target.length;
  }
  pre.append(g.text.slice(offset));return pre;
}
let allRowsReport, hereReport, hereLine=-1;
function renderGoals(){
  interactiveInfoview?.refresh();
  if(!editor)return;
  const doc=editor.view.state.doc,head=editor.view.state.selection.main.head,ln=doc.lineAt(head);
  const n=ln.number-1+prefixLines(),loc=filename+":"+(ln.number+base()-1)+":"+(head-ln.from+1);
  el("inspect-position").textContent=loc;
  el("info-phase").textContent=goalPending&&cursorGoal&&goalLocation!==loc?"Updating…":"";
  el("state-origin").textContent="";
  const report=live||partialReport;
  if(report!==allRowsReport){
    allRowsReport=report;
    const entries=diagnosticRows(report);
    el("file-messages").hidden=!entries.length;
    const count=(report?.total||0)+(report?.messageTotal||0);
    el("all-message-label").textContent="All messages ("+count+")";
    messageRows(el("file-message-list"),entries);
    if(entries.length<count)el("file-message-list").append(element("small","Showing "+entries.length+" of "+count+" messages.","subtle"));
    const repairBox=el("info-repairs");repairBox.replaceChildren();
    if(report?.diagnostics?.some(d=>d.severity===1)&&!worked&&!sampleContext){
      const missing=repairs();
      for(const fix of missing){
        const b=textButton(fix.title,()=>{if(!repairs().includes(fix))return;editor.applyEdits(fix.changes,"input.lean");editor.view.focus();});
        b.title="Restore this import from the original file and recheck the draft";repairBox.append(b);
      }
    }
  }
  let here=el("cursor-messages");
  if(n!==hereLine||report!==hereReport){
    hereLine=n;hereReport=report;
    const rows=diagnosticRows(report).filter(m=>m.range.start.line<=n&&m.range.end.line>=n);
    here.hidden=!rows.length;messageRows(el("cursor-message-list"),rows);
  }
  const host=el("step-goals");host.replaceChildren();
  const g=cursorGoal;
  if(g && ["tactic","term"].includes(g.kind) && g.text){
    const title=g.kind==="term"?"Expected type":g.targets?.length>1?"Goals ("+g.targets.length+")":"Goal";
    host.append(element("h3",title),goalText(g,loc));
    if(goalPending && goalLocation!==loc)host.append(element("small","From "+goalLocation,"subtle"));
  }else if(g?.kind==="closed")host.append(element("p","Goals accomplished.","goal-complete"));
  else if(!goalPending && !checkingPreview && !live && el("live-panel").hidden)
    host.append(element("p","Check this file to follow Lean at the cursor.","subtle"));
  else if(!goalPending && here.hidden && el("file-messages").hidden && g)
    host.append(element("p","No goal at this position.","subtle"));
  host.hidden=!host.childElementCount;
}
function renderReceipt() {
  const panel = el("check-status").parentElement;
  const saved = el("saved-check");
  saved.replaceChildren();
  saved.hidden = !receipt;
  panel.className = "check-copy";
  if (awaitingAssistantCheck) {
    panel.classList.add("draft");
    el("check-status").textContent = "Assistant edit · ready to check";
    el("check-detail").textContent = "Choose Check in Lean to run this draft.";
    return;
  }
  if (checkMessage) {
    panel.classList.add("busy");
    el("check-status").textContent = checkMessage;
    el("check-detail").textContent =
      checkMessage === "Checking with local Lean…"
        ? "The first check can download this project’s Lean version."
        : "";
    return;
  }
  if (live) {
    const pass = live.status === "accepted",
      pending = live.status === "incomplete";
    const unfinished=live.dependencies?.filter(d=>d.state==="unfinished")||[];
    if(unfinished.length){panel.classList.add("negative");el("check-status").textContent="Depends on an unfinished proof";el("check-detail").textContent=unfinished.map(d=>d.name+" — "+(d.origin || "Depends on sorryAx")).join("\n");return;}
    if (!pass) panel.classList.add("negative");
    el("check-status").textContent = pass
      ? (live.dependencyPending ? "Lean accepted · checking proof dependencies…" : live.dependencyUnavailable ? "Lean accepted · dependency check unavailable" : live.dependencies ? "Local Lean accepted this version" : "Lean accepted · proof dependencies unchecked")
      : pending
        ? "Proof contains an admitted step"
        : variation ? "This variation’s proof attempt failed" : "Local Lean reported an error";
    el("check-detail").textContent =
      live.diagnostics?.[0]?.message || (live.messageTotal ? "Lean returned "+live.messageTotal+" informational message"+(live.messageTotal===1?".":"s."):"Checked on this computer.");
    return;
  }
  if (receipt) {
    const valid = receipt.accepted;
    if (!valid) panel.classList.add("negative");
    el("check-status").textContent = valid
      ? "Lean accepted this version"
      : "Lean reported an error";
    el("check-detail").textContent =
      "Recorded with Lean " + proof.version + " for this exact file.";
    saved.append(
      element(
        "strong",
        valid ? "Recorded check passed" : "Recorded type error",
      ),
    );
    saved.append(
      element("p", "Lean " + proof.version + " checked this exact file."),
    );
    if (receipt.diagnostics)
      saved.append(element("pre", receipt.diagnostics, "math"));
  } else {
    panel.classList.add("draft");
    el("check-status").textContent = "Awaiting a Lean check";
    el("check-detail").textContent =
      "Enable Lean for live diagnostics, completions and proof goals.";
  }
}
async function identifyFile() {
  const epoch = revision;
  if (!worked || !globalThis.crypto?.subtle) return;
  const hash = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(wholeFile()),
  );
  if (epoch !== revision) return;
  const key = Array.from(new Uint8Array(hash), (n) =>
    n.toString(16).padStart(2, "0"),
  ).join("");
  receipt = receipts.find((r) => r.sha256 === key) || null;
  renderReceipt();
  chatDock?.refresh();
}

let syncJob = null,
  liveTimerCheck,
  allowLive = false,
  checkMessage = "",
  cursorGoal = null;
let terminalDock, interactiveInfoview;
let explorer,
  savedText = "",
  switching = false,
  activeVirtual = false;
const prefixLines = () =>
  (worked || sampleContext) ? (proof.prefix.match(/\n/g) || []).length : 0;
const message = (text) => {
  el("message").textContent = text;
};
const leanActions=mountLeanActions({el,enable:()=>openCheck(),notify:message,current:()=>({
  editor,id:docID,revision,enabled:allowLive && !awaitingAssistantCheck,editable:!activeVirtual||variation,
  live,repairs:live?.status==="errors"&&!worked&&!sampleContext?repairs():[],auto:el("suggestions").checked,prefixLines:prefixLines(),prefix:(worked||sampleContext)?proof.prefix.length:0
})});
async function syncCurrent(trust = false) {
  const epoch = revision,
    id = docID;
  if (syncJob?.epoch === epoch && (!trust || syncJob.trust))
    return syncJob.promise;
  const promise = api("editor/sync", {
    doc: id,
    source,
    revision: epoch,
    trust,
  });
  syncJob = { epoch, promise, trust };
  try {
    const result = await promise;
    if (result.status !== "synced" && syncJob?.promise === promise)
      syncJob = null;
    return result;
  } catch (e) {
    if (syncJob?.promise === promise) syncJob = null;
    throw e;
  }
}
async function queryLanguage(kind, offset, extra={}) {
  if (!allowLive || !editor || awaitingAssistantCheck) return null;
  const epoch = revision;
  try {
    const state = await syncCurrent();
    if (epoch !== revision || !state.preview) return null;
    const result = await api("editor/" + kind, {
      doc: state.preview, ...extra,
      offset: offset + ((worked || sampleContext) ? proof.prefix.length : 0),
    });
    return epoch === revision ? result : null;
  } catch {
    return null;
  }
}
function gotoPosition(pos) {
  if (!pos || !editor) return;
  const offset = offsetAt(editor.view.state.doc, pos);
  if (offset == null) return;
  editor.view.dispatch({ selection: { anchor: offset }, scrollIntoView: true });
  editor.view.focus();
}
function selectedImport(at) {
  const doc = editor.view.state.doc,
    line = doc.lineAt(at);
  return importUnderCursor(line.text, at - line.from);
}
async function followDefinition(at) {
  const previous = research.snapshot();
  const name = selectedImport(at),
    id = docID;
  if (name && explorer.info()?.active) {
    try {
      const item = await api("folder/import", { doc: id, name });
      if (item?.path && docID === id) {
        if (await explorer.open(item.path)) research.remember(previous);
        return;
      }
    } catch {}
  }
  if (!allowLive) {
    message(
      name
        ? "Open the project folder for this import, or enable Lean to resolve library modules."
        : "Enable Lean to go to this definition.",
    );
    return;
  }
  const dest = await queryLanguage("definition", at);
  if (id !== docID) return;
  if (dest?.same) {
    const p = { ...dest.pos, line: dest.pos.line - prefixLines() };
    gotoPosition(p);research.remember(previous);
  } else if (dest?.path) {if(await explorer.open(dest.path, dest.pos))research.remember(previous);}
  else
    message(
      "No project source location was returned at this position. Hover over the name for its Lean signature.",
    );
}
async function saveFile() {
  if(variation && editor){await switchDocument("variation/save",{source});return;}
  if (!editor || worked || activeVirtual || switching || source === savedText)
    return;
  const id = docID,
    value = source;
  try {
    await api("editor/save", { doc: id, source: value });
    if (id !== docID) return;
    savedText = value;
    versoPreview?.saved();
    el("save-file").disabled = !variation && source === savedText;
    explorer.setDirty(source !== savedText);
    message("Saved " + filename + ".");
  } catch (e) {
    message(e.message);
  }
}
const manualDocument = text => /^\s*#doc\s*\(\s*(?:Verso\.Genre\.)?Manual\s*\)/m.test(text);
let deferredManualCheck = false;
function scheduleCheck() {
  clearTimeout(liveTimerCheck);
  if (!allowLive || awaitingAssistantCheck) return;
  if (pane === "verso" && !el("side").hidden && manualDocument(source)) {
    deferredManualCheck = true;
    checkMessage = "";
    return;
  }
  deferredManualCheck = false;
  checkMessage = "Checking edits…";
  renderReceipt();
  liveTimerCheck = setTimeout(() => openCheck(false, true), 350);
}
let activeImport = null, stopping = null;
async function stopCurrentCheck() {
  const stoppedDoc=docID, stoppedRevision=revision;
  clearTimeout(liveTimerCheck); clearTimeout(liveTimer);
  dependencyJob?.abort(); activeImport=null; allowLive=false; syncJob=null;
  revision++; dropLive(); live=null; liveInfo=null; cursorGoal=null;
  checkMessage="Stopped"; renderReceipt(); renderGoals(); el("check").textContent="Check now";
  el("check").disabled=true;
  try {await api("editor/stop",{doc:stoppedDoc,revision:stoppedRevision});}
  catch(e){if(docID===stoppedDoc)message(e.message);}
  finally {if(docID===stoppedDoc)el("check").disabled=false;}
}
el("stop-check").onclick=()=>{stopping=stopCurrentCheck().finally(()=>{stopping=null;});};
function importSetupPanel(state, id, current) {
  const host=el("live-frame"),section=el("live-panel");
  allowLive=false; syncJob=null; live=null; checkingPreview=""; partialReport=null; cursorGoal=null; liveInfo=null;
  setupEvidence=state.detail; section.hidden=false; el("problems").hidden=true; el("stop-check").hidden=true;
  checkMessage="Project imports need setup"; renderGoals();renderReceipt();
  host.replaceChildren(element("p",state.detail));
  const labels={prepare:"Prepare imports",repair:"Repair dependency and prepare",build:"Build this file’s imports"};
  const output=element("details"),log=element("pre");output.append(element("summary","Setup output"),log);
  if(state.output){log.textContent=state.output;host.append(output);}
  const start=async action=>{
    if(!current())return;
    const ticket={id,revision};activeImport=ticket;
    const phase=element("strong","Preparing imports…");host.replaceChildren(phase,output);output.open=false;
    el("check").disabled=true; el("stop-check").hidden=false;
    try{
      let status=await api("imports/start",{doc:id,source,action});const startTime=Date.now();
      while(current()&&activeImport===ticket){
        const elapsed=Math.floor((Date.now()-startTime)/1000);phase.textContent=status.phase;
        log.textContent=(status.log||"").trim();
        const recent=log.textContent.split(/[\r\n]+/).filter(Boolean).at(-1)||"";
        const step=recent.match(/\[(\d+)\/(\d+)\]\s*(?:Built|Building|Replayed)\s+([^\s]+)/i);
        checkMessage=status.phase+(step?" · "+step[1]+"/"+step[2]+" · "+step[3]:"")+(elapsed>1?" · "+elapsed+" s":"");renderReceipt();
        if(status.done){activeImport=null;el("stop-check").hidden=true;el("check").disabled=false;syncJob=null;
          if(status.success){await openCheck(false,false);return;}
          if(status.outcome==="sourceNeeded"||status.outcome==="cacheFailed"){
            host.append(element("p",status.outcome==="sourceNeeded"?"The remaining imports belong to the project or another dependency. Building them from source can take a long time.":"A complete cache was unavailable. Retry the download, or choose a potentially long source build."));
            host.append(textButton(labels.build,()=>start("build")));
          }
          if(status.outcome!=="sourceNeeded"){output.open=!!log.textContent;host.append(textButton("Retry setup",()=>start(state.action||"prepare")));}
          return;
        }
        await new Promise(resolve=>setTimeout(resolve,450));if(!current()||activeImport!==ticket)return;
        status=await api("imports/progress",{doc:id,job:status.job});
      }
    }catch(e){if(current()){phase.textContent=e.message;host.append(textButton("Retry setup",()=>start(action)));}}
    finally{if(activeImport===ticket){activeImport=null;el("stop-check").hidden=true;el("check").disabled=false;}}
  };
  if(labels[state.action])host.append(textButton(labels[state.action],()=>start(state.action)));
}
async function openCheck(trust = false, quiet = false) {
  if (!docID || !editor || switching || stopping || activeImport || (quiet && awaitingAssistantCheck)) return;
  deferredManualCheck = false;
  if (!quiet) {reviewedDraft = editor.view.state.doc;uses?.close();}
  if (awaitingAssistantCheck) {
    awaitingAssistantCheck = false;
    beforeAssistantEdit = null;
    scheduleSave();
  }
  clearTimeout(liveTimerCheck);
  const seq = ++checkEpoch,
    epoch = revision,
    id = docID,
    host = el("live-frame"),
    section = el("live-panel");
  section.hidden=true;
  if(!quiet && (pane!=="inspect"||el("side").hidden))showPane("inspect");
  checkMessage = "Checking with local Lean…";
  renderReceipt();
  el("check").disabled = true; el("stop-check").hidden=false;
  const current = () =>
    seq === checkEpoch && epoch === revision && id === docID;
  try {
    if (trust === true && previewAfterTrust === id && manualDocument(source)) {
      const result = await api("verso/trust",{doc:id,source});
      if (!current()) return;
      if (result.ready) {
        previewAfterTrust = ""; allowLive = true; deferredManualCheck = true; checkMessage = "";
        showPane("verso"); versoPreview.trusted(); renderReceipt(); return;
      }
    }
    const state = await syncCurrent(trust === true);
    if (!current()) return;
    if(state.status==="imports"){importSetupPanel(state,id,current);return;}
    if (!state.preview) {
      setupEvidence = state.status==="addMathlib" ? "The editor detected a mathlib import in a project without a mathlib dependency. Use Enable mathlib for this project. "+state.detail : state.detail || state.status;
      chatDock?.refresh();
      allowLive = false;
      checkMessage = "";
      section.hidden = false;
      if(!quiet || state.status==="trust")showPane("inspect");
      host.replaceChildren();
      if (state.status === "trust") {
        host.append(
          element(
            "p",
            "Lean can run code from this file, its project and dependencies on your computer. Enable live checking if you trust them. MIЯA will show any required project setup.",
          ),
          textButton("Trust and enable Lean", () => openCheck(true)),
        );
      } else if(state.status==="addMathlib"){
        host.append(element("p","This file imports mathlib. Add the release matching "+state.detail+" to this project’s Lake configuration."),
          textButton("Enable mathlib for this project",async()=>{
            try{const status=await api("mathlib/enable",{doc:id});if(!current())return;
              syncJob=null;if(status.ready){await explorer.refresh(id);openCheck(true);}
              else await explorer.watchBuild(id);
            }catch(e){message(e.message);}
          }));
      } else if(state.status==="mathlib"){
        const phase=element("strong","Preparing mathlib…"),details=element("details"),log=element("pre","");
        details.append(element("summary","Setup output"),log);host.append(phase,details);
        const stop=textButton("Cancel setup",()=>api("mathlib/cancel",{doc:id}).catch(e=>message(e.message)));host.append(stop);
        let progress;
        do{
          progress=await api("mathlib/progress",{doc:id});
          if(!current())return;
          phase.textContent=progress.phase;log.textContent=(progress.log||"").trim();
          checkMessage=progress.phase;renderReceipt();
          if(!progress.done)await new Promise(resolve=>setTimeout(resolve,700));
        }while(!progress.done && current());
        if(!current())return;
        stop.remove();syncJob=null;
        if(progress.success){return openCheck(false,quiet);}
        else{
          host.append(textButton("Retry download",()=>openCheck(true)),
            textButton("Build imports from source",async()=>{await api("mathlib/build",{doc:id,source});openCheck(true);}));
          details.open=true;
        }
      } else if (state.status === "project") {
        host.append(
          element(
            "p",
            "The edited example uses mathlib " +
              proof.version +
              ". MIRA can download its pinned libraries and build the example on this computer.",
          ),
          textButton("Prepare example", async () => {
            try {
              await api("example/prepare", { doc: id, trust: true });
              host.replaceChildren(
                element(
                  "p",
                  "Preparing the example. Follow progress in Project.",
                ),
              );
              await explorer.watchBuild(id);
            } catch (e) {
              message(e.message);
            }
          }),
          textButton("Use existing mathlib project", async () => {
            try {
              const p = await api("project", { doc: id });
              if (!p.cancelled && current()) openCheck(true);
            } catch (e) {
              message(e.message);
            }
          }),
        );
      } else {
        checkMessage = state.detail || "Lean is unavailable.";
        host.append(element("p", checkMessage));
      }
      renderReceipt();
      return;
    }
    allowLive = true;
    if (previewAfterTrust === id) { previewAfterTrust = ""; showPane("verso"); }
    versoPreview?.trusted();
    el("check").textContent = "Check now";
    checkingPreview=state.preview;
    refreshLive();
    const stopProgress=watchProcessing(editor.view,state.preview,prefixLines(),current,phase=>{
      if(checkMessage!==phase){checkMessage=phase;renderReceipt();}
    },rows=>{if(current()&&!live){partialReport=rows;renderGoals();}});
    let r;
    try{r=await api("editor/diagnostics",{doc:state.preview});}finally{stopProgress();}

    if (!current()) return;
    if(r.status==="imports"){importSetupPanel(r,id,current);return;}
    if (!r.preview) {
      syncJob = null;
      checkMessage = r.detail || "Lean did not finish checking.";
      renderReceipt();
      if (!section.hidden) host.replaceChildren(element("p", checkMessage));
      return;
    }
    setupEvidence = "";
    live = r;
    leanActions.refresh();
    if(el("statement-details").open) research.checked();
    chatDock?.refresh();
    if (["accepted","incomplete"].includes(r.status) && (!quiet || (pane === "inspect" && !el("side").hidden && el("statement-details").open))) checkDependencies(r);
    checkMessage = "";
    liveInfo = null;
    showDiagnostics(editor.view, [...(r.diagnostics||[]),...(r.messages||[])], prefixLines());
    el("problems").hidden = !(r.total || r.messageTotal);
    el("problems").textContent = [r.total?"Problems ("+r.total+")":"",r.messageTotal?"Messages ("+r.messageTotal+")":""].filter(Boolean).join(" · ");
    renderReceipt();
    refreshLive();
    checkingPreview="";partialReport=null;section.hidden=true;renderGoals();
  } catch (e) {
    if (current()) {
      syncJob = null;
      checkMessage = e.message;
      renderReceipt();
      if (!section.hidden) host.replaceChildren(element("p", e.message));
    }
  } finally {
    if (current() && !activeImport) {el("check").disabled = false;el("stop-check").hidden=true;}
  }
}
let liveTimer;
function refreshLive() {
  clearTimeout(liveTimer);cursorRequest?.abort();
  const serial=++inspectEpoch;
  liveInfo=null;
  const preview=live?.preview||checkingPreview;
  if(!preview || !editor || pane!=="inspect" || el("side").hidden){goalPending=false;return;}
  const v=editor.view,sel=v.state.selection.main, ref=cardRef;
  const prefix=(worked||sampleContext)?proof.prefix.length:0, at=sel.head+prefix;
  const line=v.state.doc.lineAt(sel.head);
  const loc=filename+":"+(line.number+base()-1)+":"+(sel.head-line.from+1);
  const ctrl=cursorRequest=new AbortController();
  const current=()=>!ctrl.signal.aborted && serial===inspectEpoch && (live?.preview||checkingPreview)===preview;
  goalPending=true;
  liveTimer=setTimeout(()=>{
    api("editor/goal",{doc:preview,offset:at},ctrl.signal).then(g=>{
      if(!current())return;
      cursorGoal=g;goalLocation=loc;goalPending=false;renderGoals();
    }).catch(()=>{if(current()){goalPending=false;cursorGoal=null;renderGoals();}});
    if(ref?.side==="source" && el("symbol-details").open){
      const from=v.state.doc.line(first+1);
      api("symbol",{doc:preview,offset:prefix+from.from+ref.col},ctrl.signal).then(card=>{
        if(current()){liveInfo={ref,card:card?.mode==="live"?card:null};inspect(ref);}
      }).catch(()=>{});
    }
  },55);
}
function inspect(ref) {
  cardRef = ref;
  research?.paint();
  const body = el("card");
  body.replaceChildren();
  const card = sourceCard(ref);
  const onGoal = ref && ref.side !== "source";
  el("symbol-details").hidden=!ref;
  const snippet = picked.trim() || editor.view.state.doc.line(first + 1).text.trim();
  el("inspect-title").textContent = "Symbol · " + (card?.label || ref?.word || "Selection");
  const guide = !onGoal && tacticDescription(ref?.word || snippet);
  const summary = card?.plainLanguage && card.summary ? card.summary : guide || card?.summary;
  if (summary) {
    const p = element("p", null, "summary");
    rich(p, summary);
    body.append(p);
  }
  if (card) {
    const formal = element("details");
    formal.append(element("summary", "Declaration and types"));
    const destination = card.plainLanguage ? body : formal;
    meaning(destination, "Requires", card.requires, !card.plainLanguage);
    meaning(destination, "Gives", card.gives, !card.plainLanguage);
    meaning(body, "On this line", card.use);
    if (card.signature) formal.append(element("pre", card.signature, "math"));
    if (card.typeAtPoint && card.typeAtPoint !== card.signature) formal.append(element("pre", card.typeAtPoint, "math"));
    const docs = card.docs || card.summary;
    if (docs && docs !== summary) {
      const p = element("p");
      rich(p, docs);
      formal.append(p);
    }
    if (card.defined) formal.append(element("p", card.defined + " · line " + card.definedLine, "subtle"));
    if (formal.childElementCount > 1) body.append(formal);
  }
  renderGoals();
}
let outlineCache, dependencyJob;
function currentOutline(){
  if(!editor)return null;
  if(outlineCache?.source!==source || outlineCache.line!==first)
    outlineCache={source,line:first,value:outline(source,first)};
  return outlineCache.value;
}
function checkDependencies(snapshot){
  if (!snapshot || snapshot.dependencyPending || snapshot.dependencies || !["accepted","incomplete"].includes(snapshot.status)) return;
  snapshot.dependencyPending=true;
  dependencyJob?.abort();
  const controller=dependencyJob=new AbortController();
  api("editor/dependencies",{doc:snapshot.preview},controller.signal).then(rows=>{
    if(live!==snapshot)return;
    snapshot.dependencies=rows||[];snapshot.dependencyPending=false;
    renderReceipt();renderGoals();
  }).catch(()=>{if(live===snapshot && !controller.signal.aborted){snapshot.dependencyPending=false;snapshot.dependencyUnavailable=true;renderReceipt();}});
}
function context() {
  if(!editor)return null;
  const c=editorContextData(),key=activeKey,line=editor.view.state.doc.lineAt(editor.view.state.selection.main.head);
  const pos={line:line.number-1+prefixLines(),character:editor.view.state.selection.main.head-line.from};
  return {...c,revisit:async()=>{if(!el("atlas").hidden)el("atlas-close").click();for(const id of ["connections","proof-browser"])if(el(id).open)el(id).close();
   if(activeKey!==key&&!await switchDocument("tabs/open",{key}))throw Error("This editor file is unavailable.");gotoPosition(pos)}};
}
function editorContextData() {
  if(attachedExample?.doc===docID){
    const x=attachedExample;
    return {doc:docID,example:x,exact:true,scope:"selection",file:x.file,range:x.kind==="proof"?x.name:"Example · line "+x.line,anchor:x.id,
      first:x.first,last:x.last,passage:x.text,nearby:"Line "+x.line+": "+x.written,
      theorem:x.owner,version:x.origin,readings:x.file+" · lines "+x.first+"–"+x.last+"\n"+x.text,catalog:x.origin+" · "+x.file+":"+x.line+(x.kind==="proof"?" · "+x.name:" · use of "+x.name+" inside "+x.owner)};
  }
  const tree=explorer.info();
  const currentDiagnostics = (live?.diagnostics || []).filter(d=>d.severity===1||d.severity===2).slice(0,6)
    .map(d=>"Line "+(d.range.start.line+1)+" · "+d.message).join("\n");
  const diagnostic = currentDiagnostics || setupEvidence || (typeof receipt?.diagnostics === "string" ? receipt.diagnostics : "");
  const owner = currentOutline()?.enclosing;
  const focus = owner ? {theorem:owner.name, readings:filename + " · " + owner.name + " · lines " + (owner.from+base()) + "–" + (owner.to+base()-1) + "\n" +
    source.split("\n").slice(owner.from,owner.to).join("\n").slice(0,28000)} : {};
  if (editor.view.state.selection.main.empty) {
    const scope=tree?.active ? "project" : "file";
    return {...focus, before:liveInfo?.evidence?.start, after:liveInfo?.evidence?.end, doc:docID, diagnostic, exact:false, cursorLine:first+base()-1, scope, file:filename, range:scope==="project" ? "Project · "+tree.name : "File · "+filename, anchor:docID+":"+scope, source, passage:"", summary:currentOutline()?.summary};
  }
  const doc = editor.view.state.doc,
    statement = published(),
    card = sourceCard(cardRef);
  let passage =
    picked || doc.sliceString(doc.line(first + 1).from, doc.line(last + 1).to);
  if (cardRef?.side && cardRef.side !== "source" && card)
    passage = cardRef.word + " in the " + cardRef.side + " goal\n" + passage;
  const cards = statement
    ? [
        ...new Set(
          states.lines
            .slice(first, last + 1)
            .flatMap((l) => Object.values(l.source)),
        ),
      ]
        .map((i) => states.cards[i])
        .filter(Boolean)
        .sort((a, b) => b.label.length - a.label.length)
    : [];
  const selection = editor.view.state.selection.main;
  const startLine = doc.line(first + 1);
  const prefix = (worked || sampleContext) ? proof.prefix.length : 0;
  return {
    doc: docID,
    evidenceRange: live?.preview ? {
      doc: live.preview,
      start: prefix + (selection.empty ? startLine.from + startLine.text.search(/\S|$/) : selection.from),
      end: prefix + (selection.empty ? doc.line(last + 1).to : selection.to),
    } : null,
    exact: true, scope:"selection", source,
    file: filename,
    range: label(),
    anchor: filename + ":" + first + ":" + last + ":" + passage,
    first: base() + first,
    last: base() + last,
    passage,
    nearby: doc
      .sliceString(
        doc.line(Math.max(1, first)).from,
        doc.line(Math.min(doc.lines, last + 2)).to,
      )
      .slice(0, 4000),
    published: statement,
    starter: starter && source === starterSource,
    card,
    cards,
    before: liveInfo?.evidence?.start || (statement ? states.lines[first].before : null),
    after: liveInfo?.evidence?.end || (statement ? states.lines[last].after : null),
    ...focus, theorem: worked ? proof.title : focus.theorem,
    version:
      worked || starter
        ? proof.version
        : explorer.info()?.toolchain?.replace(/^.*:/, "") || "",
    accepted: live?.status === "accepted" || receipt?.accepted === true,
    diagnostic,
  };
}
async function withEvidence(c, signal, question="", history=[], engine="") {
  if(c.page)return c.collect?c.collect(question,signal):c;
  if(c.example)return c;
  if(question && engine) {
    const previous=history.filter(m=>m.role==="user").at(-1)?.text || "";
    const online=/\b(?:online|internet|web|github|on the net|papers ?with ?lean|reservoir|lean community projects)\b/i.test(question)
      && /\b(?:find|search|browse|look|lookup|check|get|locate|available|see|pull|download|read|open|follow|fetch|import)\b/i.test(question)
      && !/\b(?:no|without|offline|don't|never)\s+(?:use |go |search )?(?:online|internet|web|github|search)\b/i.test(question);
    const selected=browserQuery?.doc===c.doc && question.includes(browserQuery.name)?browserQuery.name:"";
    try {
      const catalog=await api("catalog/evidence",{doc:c.doc,query:question.slice(0,3000),previous:previous.slice(0,2500),name:selected,online},signal);
    c={...c,catalog:catalog.text,catalogMatches:catalog.matches,catalogPackages:catalog.packages,catalogRecords:catalog.directories,onlineSources:catalog.online,online};
    } catch(error) {
      if(signal.aborted)throw error;
      c={...c,catalog:"Catalog lookup unavailable: "+error.message,online};
    }
  }
  if (question && engine) {
    const refs=await research.evidence(c,question);
    if(refs.length){
      const evidence=refs.map(r=>"[["+r.id+"]] "+r.theorem+" · "+r.role+" "+(r.name||"")+(r.implicit?" (implicit)":"")+" = "+r.expr).join("\n");
      c={...c,statementRefs:refs,catalog:"Checked theorem statement from local Lean\n"+evidence+"\n\n"+(c.catalog||"")};
    }
  }
  c = {...c, workspace:await api("chat/context",{doc:c.doc,source:c.source,question},signal)};
  if (!c.exact) return c;
  if (!c.evidenceRange || (c.before && c.after)) return c;
  try {
    const reading = await api("read", c.evidenceRange, signal);
    if (reading.evidence?.mode === "live")
      return { ...c, before:reading.evidence.start, after:reading.evidence.end };
  } catch (error) {
    if (signal.aborted) throw error;
  }
  return c;
}
function selectionChanged() {
  interactiveInfoview?.refresh();
  const { doc, selection } = editor.view.state,
    s = selection.main;
  const from = doc.lineAt(s.from),
    end = doc.lineAt(s.to);
  first = from.number - 1;
  last =
    !s.empty && s.to === end.from
      ? Math.max(first, end.number - 2)
      : end.number - 1;
  el("ask").lastChild.textContent = s.empty ? (explorer.info()?.active ? "Ask about project" : "Ask about file") : "Ask about selection";
  leanActions.refresh();
  picked = s.empty ? "" : doc.sliceString(s.from, s.to);
  let t = tokenAt(from.text, s.from - from.from);
  if (!s.empty && (first !== last || !t || s.to > from.from + t.col + t.word.length)) t = null;
  cardRef = t ? { ...t, line: first, side: "source" } : null;
  const imp = selectedImport(s.head);
  el("follow").hidden = !imp && !(allowLive && !awaitingAssistantCheck && t);
  el("follow").textContent = imp ? "Open import" : "Go to definition";
  refreshLive();
  el("selection-label").textContent = label();
  if (pane === "inspect" && !el("side").hidden) inspect(cardRef);
  chatDock?.refresh();
}
function captureTarget(c, action, question = "") {
  if (c.example || !editor || (activeVirtual && !variation) || c.doc !== docID || switching) return null;
  return {id:docID, version:revision, ...editorTarget(editor.view.state, action, base(), question)};
}
function applyChatEdit(target, edits) {
  if (!editor || (activeVirtual && !variation) || switching || target.id !== docID || target.version !== revision)
    throw Error("The draft changed while the assistant was replying. Ask again using the current draft.");
  const scope = editor.view.state.doc.sliceString(target.from,target.to);
  if (scope !== target.text) throw Error("Select the passage again to edit the current version.");
  const changes = editPlan(scope, edits).map(c => ({
    from:target.from + c.from, to:target.from + c.to, insert:c.insert
  }));
  if (changes.length) {
    hasAssistantHistory = true;
    if (!awaitingAssistantCheck) beforeAssistantEdit = editor.view.state.doc;
    awaitingAssistantCheck = true;
    el("check").textContent = "Check in Lean";
    clearTimeout(liveTimerCheck);
  }
  editor.applyEdits(changes);
  return changes.length > 0;
}
function renderDiff() {
  const host = el("diff"),
    hunks = editor.hunks();
  host.replaceChildren();
  el("compare-base").textContent = worked
    ? "Compared with the mathlib source"
    : "Compared with your opened file";
  if (!hunks.length) {
    host.append(
      element("p", "The editor matches the original source.", "empty"),
    );
    return;
  }
  const removed = hunks.reduce((n, h) => n + h.removed.length, 0),
    added = hunks.reduce((n, h) => n + h.added.length, 0);
  host.append(
    element("p", added + " added · " + removed + " removed", "subtle"),
  );
  for (const h of hunks) {
    const section = element("section"),
      head = element("div", null, "diff-head");
    head.append(
      element(
        "strong",
        rangeLabel(
          base() + h.newAt,
          base() + h.newAt + Math.max(1, h.added.length) - 1,
        ),
      ),
      textButton("Revert change", () => editor.replace(restoreHunk(source, h))),
    );
    section.append(head);
    for (const [kind, rows, start, sign, side] of [
      ["removed", h.removed, h.oldAt, "−", "Original"],
      ["added", h.added, h.newAt, "+", "Edited"],
    ]) {
      rows.forEach((v, i) => {
        const row = element("div", null, "diff-line " + kind),
          num = element("span", sign + " " + (base() + start + i));
        num.setAttribute("aria-label", side + " line " + (base() + start + i));
        row.append(num, element("code", v || " "));
        section.append(row);
      });
    }
    host.append(section);
  }
  const restore = textButton("Restore entire original", () =>
    editor.replace(original),
  );
  restore.id = "restore";
  host.append(restore);
}
function showPane(which, jump = false) {
  if (which === "chat") { chatDock?.show(); return; }
  if (!editor && !(which === "verso" && versoPreview?.browsing())) return;
  pane = which;chatDock?.refresh();
  queueMicrotask(()=>interactiveInfoview?.refresh());
  if (activeKey) filePanes.set(activeKey,which);
  el("workspace").classList.toggle("verso-visible", which === "verso");
  if (which !== "verso") versoPreview?.hide();
  el("state-origin").hidden = which !== "inspect";
  el("side").hidden = false;
  el("workspace").classList.remove("side-closed");
  for (const name of proofTabs) {
    const selected = name === which;
    el(name + "-pane").hidden = !selected;
    const tab = el("tab-" + name);
    tab.setAttribute("aria-selected", String(selected));
    tab.tabIndex = selected ? 0 : -1;
  }
  if (which === "verso") {
    chatDock?.usePreview();versoPreview?.open();
    if (!live && allowLive && manualDocument(source)) {clearTimeout(liveTimerCheck); deferredManualCheck=true;}
  } else if (deferredManualCheck) scheduleCheck();
  if (which === "changes") renderDiff();
  if (which === "inspect") {inspect(cardRef);refreshLive();if(el("statement-details").open){research?.checked();checkDependencies(live);}}
  if (jump) {
    if (matchMedia("(max-width:650px)").matches)
      el("side").scrollIntoView({ block: "start" });
    el("tab-" + which).focus({ preventScroll: true });
  }
}
function closeSide() {
  chatDock?.refresh();
  el("workspace").classList.remove("verso-visible");
  versoPreview?.hide();
  el("side").hidden = true;
  el("workspace").classList.add("side-closed");
  if (deferredManualCheck && editor) scheduleCheck();
  editor?.view.focus();
}
function changed(update) {
  if (!editor) return;
  if (update.docChanged) {
    if(activeImport){api("editor/stop",{doc:docID,revision}).catch(e=>message(e.message));activeImport=null;allowLive=false;}
   
    setupEvidence = "";
    const wasManual = manualDocument(source);
    source = update.state.doc.toString();
    // Undo and Redo can reintroduce an earlier assistant change, including after relaunch.
    const historyMove = update.transactions.some(tr => tr.isUserEvent("undo") || tr.isUserEvent("redo"));
    if (hasAssistantHistory && historyMove) {
      const seen = source === original || reviewedDraft?.eq(update.state.doc) || beforeAssistantEdit?.eq(update.state.doc);
      awaitingAssistantCheck = !seen;
      if (awaitingAssistantCheck) el("check").textContent = "Check in Lean";
    }
    if (!wasManual && manualDocument(source) && !awaitingAssistantCheck) {
      queueMicrotask(() => { if (editor?.view === update.view && manualDocument(source) && !awaitingAssistantCheck) showPane("verso"); });
    }
    revision++;versoPreview?.edited();dependencyJob?.abort();research?.edited();uses?.close();
    receipt = null;
    live = null;
    liveInfo = null;
    clearTimeout(liveTimerCheck);
    syncJob = null;
    cursorGoal = null;
    checkMessage = "";
    dropLive();
    el("problems").hidden = true;
    el("save-file").disabled = !variation && source === savedText;
    explorer.setDirty(source !== savedText);
    queueMicrotask(() => {
      if (editor?.view === update.view)
        showDiagnostics(update.view, [], prefixLines());
    });
    scheduleCheck();
    renderReceipt();
    scheduleSave();
    el("change-count").textContent = String(editor.hunks().length);
    if (pane === "changes" && !el("side").hidden) renderDiff();
    clearTimeout(receiptTimer);
    receiptTimer = setTimeout(() => identifyFile().catch(() => {}), 135);
  }
  el("undo").disabled = !editor.canUndo();
  el("redo").disabled = !editor.canRedo();
  selectionChanged();
}
function initialOffset(text) {
  if (starter && text === starterSource) return Math.max(0, text.indexOf("rfl"));
  if (worked) return Math.max(0, text.indexOf("discrim_le_zero", text.indexOf("refine ")));
  return 0;
}
let notebookProject="", editionOfFile="", fileInEdition="", maps, noteRead=0;
function anchorLine(lines, anchor) {
  if(!anchor.quote || lines[anchor.line-1]?.trim()===anchor.quote.trim())return anchor.line<=lines.length?anchor.line:0;
  const matches=[];
  for(let i=0;i<lines.length;i++)if(lines[i].trim()===anchor.quote.trim())matches.push(i+1);
  return matches.length===1?matches[0]:0;
}
function syncNoteMarks(edition, entries) {
  if(!edition||edition!==editionOfFile||!editor)return;
  ++noteRead;
  const lines=source.split(/\r?\n/), marks=[];
  for(const row of entries)for(const anchor of row.lemmas||[]){
    if(anchor.path!==fileInEdition)continue;
    const line=anchorLine(lines,anchor);
    if(line)marks.push({line,id:row.id,label:"Note · "+(row.text.trim().split("\n")[0]||row.title).slice(0,90),
      open:()=>notebook.capture(undefined,{edition,id:row.id})});
  }
  editor.setNotes(marks);
}
async function openDocument(d, forceProject = false, position = null) {
  if (!d || d.cancelled) return;activeImport=null;previewAfterTrust="";deferredManualCheck=false;
  if (editor) {
    editor.view.destroy();
    editor = null;
  }
  clearTimeout(receiptTimer);
  clearTimeout(liveTimerCheck);
  syncJob = null;
  allowLive = false;
  checkMessage = "";
  cursorGoal = null;
  revision++;
  receipt = null;
  live = null;
  liveInfo = null;
  dropLive();
  dependencyJob?.abort();
  research?.reset();
  uses?.close();el("symbol-details").open=false;
  activeKey=d.tabKey || d.id; variation=!!d.variation; sampleContext=!!d.sampleContext;
  worked = d.sample;
  starter = !!d.starter;
  starterSource = d.starterSource || "";
  setupEvidence = "";
  browserQuery=null;attachedExample=null;el("detach-example").hidden=true;
  filename = d.name;
  original = d.original ?? d.source;
  savedText = d.source;
  activeVirtual = !!d.virtual;
  el("save-file").hidden = d.sample || (activeVirtual && !variation);
  el("save-file").querySelector("span").textContent = variation ? "Save as…" : "Save";
  el("save-file").title = variation ? "Save this variation as a new Lean file" : "Save file (Ctrl or Command + S)";
  el("problems").hidden = true;
  el("check").textContent = "Check in Lean";
  docID = d.id;
  editionOfFile=d.grhEdition||"";fileInEdition=d.grhFile||"";
  const noteTicket=++noteRead;
  el("project-terminal").disabled=false;
  dirty = false;
  lastSnapshot = null;
  let saved = null,
    problem = "";
  try {
    saved = await api("draft/load", { doc: docID });
  } catch (e) {
    problem = e.message;
  }
  awaitingAssistantCheck = !!saved?.awaitingAssistantCheck;
  hasAssistantHistory = !!saved?.hasAssistantHistory || awaitingAssistantCheck;
  beforeAssistantEdit = null;
  reviewedDraft = null;
  source = typeof saved?.source === "string" ? saved.source : d.source;
  notebookProject=d.chatProject||"";
  versoPreview?.reset(notebookProject);
  document.getElementById("pinned-lean-doc")?.remove();
  chat.setFile(d.chatProject ? "project:"+d.chatProject : d.tabKey || d.id, d.chatProject?.split(/[\\/]/).filter(Boolean).at(-1) || d.name);
  el("editor").hidden = false;
  el("empty-editor").hidden = true;el("bookmark-file").disabled=!!d.virtual||!!d.sample;
  el("selection-label").parentElement.hidden = false;
  for (const key of ["ask","inspect","changes","check"]) el(key).disabled = false;
  el("editor").replaceChildren();
  editor = createProofEditor({
    parent: el("editor"),
    original,
    draft: source,
    saved: saved?.editor,
    firstLine: base(),
    initialPosition: initialOffset(source),
    onUpdate: changed,
    tools: {
      enabled: () => allowLive && !awaitingAssistantCheck,
      suggestions:()=>el("suggestions").checked,
      catalog:async prefix=>worked ? [] : api("catalog/complete",{query:prefix}),
      prefixLines, rich,
      query: queryLanguage,
      quickFixes:()=>leanActions.open(),
      uses:()=>uses?.project(),
      follow: followDefinition,
      save: saveFile,
    },
  });
  terminalDock?.documentChanged();
  el("original-source").hidden = !worked && !starter;
  el("original-source").textContent = starter
    ? "Lean source"
    : "Mathlib source";
  el("original-source").href = starter
    ? "https://github.com/leanprover/lean4/blob/v" +
      proof.version +
      "/src/Init/Data/Nat/Basic.lean#L131-L133"
    : "https://github.com/leanprover-community/mathlib4/blob/" +
      proof.commit +
      "/" +
      proof.path;
  el("undo").disabled = !editor.canUndo();
  el("redo").disabled = !editor.canRedo();
  el("change-count").textContent = String(editor.hunks().length);
  el("message").textContent = problem;
  el("project-version").hidden = !worked;
  el("save-file").disabled = !variation && source === savedText;
  await explorer.refresh(docID, forceProject, {...d, dirty:source !== savedText});
  const folder = explorer.info();
  await notebook?.rebind();
  await blueprint?.rebind();
  research?.opened(folder?.key || "");
  allowLive = !!folder?.trusted;
  if (folder?.active) {
    el("project-version").hidden = !folder.toolchain;
    el("project-version").textContent =
      folder.toolchain?.replace(/^.*:/, "") || "";
  } else if (worked) {
    el("project-version").textContent = "Lean " + proof.version;
  }
  selectionChanged();
  const preferredPane = versoPreview?.pinned() ? "verso" : filePanes.get(activeKey) || (manualDocument(source) ? "verso" : null);
  if (worked || preferredPane || !el("side").hidden) showPane(worked ? "inspect" : preferredPane || pane);
  if (position) gotoPosition(position);
  if (allowLive && !awaitingAssistantCheck) {
    el("check").textContent = "Check now";
    scheduleCheck();
  }
  renderReceipt();
  identifyFile().catch(() => {});
  document.title = filename + " · MIЯA";
  el("proof-file").textContent = filename;
  el("proof-file").title = filename;
  maps?.editorChanged();
  if(editionOfFile)api("notebook",{doc:docID,edition:editionOfFile,action:"read"}).then(out=>{
    if(noteTicket===noteRead)syncNoteMarks(editionOfFile,out.entries||[]);
  }).catch(e=>{if(noteTicket===noteRead)message(e.message);});
}
async function switchDocument(action, data = {}, position = null) {
  if (switching || !docID) return false;
  switching = true;
  const old = docID;
  notebook?.lock(true);
  editor?.view.contentDOM.setAttribute("contenteditable", "false");
  try {
    if(notebook && !await notebook.flush())return false;
    await blueprint?.beforeSwitch();
    await saveNow();
    if (dirty) return false;
    const next = await api(action, { ...data, doc: old });
    if (!next || next.cancelled) return false;
    await openDocument(next, ["folder/choose","new/project","library/starter","catalog/project","catalog/open-source","grh/editor"].includes(action), position);
    return true;
  } catch (e) {
    message(e.message);
    if (action === "new/project") el("create-note").textContent = e.message;
    if (action === "catalog/project" || action === "catalog/open-source" || action === "grh/editor") throw e;
    return false;
  } finally {
    notebook?.lock(false);
    switching = false;
    if (editor) editor.view.contentDOM.setAttribute("contenteditable", "true");
  }
}
async function suspendDocument() {
  if (switching || !editor) return false;
  switching = true;
  editor.view.contentDOM.setAttribute("contenteditable", "false");
  try {
    if(notebook && !await notebook.flush())return false;
    await blueprint?.beforeSwitch();
    await saveNow();
    if (dirty) return false;
    if(blueprint && !el("blueprint-panel").hidden)await blueprint.close();
    await api("editor/idle", {doc:docID});activeImport=null;
    const kept = source !== savedText;
    clearTimeout(liveTimerCheck); clearTimeout(liveTimer); clearTimeout(receiptTimer);
    revision++; inspectEpoch++; dropLive();
    syncJob = null; live = null; liveInfo = null; receipt = null; allowLive = false;
    leanActions.close();editor.view.destroy(); editor = null;
      versoPreview?.reset();
    chat.setFile("");
    el("project-terminal").disabled=true;
    chatDock?.refresh();
    el("editor").hidden = true;
    el("empty-editor").hidden = false;
    el("selection-label").parentElement.hidden = true;
    el("save-file").hidden = true;
    for (const key of ["undo","redo","ask","inspect","changes","check"]) el(key).disabled = true;
    el("proof-file").textContent = "Editor"; el("proof-file").title = "";
    el("change-count").textContent = "0";
    el("problems").hidden = true; el("original-source").hidden = true;
    el("bookmark-file").disabled=true;
    el("check-status").textContent = "No file open"; el("check-status").parentElement.className = "check-copy draft";
    document.title = "MIЯA · Lean workspace";
    closeSide();
    message(kept ? "Tab closed. Draft kept." : "");
    return true;
  } catch(e) { message(e.message); return false; }
  finally {
    switching = false;
    if (editor) editor.view.contentDOM.setAttribute("contenteditable", "true");
  }
}
async function init() {
  const controls = ["open-file", "ask", "inspect", "changes", "check"].map(el);
  controls.forEach((b) => (b.disabled = true));
  const read = async (name) => {
    const r = await fetch(name, { cache: "no-cache" });
    if (!r.ok) throw Error(name);
    return r.json();
  };
  [proof, states, receipts] = await Promise.all(
    ["proof.json", "states.json", "checks.json"].map(read),
  );
  const appearance = await mountAppearance(el, () => chat?.open(), message);
  mountShortcuts(el, appearance, () => editor && explorer.closeActive());
  research = mountResearch({el,make:element,notify:message,
    current:()=>({view:editor?.view,key:activeKey,id:docID,source,preview:live?.preview,status:live?.status,prefix:prefixLines()}),
    openTab:key=>switchDocument("tabs/open",{key}),
    openPath:(path,pos)=>{
      if(!variation && explorer.info()?.path===path){gotoPosition(pos);return true;}
      return explorer.open(path,pos);
    },
    newVariation:value=>switchDocument("variation",{source:value})});
  async function openChatTarget(name, original) {
    const currentPath = explorer.info()?.path || filename;
    if (name === currentPath) return;
    const contextFiles = await api("chat/context",{doc:original.doc,source,question:name});
    if (docID !== original.doc) throw Error("The active file changed. Send the edit again.");
    const path = resolveProjectPath(name, contextFiles.manifest);
    if (path === currentPath) return;
    if (!await explorer.open(path)) throw Error("Could not open " + path + " for editing.");
    showPane("chat");
  }
  chat = mountChat({ pageContext:()=>chatDock?.context(),writingTargets:()=>[...(notebook?.targets()||[]),...(blueprint?.targets()||[])],proofAnchor:()=>!el("atlas").hidden?maps?.activeAnchor():null,openWritingNotebook:()=>notebook.capture(undefined,!el("atlas").hidden&&maps.edition()?{edition:maps.edition(),dock:true}:{}),openChatTarget, openStatement:r=>research.followRef(r), el, make:element, getTarget:captureTarget, applyEdit:applyChatEdit, withEvidence, openCatalog:(name,family)=>proofBrowser?.openSearch(name,family) });
  if (matchMedia("(max-width:690px)").matches) {
    el("side").hidden = true;
    el("workspace").classList.add("side-closed");
  }
  el("original-source").href =
    "https://github.com/leanprover-community/mathlib4/blob/" +
    proof.commit +
    "/" +
    proof.path +
    "#L" +
    proof.firstLine +
    "-L" +
    (proof.firstLine + states.lines.length - 1);
  el("project-version").textContent = "Lean " + proof.version;
  explorer = projectExplorer({
    el,
    appearance,
    switchFile: switchDocument,
    suspend:suspendDocument,
    tabClosed:()=>terminalDock?.documentChanged(),
    notify: message,
    onReady: () => {
      syncJob = null;
      if (editor) openCheck(true, true);
    },
  });
  terminalDock=mountTerminal({el,current:()=>editor ? docID : ""});
  interactiveInfoview=mountInteractiveInfoview({el,api,check:()=>openCheck(),gotoPosition,
    editorState:()=>({editor,editable:!!editor && (!activeVirtual||variation) && !switching}),
    current:()=>{const v=editor?.view.state;if(!v)return {};
      const point=n=>{const ln=v.doc.lineAt(n);return {line:ln.number-1+prefixLines(),character:n-ln.from};};
      return {preview:live?.preview||checkingPreview,visible:pane==="inspect" && !el("side").hidden,
        prefix:prefixLines(),range:{start:point(v.selection.main.from),end:point(v.selection.main.to)}};}});
  uses=mountUses({el,make:element,showInfo:()=>showPane("inspect"),check:()=>openCheck(),
    current:()=>({doc:docID,source,preview:live?.preview,offset:(editor?.view.state.selection.main.head||0)+((worked||sampleContext)?proof.prefix.length:0)}),
    openLibraryFile:(id,r)=>switchDocument("uses/open",{id,source},r.start),
    openFile:async(path,r)=>{
      const previous=research.snapshot();
      if(explorer.info()?.path!==path && explorer.info()?.active){if(!await explorer.open(path,r.start))return false;}
      const view=editor.view,doc=view.state.doc;
      const from=offsetAt(doc,r.start,prefixLines()),to=offsetAt(doc,r.end,prefixLines());
      if(from!=null&&to!=null){view.dispatch({selection:{anchor:from,head:to},scrollIntoView:true});view.focus();research.remember(previous);}
      return true;
    },
    ask:async x=>{
      if(!editor && !await switchDocument("uses/open",{id:x.id,source},x.range.start))throw Error("Could not open the theorem source.");
      x={...x,doc:docID}; el("proof-browser").close();
      attachedExample=x;el("detach-example").textContent="Remove example ×";el("detach-example").hidden=false;showPane("chat",true);
      el("question").value="How does "+x.owner+" use "+x.name+" on line "+x.line+"?";el("question").dispatchEvent(new Event("input"));el("question").focus();
    }});
  el("detach-example").onclick=()=>{attachedExample=null;el("detach-example").hidden=true;chat.attach(context());};
  el("statement-details").addEventListener("toggle",()=>{if(el("statement-details").open && pane==="inspect" && !el("side").hidden)checkDependencies(live);});
  bookmarks=mountBookmarks({el,make:element,getDoc:()=>docID,openRecord:b=>proofBrowser.openRecord(b),
    openFile:async b=>{const ok=await switchDocument("bookmarks",{action:"open",key:b.key},{line:b.line-1,character:0});if(ok)el("proof-browser").close();return ok;},
    location:()=>editor?{title:filename+" · line "+(editor.view.state.doc.lineAt(editor.view.state.selection.main.head).number),line:editor.view.state.doc.lineAt(editor.view.state.selection.main.head).number}:null});
  function openPublication(request) {
    versoPreview.publication({...request,restore:()=>{closeSide();request.restore?.();}});
    showPane("verso",true);
  }
  mountBooks({el,make:element,openPublication});
  maps=connectionMap({el,openPublication,bookmark:(item,kind)=>bookmarks.save(item,kind),current:()=>({bundledRevision:proof.commit,doc:docID,edition:editionOfFile,editionFile:fileInEdition,source,preview:live?.preview,line:editor?editor.view.state.doc.lineAt(editor.view.state.selection.main.head).number+base()-1:1}),
    explorerBridge:{
      async editor(info){
        if(!await switchDocument("grh/editor",{edition:info.edition,file:info.anchor.path}))return false;
        const line=anchorLine(source.split(/\r?\n/),{...info.anchor,quote:info.written});
        if(line)gotoPosition({line:line-1,character:0});
        else message("Your working copy differs at this location. The pinned source is available in Connections.");
        return true;
      },
      notebook:info=>notebook.capture(undefined,{edition:info.edition,id:info.id,anchor:info.anchor,attach:info.attach,dock:info.dock}),
      exitNotebook:()=>notebook.exit()
    },
    openLocal:async(path,line)=>{const pos={line:line-1,character:0};if(explorer.info()?.path===path||!explorer.info()?.active && filename===path){gotoPosition(pos);return true;}return explorer.open(path,pos);},
    openCatalog:async(q,n)=>{
      if(!q.repository)return false;
      if(q.repository.endsWith("/leanprover-community/mathlib4") && q.revision===proof.commit && n.Name){
        const ok=await switchDocument("catalog/read",{name:n.Name},{line:n.Line-1,character:0});if(ok)el("proof-browser").close();return ok;}
      const ok=await switchDocument("connections",{repository:q.repository,revision:q.revision,file:n.Path,name:n.Name,action:"open-project"},{line:n.Line-1,character:0});if(ok)el("proof-browser").close();return ok;
    },openProject:(q,n)=>switchDocument("connections",{action:"open-project",repository:q.repository,revision:q.revision,name:n?.Name||q.name,file:n?.Path||q.file})});
  proofBrowser=mountProofBrowser({el,openPublication,showChat:()=>chatDock.show(),connections:q=>maps.open(q),capture:seed=>notebook.capture(seed),examples:(name,target,back)=>uses.examples(name,target,back),leaveExamples:()=>uses.leaveCatalog(),bookmark:(item,kind)=>bookmarks.save(item,kind),getDoc:()=>docID,projectInfo:()=>explorer.info(),
    openSource:key=>switchDocument("catalog/open-source",{key}),
    openProject:p=>switchDocument("catalog/project",{owner:p.owner,name:p.name,revision:p.revision}),
    addPackage:p=>explorer.addPackage(p),
    insertTheorem:hit=>{
      if (!editor || worked) throw Error("Open a complete Lean file to insert this theorem.");
      const {from,to}=editor.view.state.selection.main;
      editor.applyEdits(theoremInsertion(source,from,to,hit));
      editor.view.focus();
    }
  });
  chatDock=mountChatDock({el,chat,blueprintContext:()=>blueprint?.chatContext(),editorContext:()=>editor?context():null,readerContext:()=>maps.readerContext(),libraryContext:()=>proofBrowser.chatContext(),graphContext:()=>maps.graphContext(),publicationContext:()=>versoPreview?.chatContext()});
  const openNotebookPath=async(path,pos,pin)=>{
    if(pin)versoPreview.pinOutline();
    if(explorer.info()?.path===path && pos){gotoPosition(pos);return true;}
    return explorer.open(path,pos);
  };
  notebook=mountNotebook({el,beforeOpen:()=>blueprint?.close(),current:()=>({doc:docID,source,edition:editionOfFile,projectKey:explorer.info()?.key||notebookProject,projectName:explorer.info()?.name}),chooseProject:()=>switchDocument("folder/choose"),openPath:openNotebookPath,notify:message,
    notesChanged:syncNoteMarks,visitEdition:place=>maps.visitAnchor(place),
    readerScope:()=>!el("atlas").hidden&&maps.edition()?{edition:maps.edition(),dock:true}:{},
    writeChat:key=>{chat.selectDestination(key);chatDock.show();},addBlueprint:info=>blueprint.fromNote(info),
    openVerso:async path=>{if(await explorer.open(path))showPane("verso",true);},
    compose:notes=>{
      const q=el("question"),next=[q.value.trimEnd(),notes].filter(Boolean).join("\n\n");
      if(next.length>q.maxLength)return false;
      showPane("chat",true);q.value=next;q.dispatchEvent(new Event("input"));return true;
    }});
  blueprint=mountBlueprint({el,current:()=>({doc:docID,key:explorer.info()?.key||notebookProject||docID,edition:!el("atlas").hidden?maps.edition():editionOfFile}),
    writeChat:key=>{chat.selectDestination(key);chatDock.show();},openSource:async place=>{
      if(place.edition){await maps.visitAnchor(place);return;}
      if(!el("atlas").hidden)el("atlas-close").click();
      await openNotebookPath(place.path,{line:place.line-1,character:0});
    }});
  const renameDialog=el("rename-source"), renameName=el("rename-name");
  let renamePath="";
  el("rename-cancel").onclick=()=>renameDialog.close();
  renameDialog.querySelector("form").onsubmit=async e=>{
    e.preventDefault();const name=renameName.value.trim(),path=renamePath;
    if(name===path.split("/").pop()){renameDialog.close();return;}
    renameDialog.close();
    if(await switchDocument("folder/file-tools",{action:"rename",path,name}))explorer.forgetPath(path);
  };
  mountContextMenu({el,connections:line=>maps.open({line:line+base()-1}),current:()=>({editor,doc:docID}),capture:(text,line)=>notebook.appendSelection(text,explorer.info()?.path||filename,line+base()-1),definition:followDefinition,references:()=>el("project-uses").click(),notify:message,
    rename:path=>{renamePath=path;renameName.value=path.split("/").pop();renameDialog.showModal();renameName.focus();renameName.setSelectionRange(0,renameName.value.lastIndexOf("."));}});
  versoPreview = mountVerso(el, () => ({doc:docID, project:notebookProject, source, dirty:source!==savedText, trusted:allowLive, manual:manualDocument(source), awaiting:awaitingAssistantCheck}));
  await openDocument(await api("document"));
  el("verso-enable").onclick = () => {previewAfterTrust = docID; openCheck();};
  const welcome = el("starter-welcome");
  welcome.hidden = !appearance.showStarter() || filename === "LibraryImports.lean";
  if (filename === "LibraryImports.lean") appearance.acknowledgeStarter();
  const dismiss = () => { welcome.hidden = true; appearance.acknowledgeStarter(); };
  el("dismiss-starter").onclick = dismiss;
  el("menu-starter").onclick = el("open-starter").onclick = async () => {
    if (await switchDocument("library/starter")) {
      dismiss();
      message("LibraryImports.lean is ready. Choose Check in Lean to prepare its imports.");
    }
  };
  controls.forEach((b) => (b.disabled = false));
}
el("undo").onclick = () => {
  editor.undo();
  editor.view.focus();
};
el("redo").onclick = () => {
  editor.redo();
  editor.view.focus();
};
for (const name of proofTabs) {
  const t = el("tab-" + name);
  t.onclick = () => showPane(name, true);
  t.onkeydown = (e) => {
    let i = proofTabs.indexOf(name);
    if (e.key === "ArrowRight") i = (i + 1) % proofTabs.length;
    else if (e.key === "ArrowLeft") i = (i + proofTabs.length - 1) % proofTabs.length;
    else if (e.key === "Home") i = 0;
    else if (e.key === "End") i = proofTabs.length - 1;
    else return;
    e.preventDefault();
    showPane(proofTabs[i]);
    el("tab-" + proofTabs[i]).focus();
  };
}
el("symbol-details").ontoggle=()=>{if(el("symbol-details").open && cardRef?.side==="source")refreshLive();};
el("ask").onclick = () => {chatDock?.useEditor();attachedExample=null;el("detach-example").hidden=true;showPane("chat",true);};
el("explain-step").onclick = () => {
  chatDock?.useEditor();
  attachedExample=null; el("detach-example").hidden=true;
  showPane("chat",true);
  const line=first+base();
  el("question").value="Explain the step on line "+line+" in the enclosing proof. What goal did it change, and why choose this step?";
  el("question").dispatchEvent(new Event("input")); el("question").focus();
};
el("inspect").onclick = () => {uses?.close();showPane("inspect",true);if(cardRef)el("symbol-details").open=true;};
el("changes").onclick = () => showPane("changes", true);
el("close-side").onclick = closeSide;
document.addEventListener("keydown", (e) => {
  if (e.defaultPrevented || el("notebook").contains(e.target) || document.querySelector("dialog[open]")) return;
  if (
    e.key === "Escape" &&
    !el("side").hidden &&
    el("side").contains(document.activeElement)
  ) {
    e.preventDefault();
    closeSide();
  }
});
el("follow").onclick = () =>
  followDefinition(editor.view.state.selection.main.head);
el("save-file").onclick = saveFile;
el("problems").onclick = () => {uses?.close();showPane("inspect");el("file-messages").open=true;el("file-messages").scrollIntoView({block:"nearest"});};
el("new-file").onclick = el("empty-new").onclick = () => switchDocument("new/file");
el("new-project").onclick = () => {
  el("new-name").value = "";
  el("create-note").textContent = "Choose where to create the project folder.";
  el("create-project").showModal();
  el("new-name").focus();
};
el("cancel-create").onclick = () => el("create-project").close();
el("create-form").onsubmit = async (event) => {
  event.preventDefault();
  const button = el("confirm-create");
  button.disabled = true;
  try {
    if (await switchDocument("new/project", {name:el("new-name").value.trim()})) el("create-project").close();
  } finally { button.disabled = false; }
};
el("open-file").onclick = el("empty-open").onclick = () => switchDocument("open");
const referenceDialog = el("reference-dialog");
const referenceFrame = el("reference-frame");
let referenceWindow, referencePending = false;

referenceFrame.addEventListener("load", () => {
  if (!referenceDialog.open) return;
  const doc = referenceFrame.contentDocument;
  doc.getElementById("search")?.focus();
  doc.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
      event.preventDefault();
      referenceDialog.close();
    }
  });
});
el("close-reference").onclick = () => referenceDialog.close();
referenceDialog.addEventListener("close", () => {
  if (document.querySelector("dialog[open]")) return;
  if (editor) editor.view.focus();
  else el("tools-menu").querySelector("summary").focus();
});

function readReferenceHere(url) {
  if (!referenceDialog.open) referenceDialog.showModal();
  if (referenceFrame.getAttribute("src") !== url) referenceFrame.src = url;
  else referenceFrame.contentDocument.getElementById("search")?.focus();
}

async function openReference() {
  el("open-menu").open = false;
  if (referencePending || referenceDialog.open) return;
  const theme = document.documentElement.dataset.palette === "dark" ? "dark" : "light";
  const url = "/reference.html?theme=" + theme;
  if (new URLSearchParams(location.search).get("desktop") === "1") {
    referencePending = true;
    const opening = "Opening Lean reference…";
    message(opening);
    try {
      if ((await api("reference", {theme})).opened) return;
    } catch {
      // The same offline manual can be read in the current editor.
    } finally {
      referencePending = false;
      if (el("message").textContent === opening) message("");
    }
  } else {
    // Open during the click or keypress, before the browser's user gesture expires.
    try {
      if (!referenceWindow || referenceWindow.closed) {
        referenceWindow = openReferencePopup(url);
      } else if (referenceWindow.location.href !== location.origin + url) {
        referenceWindow.location.replace(url);
      }
      if (referenceWindow) {
        referenceWindow.focus();
        return;
      }
    } catch {
      referenceWindow = null;
    }
  }
  readReferenceHere(url);
}
el("open-reference").onclick = openReference;
el("original-source").onclick = (e) => {
  e.preventDefault();
  api("help", { topic: starter ? "addition" : "source" }).catch(
    (e) => (el("message").textContent = e.message),
  );
};
el("check").onclick = () => openCheck();
el("close-live").onclick = () => {
  el("live-panel").hidden = true;
  el("check").focus();
};
init().catch((err) => {
  el("check-status").textContent = "Could not open the proof.";
  el("check-detail").textContent = err.message;
});

for (const menu of document.querySelectorAll('details[name="workspace-menu"]')) {
  menu.addEventListener("click", e => { if (e.target.closest("button")) menu.open = false; });
  menu.addEventListener("keydown", e => {
    if (e.key === "Escape" && menu.open) { e.preventDefault(); menu.open=false; menu.querySelector("summary").focus(); }
  });
  document.addEventListener("pointerdown", e => { if (menu.open && !menu.contains(e.target)) menu.open=false; });
}
