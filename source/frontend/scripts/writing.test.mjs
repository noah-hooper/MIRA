import assert from "node:assert/strict";
import test from "node:test";
import {blueprintModel,noteSection,sourceReference} from "../web/blueprint-model.mjs";
import {documentProposal,newNoteRequest,writingRequest} from "../web/document-edits.mjs";

test("writing requests and reviewed edits keep discussion and later edits intact",()=>{
  assert.equal(writingRequest("Why does this rewrite work?","auto"),false);
  assert.equal(writingRequest("Could you append two sentences?","auto"),true);
  assert.equal(writingRequest("Append this","ask"),false);
  assert.ok(newNoteRequest("Create a new note from this branch"));
  let body="An observation.";
  const p=documentProposal({label:"Notebook › Theta forms",text:body,commit(expected,next){assert.equal(body,expected);body=next;}},
    [{old:body,new:body+" More detail."}]);
  assert.equal(body,"An observation.");p.change();assert.equal(body,"An observation. More detail.");p.change();assert.equal(body,"An observation.");
  body+=" Manual change.";assert.throws(()=>p.change());
});
test("Verso section boundaries, imports and promoted note references round-trip",()=>{
  const source='import VersoBlueprint\n#doc (Manual) "FLT" =>\n{include 0 FLT.Chapters.Statement}\n:::theorem "p" (lean := "Demo.result")\n%%%\npriority := "high"\n%%%\nThe statement.\n:::\n:::proof "p"\nThe proof.\n:::\n';
  const model=blueprintModel(source);assert.equal(model.includes[0].module,"FLT.Chapters.Statement");
  assert.equal(model.sections[0].decl,"Demo.result");
  assert.equal(source.slice(model.sections[0].from,model.sections[0].to),"The statement.");
  assert.equal(source.slice(model.sections[1].from,model.sections[1].to),"The proof.");
  const file="blueprint-verso/FLTBlueprint/Chapters/Statement.lean";
  const note={title:"Theta forms",text:"# Theta forms\n\nWe use $x^2$.",links:[{name:"M.product",uses:"M.theta",path:"src/Theta.lean",line:349}]};
  const added=noteSection(note,file,source);assert.match(added.source,/M\.product uses M\.theta/);
  assert.equal(blueprintModel(added.source).sections.filter(s=>s.id==="Theta forms").length,1);
  const link=added.source.match(/\]\(([^)]+#L349)\)/)[1];
  assert.deepEqual(sourceReference(file,link),{path:"src/Theta.lean",line:349});
  assert.equal(sourceReference(file,"../../../../secret.lean#L1"),null);
  assert.equal(blueprintModel(added.source).sections.at(-1).id,"Theta forms");
});
