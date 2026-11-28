import {editPlan} from "./chat-edits.mjs";

export function newNoteRequest(question){
  return /\b(?:create|start|make|write|add)\s+(?:me\s+)?(?:a\s+|an?other\s+)?(?:new\s+)?(?:notebook\s+)?note\b/i.test(question);
}
export function writingRequest(question,mode){
  if(mode==="ask")return false;
  if(mode==="edit")return true;
  const command=question.trim().replace(/^(?:hey[, ]+)?(?:(?:can|could|would|will) you\s+)?(?:please\s+)?/i,"");
  return /^(?:append|insert|add|write|rewrite|revise|replace|remove|delete|shorten|expand|edit|draft|create|make|put|include|start|rephrase|summarize .*\b(?:in|into) (?:the|my) (?:note|blueprint))\b/i.test(command);
}
export function documentProposal(target,edits){
  const before=target.text;
  const changes=editPlan(before,edits);
  if(!changes.length)throw Error("The proposed text already matches this destination.");
  let after=before;
  for(const change of changes.toReversed())after=after.slice(0,change.from)+change.insert+after.slice(change.to);
  if(new TextEncoder().encode(after).length>128*1024)throw Error("The proposed section exceeds 128 KiB.");
  return {label:target.label,before,after,changes,applied:false,
    change(){target.commit(this.applied?after:before,this.applied?before:after,this.applied);this.applied=!this.applied;}};
}
