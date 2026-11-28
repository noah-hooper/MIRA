import {documentProposal,newNoteRequest,writingRequest} from "./document-edits.mjs";
import {linkStatements} from "./research.mjs";
import {api} from "./desktop.mjs";
import {askWithLookups} from "./proof-lookups.mjs";
import { connectionControls } from "./models.mjs";
import { requestedFile, requestedLines, requestedAction, leanSnippets, writeCommentary, writeSnippet, unfinishedEdit, requestsScaffold } from "./chat-edits.mjs";
import { downloadSection } from "./proof-export.mjs";
import { renderProof } from "./proof-markdown.mjs";
import { alsoShowInChat, refersToReply, requestedProofFiles } from "./proof-requests.mjs";

import {mountChatHistory} from "./chat-history.mjs";
import {conversationStore, repositoryScope} from "./chat-sessions.mjs";

export function mountChat({ openChatTarget, el, make, getTarget, applyEdit, withEvidence, pageContext, writingTargets, proofAnchor, openWritingNotebook, openCatalog, openStatement }) {
  const log = el("chat-log"), field = el("question"), mode = el("chat-mode"), action = el("chat-intent");
  const stream = el("chat-thread"), chip = el("chat-context"), preview = el("context-preview");
  function sizeInput() {
    if (!field.clientWidth) return;
    field.style.height = "auto";
    field.style.height = field.scrollHeight + "px";
  }
  let lastWidth = 0;
  new ResizeObserver(([entry]) => {
    if (entry.contentRect.width !== lastWidth) {
      lastWidth = entry.contentRect.width;
      sizeInput();
    }
  }).observe(field);
  function hideContext() {
    preview.hidden = true;
    chip.setAttribute("aria-expanded","false");
  }
  function positionContext() {
    if (preview.hidden) return;
    const anchor = chip.getBoundingClientRect();
    if (!anchor.height) { hideContext(); return; }
    preview.style.left = Math.max(8, Math.min(anchor.left, innerWidth - preview.offsetWidth - 8)) + "px";
    const above = anchor.top - preview.offsetHeight - 6;
    preview.style.top = Math.max(6, above >= 6 ? above : Math.min(anchor.bottom + 6,innerHeight - preview.offsetHeight - 6)) + "px";
  }
  chip.onclick = async () => {
    if (!preview.hidden) { hideContext(); return; }
    if (!context) return;
    preview.hidden = false;
    chip.setAttribute("aria-expanded","true");
    positionContext();
    const at=context;
    if(at.page){
      try {
        const evidence=at.collect ? await at.collect("",new AbortController().signal) : at;
        if(!preview.hidden && context?.range===at.range && context?.file===at.file) {
          el("ask-excerpt").textContent=evidence.readings || evidence.passage || at.range;
          positionContext();
        }
      } catch(e){if(!preview.hidden && context?.file===at.file)el("ask-excerpt").textContent=e.message;}
      return;
    }
    if (!at.example) {
      try {
        const {workspace:w}=await withEvidence(at,new AbortController().signal,field.value);
        if (preview.hidden || context?.anchor!==at.anchor) return;
        el("ask-excerpt").textContent=(at.exact ? "Selected passage\n"+at.passage+"\n\n" : "")+coverage(w)+"\n\n"+w.files.map(f=>f.path+" · L"+f.from+"\n"+f.text).join("\n\n");
        positionContext();
      } catch(e) { if(context?.anchor===at.anchor) el("ask-excerpt").textContent=e.message; }
    }
  };
  el("close-context").onclick = () => { hideContext(); chip.focus(); };
  document.addEventListener("pointerdown", (e) => {
    if (!preview.hidden && !chip.contains(e.target) && !preview.contains(e.target)) hideContext();
  });
  document.addEventListener("keydown",(e) => {
    if (e.key === "Escape" && !preview.hidden) {
      e.preventDefault(); e.stopImmediatePropagation(); hideContext(); chip.focus();
    }
  }, true);
  new ResizeObserver(positionContext).observe(el("side"));
  window.addEventListener("resize",positionContext);

  let activeFile="", activeTitle="", project, conversation, thread=[], context=null, pending=null;
  const sessions=conversationStore(),profiles=new Map([["local","local"]]);
  const providerKey=()=>mode.value+"|"+(profiles.get(mode.value)||"");
  const history=mountChatHistory({el,make,store:sessions,active:()=>({provider:providerKey(),p:project,c:conversation}),
    resume:(p,c)=>{if(p){p.current=c;switchConversation();}render(true);},
    copy:c=>{sessions.create(project,c);switchConversation();history.dirty(project,conversation);field.focus();}});
  const controls=connectionControls(el,make,syncSend,()=>{
    if(!profiles.get(mode.value))sessions.forget(providerKey());
    history.reset();switchConversation(true);
  },(engine,scope)=>{
    if((profiles.get(engine)||"")===scope)return;
    profiles.set(engine,scope);switchConversation(true,true);history.refresh(true);
  });
  let routing = false, lastKeys="";
  const destination=el("chat-destination");
  const currentDest=()=>writingTargets().find(t=>t.key===destination.value);
  function listDestinations(forceKey){
    const targets=writingTargets(),keys=targets.map(t=>t.key).join("|"),was=destination.value;
    const options=[new Option("Lean editor / discussion",""),...targets.map(t=>new Option(t.label,t.key))];
    if(!targets.some(t=>t.newNote))options.push(new Option("Notebook › New note","open-note"));
    destination.replaceChildren(...options);
    if(forceKey!==undefined)destination.value=forceKey;
    else if(was&&targets.some(t=>t.key===was))destination.value=was;
    else if(keys!==lastKeys&&targets.length)destination.value=targets.at(-1)?.newNote?targets[0].key:targets.at(-1).key;
    lastKeys=keys;
    if(context)action.hidden=!!(context.example||context.page)&&!currentDest();
    syncSend();
  }
  document.addEventListener("mira-writing-targets",()=>listDestinations());
  destination.onchange=async()=>{
    if(destination.value==="open-note"){await openWritingNotebook();listDestinations(writingTargets().find(t=>t.newNote)?.key||"");}
    if(context)action.hidden=!!(context.page||context.example)&&!currentDest();syncSend();
  };
  function chatAction(question, formats) {
    if(!formats.length&&(currentDest()||newNoteRequest(question)))return writingRequest(question,action.value)?"document":"ask";
    if (context?.page || context?.example || formats.length) return "ask";
    return requestedAction(question, action.value);
  }
  function precedingProposal() {
    const last = thread.at(-1);
    if (last?.role !== "assistant" || last.download) return null;
    if (last.applied && context) {
      const now = getTarget(context, "write");
      if (now && now.id === last.applied.id && now.version === last.applied.version) return {already:last.applied};
    }
    if (last.edits) return last.target ? {edits:last.edits, target:last.target} : null;
    const snippets = leanSnippets(last.text || "");
    return snippets.length === 1 ? {code:snippets[0]} : null;
  }
  function syncSend() {
    const question = field.value.trim();
    const kind = question && chatAction(question, requestedProofFiles(question));
    const reusable = kind === "apply" && precedingProposal();
    el("stop-reply").hidden = !pending;
    el("send").hidden = Boolean(pending);
    el("send").disabled = !question || !context || (!controls.ready() && !reusable);
    const hint = el("target-hint");
    hint.hidden = !context || !["write","edit","apply"].includes(kind);
    if (!hint.hidden) {
      try {
        const file = requestedFile(question);
        const dest = file ? requestedLines(question) : getTarget(context, kind, question)?.named;
        const verb = dest ? (dest.edge ? "Insert " + dest.edge : "Edit") + " line " + dest.start + (dest.end === dest.start ? "" : "–" + dest.end)
          : context.exact ? "Replace selection" : kind === "write" || reusable?.code ? "Insert at cursor" : "Edit draft";
        hint.textContent = verb + " · " + (file || context.file);
      } catch (error) { hint.textContent = error.message; el("send").disabled = true; }
    }
  }
  function apply(message) {
    try {
      const changed = applyEdit(message.target, message.edits);
      message.status = changed ? "Applied to draft · available in Undo and Changes" : "Draft already matches";
      const now = getTarget(context, "write");
      if (now) message.applied = {id:now.id, version:now.version};
      if (unfinishedEdit(message.edits))
        message.status += " · Contains a proof placeholder";
    } catch (e) {
      message.failed = true;
      message.status = e.message;
    }
    delete message.target;
  }
  function render(follow = false) {
    const atEnd = log.scrollHeight - log.scrollTop - log.clientHeight < 28;
    stream.replaceChildren();
    const archived=history.archived();
    stream.hidden=!context&&!archived&&!thread.length;
    for (const line of archived?.messages||thread) {
      const m=archived?{role:line.role,by:line.by,range:line.range,text:line.text}:line;
      const row = make("article", null, "chat-entry " + m.role);
      if (m.role === "user") {
        row.setAttribute("aria-label","You · " + m.range);
        row.title = m.range;
      } else row.append(make("div", m.by, "byline"));
      if(m.role==="user")row.append(make("p",m.text));
      else if(!m.download || m.showText){
        const prose=make("div",null,"chat-prose");
        renderProof(prose,m.text);
        linkStatements(prose,m.statementRefs,openStatement);
        row.append(prose);
      }
      if(m.proposal){
        const p=m.proposal,details=make("details");details.open=!p.applied;
        details.append(make("summary",p.label));for(const change of p.changes){
          const removed=p.before.slice(change.from,change.to);
          if(removed)details.append(make("pre","− "+removed,"edit-preview"));
          if(change.insert)details.append(make("pre","+ "+change.insert,"edit-preview"));
        }
        const apply=make("button",p.applied?"Undo":"Apply");
        apply.onclick=()=>{try{p.change();m.failed=false;m.status=p.applied?"Applied to "+p.label:"Edit undone";}catch(e){m.failed=true;m.status=e.message;}render();};
        row.append(details,apply);
      }
      if (m.edits) {
        const changes = make("details");
        changes.append(make("summary", m.edits.length === 1 ? "View edit" : "View edits"));
        for (const edit of m.edits) {
          changes.append(make("pre", "− " + edit.old + "\n+ " + edit.new, "edit-preview"));
        }
        row.append(changes);
        if (m.target) {
          const b = make("button", m.unfinished ? "Insert unfinished draft" : "Apply to draft");
          b.onclick = () => { apply(m); render(); };
          row.append(b);
        }
      }
      if (m.choices && m.target) {
        for (const [index, code] of m.choices.entries()) {
          const button = make("button", "Insert option " + (index+1));
          button.onclick = () => {
            try { m.edits = writeSnippet(m.target,code); delete m.choices; apply(m); }
            catch (error) { m.failed = true; m.status = error.message; }
            render();
          };
          row.append(button);
        }
      }
      if(m.sources?.length){
        const group=make("details",null,"catalog-chat-sources");group.append(make("summary","Proof sources"));
        for(const source of m.sources){
          const b=make("button",source.label);b.type="button";
          b.onclick=()=>{if(source.url)api("catalog/link",{url:source.url}).catch(e=>{m.status=e.message;render();});else openCatalog(source.label,source.family);};group.append(b);
        }
        row.append(group);
      }
      if(m.revisit){const b=make("button",m.range,"chat-location");b.type="button";b.onclick=()=>Promise.resolve(m.revisit()).catch(e=>{m.status=e.message;render()});row.append(b)}
      if (m.status) row.append(make("small", m.status, m.failed ? "edit-feedback failed" : "edit-feedback"));
      if (m.download && m.text) row.append(downloadSection(m));
      stream.append(row);
    }
    if (pending && !archived) stream.append(make("small", "Thinking…"));
    if(!archived)history.dirty(project,conversation);
    if (atEnd || follow) log.scrollTop = log.scrollHeight;
    syncSend();
  }
  function coverage(w) {return w.files.length+" of "+w.manifest.length+" files · "+(w.partial?"selected excerpts":"full source");}
  function attach(c) {
    stream.hidden=!c&&!history.archived()&&!thread.length;el("chat-new").disabled=!c;
    if(!c){
      hideContext();context=null;chip.disabled=true;el("ask-anchor").textContent="No source attached";syncSend();return;
    }
    const moved=context?.chatKey!==c.chatKey || context?.repository!==c.repository || context?.file!==c.file || context?.range!==c.range;
    if(moved)hideContext();
    context = c;chip.disabled=false;
    switchConversation();
    action.hidden=Boolean(c.example||c.page)&&!currentDest();
    const line = c.first === c.last ? "L" + c.first : "L" + c.first + "–" + c.last;
    el("ask-anchor").textContent = c.example ? c.file+" · "+(c.example.kind==="proof"?c.example.name:"line "+c.example.line) : c.exact ? c.file + " · " + line : c.range;
    el("context-title").textContent = c.file + " · " + c.range;
    chip.setAttribute("aria-label","View attached code, " + c.file + ", " + c.range);
    if(preview.hidden || moved)el("ask-excerpt").textContent = c.exact ? c.passage : "Reading source…";
    positionContext();
    syncSend();
  }
  function cancel() {
    if (!pending) return;
    pending.abort();
    pending = null;
    render();
  }
  async function send() {
    const latest=pageContext?.();
    if(latest)attach(latest);
    const question = field.value.trim();
    let c = context;
    const owner=conversation;
    if (!question || !c || pending || routing || history.archived()) return;
    const controller = new AbortController(), engine = mode.value;
    const formats = requestedProofFiles(question);
    const writeup = formats.length > 0;
    const requested = chatAction(question, formats);
    let writing=currentDest();
    if(requested==="document"&&newNoteRequest(question)){
      const anchor=proofAnchor();routing=true;
      try{if(!writingTargets().some(t=>t.newNote)&&!await openWritingNotebook())throw Error("Open a project notebook first.");
        if(owner!==conversation)return;writing=writingTargets().find(t=>t.newNote);if(!writing)throw Error("Open a project notebook first.");
        listDestinations(writing.key);writing={...writing,...writing.prepare(anchor)};
      }catch(e){thread.push({role:"assistant",text:e.message,by:"MIRA"});render();return;}finally{routing=false;}
    }else if(writing?.prepare)writing={...writing,...writing.prepare(proofAnchor())};
    const reuse = requested === "apply" && precedingProposal();
    if (!reuse && !controls.ready()) return;
    let intent = requested === "apply" ? (reuse?.edits ? "edit" : "write") : requested;
    const direct = intent === "write" || intent === "edit";
    if (direct && !reuse) {
      try {
        const file = requestedFile(question);
        if (file) {
          routing = true;
          await openChatTarget(file,c);
          if(conversation!==owner)return;
          c = context;
          if (!c) throw Error("Open an editable Lean file to continue.");
        }
      } catch (error) {
        if(conversation===owner){thread.push({role:"assistant",text:error.message,by:"MIRA"}); render();} return;
      } finally { routing = false; }
    }
    let target;
    try { target = reuse?.target || (intent==="document"?writing:intent !== "ask" ? getTarget(c, intent, question) : null); }
    catch (error) { thread.push({role:"assistant",text:error.message,by:"MIRA"}); render(); return; }
    if (intent === "edit" && target && !target.text.trim()) intent = "write";
    const previousMessages = thread.slice(-12);
    const previous=writeup && refersToReply(question) && previousMessages.findLast(m=>m.role==="assistant" && m.exportContext && m.text && !m.edits);
    thread.push({role:"user",scope:c.scope,revisit:c.revisit,text:question,range:direct && !c.exact ? c.file : c.range});
    if(!conversation.title)conversation.title=question.slice(0,70);
    conversation.draft=field.value="";
    conversation.updated=Date.now();conversation.count=thread.length;history.paint();
    sizeInput();
    hideContext();
    pending = controller;
    render(true);
    try {
      if (reuse?.already) {
        thread.push({role:"assistant",scope:c.scope,by:"MIЯA",text:"That change is already in " + c.file + ".",applied:reuse.already});
        return;
      }
      if(previous){
        thread.push({role:"assistant",scope:c.scope,by:"MIЯA",text:previous.text,exportContext:previous.exportContext,
          download:{context:previous.exportContext,formats},showText:alsoShowInChat(question)});
        return;
      }
      if (direct && !target) throw Error("Open an editable Lean file to write code.");
      const fits = target && new TextEncoder().encode(target.text).length <= 65536;
      if (intent==="document"&&(!target||!fits))throw Error("Choose a writing destination of up to 64 KiB.");
      if (direct && !fits) throw Error("Select a smaller passage to edit (up to 64 KiB).");
      const focus = target?.named ? {...c, exact:true, scope:"selection", source:c.source,
        first:target.named.start,last:target.named.end,passage:target.text,range:"Line "+target.named.start+"–"+target.named.end,
        nearby:target.location.before+target.text+target.location.after, before:null, after:null, evidenceRange:null, card:null,cards:[],
        readings:"",theorem:null} : c;
      const evidence = {...(reuse ? focus : await withEvidence(focus,controller.signal,question,previousMessages,engine))};
      if(writing){
        const pos=writing.selection;
        const pointer=pos?(pos.text?"Selected passage: "+pos.text:"Cursor at character "+pos.from+" near "+writing.text.slice(Math.max(0,pos.from-160),pos.from+160)):"";
        const links=(writing.links||[]).map(l=>l.name+" at "+l.path+":"+l.line+(l.uses?" uses "+l.uses:"")).join("\n");
        evidence.readings=["Writing destination: "+writing.label+" ("+writing.format+")",pointer,links,
          intent!=="document"&&writing.text.slice(0,14000),evidence.readings].filter(Boolean).join("\n\n").slice(0,38000);
      }
      if (controller.signal.aborted || pending !== controller) return;
      let result;
      if (reuse) {
        result = {answer:"Used the suggested Lean code.", model:"MIЯA", edits:reuse.edits || writeSnippet(target,reuse.code)};
      } else {
        result = await askWithLookups(ctx=>controls.ask(question, ctx, previousMessages, controller.signal, fits ? intent : "ask", fits ? target : null, writeup),evidence,controller.signal);
      }
      if (controller.signal.aborted || pending !== controller) return;
      const message = {role:"assistant", scope:c.scope, range:c.range, anchor:c.anchor, text:result.answer || "", by:result.model || (engine === "local" ? "Ollama" : engine === "gemini" ? "Gemini" : "ChatGPT")};
      if(!reuse&&(evidence.online || /\b(?:proof|theorem|conjecture|papers?|packages?|lemma|mathlib|import|source|formaliz\w+)\b/i.test(question))){
        const sources=[...(evidence.catalogMatches||[]).slice(0,3).map(t=>({label:t.name,family:""})),
          ...(evidence.catalogPackages||[]).slice(0,2).map(p=>({label:p.owner+"/"+p.name,family:"Packages"})),
          ...(evidence.catalogRecords||[]).slice(0,2).map(p=>({label:p.title,family:p.family})),
          ...(evidence.onlineSources||[]).slice(0,5).map(p=>({label:p.name,url:p.repository}))];
        message.sources=[...new Map(sources.map(s=>[s.label,s])).values()];
      }
      message.revisit=c.revisit;message.statementRefs = evidence.statementRefs;
      message.exportContext = {file:c.file, range:c.range, exact:c.exact};
      if(writeup && message.text){
        message.download={context:message.exportContext,formats};
        message.showText=alsoShowInChat(question);
      }
      if(intent==="document"&&result.edits){message.proposal=documentProposal(target,result.edits);thread.push(message);return;}
      if (intent === "write" && !result.edits) {
        const snippets = leanSnippets(message.text);
        if (snippets.length === 1) {
          result.edits = writeSnippet(target,snippets[0]);
          message.text = writeCommentary(message.text, c.file);
        } else if (snippets.length > 1) {
          message.choices = snippets;
          message.target = target;
          message.status = "Choose the code to insert into " + c.file + ".";
        } else {
          message.status = "No code was added to the draft.";
        }
      }
      if (result.edits && target && intent !== "ask") {
        message.edits = result.edits;
        message.target = target;
        message.unfinished=unfinishedEdit(message.edits);
        if(message.unfinished && !requestsScaffold(question))message.status="Incomplete proof · review before inserting.";
        else if (direct) apply(message);
      }
      thread.push(message);
    } catch (e) {
      if (!controller.signal.aborted && pending === controller)
        thread.push({role:"assistant",text:e.message,by:"MIRA"});
    } finally {
      if (pending === controller) { pending = null; render(); }
    }
  }
  el("stop-reply").onclick = cancel;
  el("chat-form").onsubmit = (e) => { e.preventDefault(); send(); };
  field.oninput = () => {if(conversation){conversation.draft=field.value;history.dirty(project,conversation);}sizeInput();syncSend();};
  action.onchange = syncSend;
  field.onkeydown = (e) => {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
      e.preventDefault(); send();
    }
  };
  function switchConversation(force=false,preserveMenu=false){
    const key=context?.chatKey || repositoryScope(context?.repository) || activeFile || "workspace";
    const title=context?.chatTitle || activeTitle || context?.file || "Workspace";
    const next=sessions.shelf(providerKey(),key,title);
    if(!force && next===project && conversation===next.current){history.paint();return;}
    if(conversation){conversation.draft=field.value;history.dirty(project,conversation);}
    cancel();hideContext();project=next;conversation=next.current;
    thread=conversation.messages;field.value=conversation.draft;history.reset(preserveMenu);sizeInput();history.paint();render(true);log.scrollTop=log.scrollHeight;
  }
  el("chat-new").onclick=()=>{
    if(!project)return;
    if(!conversation?.automatic&&!conversation?.messages.length&&!conversation?.draft){history.reset();render(true);}
    else{sessions.create(project);switchConversation();}
    field.focus();
  };
  mode.onchange = () => { switchConversation(true); controls.switchMode(); };
  return {
    attach,selectDestination:key=>listDestinations(key),open(){listDestinations();switchConversation();controls.open();history.refresh(true);}, cancel, hideContext,
    setFile(key,title) {
      if(key===activeFile && title===activeTitle)return;
      activeFile=key;activeTitle=title||"";
      attach(pageContext?.()||null);
    },
    focus: () => field.focus({preventScroll:true}),
  };
}
