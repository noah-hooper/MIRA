import { Marked } from "../lib/marked.mjs";

// Tokenize math before Markdown can consume backslashes, underscores or alignment markers.
const blockMath = /^ {0,3}(?:\\\[([\s\S]*?)\\\]|\$\$([\s\S]*?)\$\$)[ \t]*(?:\n|$)/;
const inlineMath = /^(?:\\\(([\s\S]*?)\\\)|\\\[([\s\S]*?)\\\]|\$\$([\s\S]*?)\$\$|\$(?![\s$])((?:\\.|[^$\\\n])+?)(?<!\s)\$(?!\d))/;
const markdown = new Marked({
  gfm: true,
  extensions: [
    {name:"displayMath", level:"block",
      start: s => s.search(/(?:^|\n) {0,3}(?:\\\[|\$\$)/),
      tokenizer(s) {
        const m=blockMath.exec(s);
        if (m) return {type:"displayMath",raw:m[0],text:m[1] ?? m[2],display:true};
      }},
    {name:"inlineMath", level:"inline",
      start: s => s.search(/\\[([]|\$/),
      tokenizer(s) {
        const m=inlineMath.exec(s);
        if (m) return {type:"inlineMath",raw:m[0],text:m[1] ?? m[2] ?? m[3] ?? m[4],display:m[2]!==undefined || m[3]!==undefined};
      }}
  ]
});

const endSquare = /^(?:[□∎◻■]|\\(?:[Bb]ox|square|blacksquare|qed(?:here|symbol)?))$/;
const endText = /(^|[.!?])([ \t\n]*)(?:[□∎◻■]|\\qed(?:here|symbol)?)(?:\.)?\s*$/u;
function proofEnding(tokens) {
  if (!tokens?.length) return tokens || [];
  const last=tokens.at(-1);
  if (last.type==="text" && !last.tokens) {
    const m=endText.exec(last.text);
    const preceding=tokens.slice(0,-1).map(t=>t.raw ?? t.text ?? "").join("").trimEnd();
    if (m && (m.index>0 || m[1] || !preceding || /[.!?]$/.test(preceding))) {
      const before=last.text.slice(0,m.index)+m[1]+m[2];
      return [...tokens.slice(0,-1),{type:"text",text:before},{type:"qed",text:"Q.E.D."}];
    }
  }
  if (last.type==="inlineMath" && endSquare.test(last.text.trim())) {
    const prev=tokens.slice(0,-1).map(t=>t.raw ?? t.text).join("").trimEnd();
    if (!prev || /[.!?]$/.test(prev) || /^\\qed/.test(last.text.trim())) {
      return [...tokens.slice(0,-1),{type:"qed",text:"Q.E.D."}];
    }
  }
  return tokens;
}
export function proofTokens(text) {
  return markdown.lexer(text.replace(/\r\n?/g,"\n"));
}
function mathNode(formula,display) {
  const el=document.createElement("span");
  el.className=display?"math-display":"math-inline";
  try {
    window.katex.render(formula,el,{displayMode:display,throwOnError:true,trust:false,maxExpand:250,maxSize:12,
      macros:{"\\qed":"\\text{Q.E.D.}","\\qedhere":"\\text{Q.E.D.}","\\qedsymbol":"\\text{Q.E.D.}"}});
  } catch {
    el.classList.add("literal-math");
    el.textContent=formula;
    el.title="Original mathematical notation";
  }
  return el;
}
const tagFor={paragraph:"p",blockquote:"blockquote",strong:"strong",em:"em",del:"del",list_item:"li",codespan:"code",br:"br",hr:"hr",qed:"span"};
function renderTokens(parent,tokens) {
  for (const t of tokens) {
    if(t.type==="space")continue;
    if(t.type==="inlineMath" || t.type==="displayMath"){
      parent.append(mathNode(t.text,t.display));continue;
    }
    if(t.type==="table"){
      const scroll=document.createElement("div"),table=document.createElement("table");
      scroll.className="chat-table";scroll.append(table);
      for(const [i,row] of [t.header,...t.rows].entries()){
        const tr=table.insertRow();
        for(const cell of row){
          const td=document.createElement(i?"td":"th");renderTokens(td,cell.tokens);tr.append(td);
        }
      }
      parent.append(scroll);continue;
    }
    if(t.type==="code"){
      const pre=document.createElement("pre"),code=document.createElement("code");
      pre.className="math";code.textContent=t.text;pre.append(code);parent.append(pre);continue;
    }
    let tag=tagFor[t.type];
    if(t.type==="heading")tag="h"+Math.max(2,t.depth);
    if(t.type==="list")tag=t.ordered?"ol":"ul";
    if(!tag){
      // Only app-generated downloads are active file links. Model-supplied HTML is text.
      if(t.tokens)renderTokens(parent,t.tokens);
      else parent.append(t.text ?? t.raw ?? "");
      continue;
    }
    const el=document.createElement(tag);
    if(t.type==="list" && t.ordered && t.start!==1) el.start=t.start;
    if(t.type==="codespan")el.className="inline-code";
    if(t.type==="qed"){el.className="proof-end";el.title="End of proof";}
    const children=t.items ?? t.tokens;
    if(children)renderTokens(el,t.type==="paragraph"?proofEnding(children):children);
    else if(t.text)el.textContent=t.text;
    parent.append(el);
  }
}
export function renderInline(parent,text="") {
  renderTokens(parent,markdown.Lexer.lexInline(text,markdown.defaults));
}
export function renderProof(parent,text) {
  renderTokens(parent,proofTokens(text));
}

function inlineRuns(tokens,kind="text") {
  return tokens.flatMap(t=>{
    if(t.type==="inlineMath" || t.type==="displayMath")return [{kind:"math",text:t.text,display:t.display}];
    if(t.type==="codespan")return [{kind:"code",text:t.text}];
    if(t.type==="br")return [{kind:"text",text:"\n"}];
    if(t.tokens)return inlineRuns(t.tokens,t.type==="strong"?"bold":t.type==="em"?"italic":kind);
    return [{kind,text:t.text ?? t.raw ?? ""}];
  });
}
export function documentBlocks(text) {
  const blocks=[];
  function collect(tokens) {
    for (const t of tokens) {
      if(t.type==="space" || t.type==="hr")continue;
      if(t.type==="blockquote"){collect(t.tokens);continue;}
      if(t.type==="list"){
        for(const [i,item] of t.items.entries()){
          const start=blocks.length;
          collect(item.tokens);
          if(blocks[start])blocks[start].runs.unshift({kind:"text",text:t.ordered?(Number(t.start)+i)+". ":"• "});
        }
      }else if(t.type==="code")blocks.push({kind:"code",runs:[{kind:"code",text:t.text}]});
      else if(t.type==="table"){
        for(const row of [t.header,...t.rows])blocks.push({kind:"paragraph",runs:row.flatMap((cell,i)=>[...(i?[{kind:"text",text:"  |  "}]:[]),...inlineRuns(cell.tokens)])});
      }else{
        const runs=inlineRuns(t.tokens?proofEnding(t.tokens):[t]);
        blocks.push({kind:t.type==="heading"?"heading":"paragraph",runs});
      }
    }
  }
  collect(proofTokens(text));
  return blocks;
}
