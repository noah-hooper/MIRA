import test from "node:test";
import assert from "node:assert/strict";
import {editorTarget, editPlan, requestedAction, requestedFile, requestedLines, resolveProjectPath, writeSnippet} from "../web/chat-edits.mjs";
import {keyChord} from "../web/shortcuts.mjs";
import {conversationStore,repositoryScope} from '../web/chat-sessions.mjs';
import {publishedBooks, publishedFile, publishedGuide} from "../web/publications.mjs";

test("published reading follows repository identity and the actual source path", () => {
  const guide=slug=>publishedGuide("https://github.com/"+slug);
  const phys=guide("leanprover-community/physlib.git");
  assert.equal(publishedFile(phys,"Physlib/ClassicalMechanics/HarmonicOscillator/Basic.lean").url,phys.url+"Physlib/ClassicalMechanics/HarmonicOscillator/Basic/");
  assert.equal(publishedFile(phys,"Physlib.lean").url,phys.url);
  assert.equal(publishedFile(phys,"Other/Basic.lean"),null);
  assert.equal(publishedFile(phys,"Physlib/../Basic.lean"),null);
  assert.ok(!guide("unrelated/physlib"));
  const fc=guide("google-deepmind/formal-conjectures");
  assert.equal(decodeURI(publishedFile(fc,"FormalConjectures/ErdosProblems/1.lean").url),fc.base+"FormalConjectures/ErdosProblems/«1»/");
  assert.equal(decodeURI(publishedFile(fc,"FormalConjectures/Arxiv/0912.2382/CurlingNumberConjecture.lean").url),fc.base+"FormalConjectures/Arxiv/«0912.2382»/CurlingNumberConjecture/");
  const mil=guide("leanprover-community/mathematics_in_lean");
  for(const sub of ["S01_Calculating","solutions/Solutions_S01_Calculating"]) {
    assert.equal(publishedFile(mil,"MIL/C02_Basics/"+sub+".lean").url,mil.url+"C02_Basics.html#calculating");
  }
  assert.equal(publishedFile(guide("ImperialCollegeLondon/FLT"),"FLT/Basic.lean"),null);
  assert.equal(publishedFile(guide("leanprover-community/mathlib4"),"Mathlib/Data/Nat/Prime/Basic.lean").label,"Module docs");
});

function editor(text, from = 0, to = from) {
  let pos = 0;
  const rows = text.split("\n").map((value,index) => {
    const row = {number:index+1, from:pos, to:pos+value.length, text:value};
    pos += value.length+1;
    return row;
  });
  const doc = {length:text.length, lines:rows.length, line:n=>rows[n-1],
    lineAt:n=>rows.find(r=>n<=r.to), sliceString:(a,b)=>text.slice(a,b)};
  return {doc,selection:{main:{from,to,empty:from===to}}};
}

test("a named line overrides a different highlight and uses displayed line numbers", () => {
  const model = editor("α\nrepeat\nrepeat",0,1);
  const target = editorTarget(model,"edit",20,"replace line 22");
  assert.equal(target.from,9);
  assert.equal(target.text,"repeat");
  assert.equal(target.location.line,22);
  assert.deepEqual(editPlan(target.text,[{old:"repeat",new:"changed"}]),[{from:0,to:6,insert:"changed"}]);
});
test("explicit ranges can span lines and reject an invalid or ambiguous destination", () => {
  const state = editor("one\ntwo\nthree");
  for (const q of ["rewrite lines 2–3","rewrite L2-L3","rewrite Demo.lean:2-3"]) assert.equal(editorTarget(state,"edit",1,q).text,"two\nthree");
  for (const q of ["rewrite line 0","rewrite line 99","rewrite lines 3-2","rewrite line 1 and line 3"]) assert.throws(()=>editorTarget(state,"edit",1,q));
  assert.equal(requestedLines("explain this theorem"),null);
});
test("inserting before or after a line preserves the original text and surrounding lines", () => {
  const source = "first\n  second\nthird", model = editor(source,0,5);
  for (const [edge,expected] of [["before","first\n  added\n  second\nthird"],["after","first\n  second\n  added\nthird"]]) {
    const t = editorTarget(model,"write",1,"insert "+edge+" line 2");
    const change = writeSnippet(t,"  added")[0];
    assert.equal(source.slice(0,t.from)+change.new+source.slice(t.to),expected);
  }
});
test("ordinary selection, cursor insertion and whole-file editing retain their original targets", () => {
  assert.equal(editorTarget(editor("abc",0,2),"edit").text,"ab");
  assert.equal(editorTarget(editor("abc",1),"write").location.kind,"cursor");
  assert.equal(editorTarget(editor("abc",1),"edit").text,"abc");
  assert.equal(requestedAction("write #check Nat on line 3","auto"),"write");
  assert.equal(requestedAction("explain line 3","auto"),"ask");
});
test("project destinations resolve uniquely and preserve a quoted path with spaces", () => {
  const paths = ["One/F.lean","Two/F.lean","My Project/Test.lean"];
  assert.equal(requestedFile('edit line 3 in "My Project/Test.lean"'),paths[2]);
  assert.equal(requestedFile("fix One/F.lean:2"),paths[0]);
  assert.equal(resolveProjectPath("Test.lean",paths),paths[2]);
  assert.equal(resolveProjectPath(paths[0],paths),paths[0]);
  assert.throws(()=>resolveProjectPath("F.lean",paths));
  assert.throws(()=>resolveProjectPath("Missing.lean",paths));
  assert.throws(()=>requestedFile("edit One/F.lean and Two/F.lean"));
});
test("shortcut capture respects platform modifiers and composition", () => {
  assert.equal(keyChord({key:"l",ctrlKey:true,shiftKey:true},false),"Mod+Shift+L");
  assert.equal(keyChord({key:"l",metaKey:true,shiftKey:true},true),"Mod+Shift+L");
  assert.equal(keyChord({key:"F1"},false),"F1");
  assert.equal(keyChord({key:"l"},false),"");
  assert.equal(keyChord({key:"l",ctrlKey:true,isComposing:true},false),"");
  assert.equal(keyChord({key:"l",altKey:true,ctrlKey:true,getModifierState:()=>true},false),"");
});

test("chat follows a project across files and transfers only a copy of visible messages",()=>{
  const history=conversationStore(), url="https://github.com/Proofs/Riemann";
  const key=repositoryScope(url);
  assert.equal(repositoryScope(url.toUpperCase()+".git/"),key);
  const project=history.shelf("plan",key,"Riemann"), original=project.current;
  original.messages.push({role:"assistant",text:"A implies B",range:"Proof B",target:{id:"original"},revisit(){}});
  history.create(project);assert.equal(project.chats.length,2);
  assert.equal(history.shelf("plan",key,"Riemann").chats[0],original);
  const other=history.shelf("plan","local:C:/work","Local");
  assert.equal(other.current.messages.length,0);
  assert.equal(history.others("plan",other.key)[0].chat,original);
  assert.equal(history.others("local",other.key).length,0);
  const copy=history.create(other,original);
  assert.equal(copy.messages[0].text,"A implies B");assert.equal(copy.messages[0].target,undefined);assert.equal(copy.messages[0].revisit,undefined);
  copy.messages[0].text="changed";assert.equal(original.messages[0].text,"A implies B");
  history.forget("plan");assert.equal(history.others("plan","local:C:/work").length,0);
});
test("Books offers a single Mathematics in Lean entry and puts Mathlib docs first",()=>{
  assert.equal(publishedBooks[0].title,"Mathlib documentation");
  const mil=publishedBooks.filter(b=>b.title==="Mathematics in Lean");
  assert.equal(mil.length,1);assert.equal(mil[0].repository,"https://github.com/leanprover-community/mathematics_in_lean");
  assert.equal(new URL("index.html",mil[0].url).href,"https://leanprover-community.github.io/mathematics_in_lean/index.html");
});
