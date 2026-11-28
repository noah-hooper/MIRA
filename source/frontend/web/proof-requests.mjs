const formatWord = /\b(?:latex|tex|pdf)\b/g;
const series = "(?:latex|tex|pdf)(?:\\s*(?:and|or|&|\\+|/)\\s*(?:an?\\s+)?(?:latex|tex|pdf))*";
const modifiers = "(?:(?:an?|the|my|your|us|me|both|only|just|downloadable|editable|standalone|formal|written|printable|compiled|raw|plain)\\s+)*";
const production = /\b(?:write|draft|generate|prepare|produce|create|render|format|typeset|prove|convert|make|put|return|deliver|provide|give|send|export|save|attach|download|turn)\b/;
const proofObject = "(?:proof|theorem|argument|explanation|answer|reply|notes?|write[- ]?up|document|handout|worksheet|report|solution|transcript)";
const wantsDocument = new RegExp("\\b(?:export|attach|save|download)\\s+(?:(?:a|an|the|this|that|my|your|last|previous|above|selected|current|formal|written|human-readable)\\s+)*"+proofObject+"\\b|\\b(?:downloadable|as a file)\\s*(?:"+proofObject+"|file|version|copy)\\b|\\bas (?:a |an )?(?:downloadable )?file\\b|^(?:please )?export (?:this|that)(?: please)?$");
const downloadLink = new RegExp("\\b(?:give|send|provide|create|generate|make)\\b[^.!?]{0,30}\\bdownload(?:able)? link (?:to|for|of) (?:this |that |the |my |your )?"+proofObject+"\\b");
const coordinated = new RegExp("\\b(?:and|plus)\\s+(?:also\\s+)?"+modifiers+"("+series+")\\b","g");
const direct = new RegExp("\\b(?:generate|produce|draft|write|create|prepare|give|return|deliver|provide|send|attach|export|download|save|make|get|need|want|like)\\s+"+modifiers+"("+series+")\\b","g");
const output = new RegExp("\\b(as|into|to|in)\\s+"+modifiers+"("+series+")\\b","g");
const exclusions = new RegExp("\\b(?:without|skip|omit|no|not|instead of|rather than|(?:do not|don't|never)\\s+(?:generate|write|export|attach|send|give|provide|create|save|download))\\s+"+modifiers+"("+series+")\\b","g");
const discussion = /^(?:(?:please|now) )?(?:what|which|where|why|when|how|is|does|do i|do you support|can you support)\b|\bhow (?:to|do i|can i)\b/;
const reading = /\b(?:read|reading|understand|understanding|debug|review|interpret|summarize|explain|help with|help me)\b/;
const fileTool = /^\s+(?:reader|viewer|renderer|package|compiler|editor|syntax|notation|formatting|command|error|rendering|support|installation)\b/;
const terse = /^(?:(?:and|also|as|an?|in|only|just|the|please|both|me|that|version|file|too|instead|format|latex|tex|pdf|&|\+)\s*)+$/;

function formatsIn(text) {
  return Array.from(text.matchAll(formatWord), m => m[0] === "pdf" ? "pdf" : "tex");
}
function normalized(text) {
  return text.toLowerCase().replace(/’/g,"'").replace(/\.(tex|pdf)\b/g," $1").replace(/`[^`]*`/g," ");
}
export function asksForProse(q) {
  return /\b(?:human[- ]readable|in (?:plain (?:english|language)|prose|words)|in (?:this|the) chat|write[- ]?up)\b/i.test(q);
}
export function requestedProofFiles(question) {
  const text = normalized(question);
  if (/\b(?:no (?:downloads?|files?|attachments?)|(?:do not|don't|never) (?:generate|attach|send|create) (?:any |a )?(?:files?|attachments?)|(?:only|just) (?:reply |show it )?(?:here|in chat))\b/.test(text)) return [];
  const included = new Set(), excluded = new Set();
  let useDefault = false;
  for (const part of text.split(/[;.!?,\n]+/)) {
    const clause = part.trim().replace(exclusions, (_, values) => {
      for (const f of formatsIn(values)) excluded.add(f);
      return " ";
    }).trim();
    if (!clause || discussion.test(clause)) continue;
    const mentioned = formatsIn(clause);
    const add = values => formatsIn(values).forEach(f => included.add(f));
    if (!mentioned.length) {
      const refused = /\b(?:do not|don't|never) (?:export|attach|save|download|send|give|create|generate)\b/.test(clause);
      if (!refused && (wantsDocument.test(clause) || downloadLink.test(clause))) useDefault = true;
      continue;
    }
    if (terse.test(clause) || /^(?:a |an? )?(?:pdf|tex|latex) (?:of|for) (?:the |this |that |my |your )/.test(clause)) {
      add(clause);
      continue;
    }
    // In a conversion, the target format follows the output marker. The input can have a different format.
    const includeTarget = (match, values) => {
      add(values);
      const remainder=clause.slice(match.index+match[0].length);
      for (const extra of remainder.matchAll(coordinated)) add(extra[1]);
    };
    let target = false;
    for (const m of clause.matchAll(output)) {
      const lead = clause.slice(0,m.index);
      if (!production.test(lead) && !/\b(?:want|would like|need)\b/.test(lead)) continue;
      if (m[1] === "in" && reading.test(lead)) continue;
      includeTarget(m,m[2]); target = true;
    }
    if (target) continue;
    for (const m of clause.matchAll(direct)) {
      if (!fileTool.test(clause.slice(m.index+m[0].length))) includeTarget(m,m[1]);
    }
  }
  if (!included.size && useDefault && !excluded.has("pdf")) included.add("pdf");
  return [...included].filter(f => !excluded.has(f));
}
export function refersToReply(q) {
  return /\b(?:previous|last|above) (?:answer|reply|explanation|proof)\b|\b(?:export|save|download|convert) (?:that|this|your) (?:answer|reply|explanation)\b/i.test(q) ||
    /^(?:and |also |just )?(?:as (?:an? )?)?(?:a )?(?:latex|\.tex|tex|pdf)(?:[ ,]+(?:please|too|instead))*[.!?]?$/i.test(q.trim());
}
export function alsoShowInChat(q) {
  return /\b(?:show|include|explain|display|paste)\b[^.!?]{0,50}\b(?:in (?:the |this )?chat|here|inline)\b/i.test(q) ||
    /\b(?:why|how|what)\b[^?]*\?\s+\S/i.test(q);
}
