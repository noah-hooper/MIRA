import { api } from "./desktop.mjs";

import { documentBlocks } from "./proof-markdown.mjs";

const symbols = Object.fromEntries([
  ["ℕ","mathbb{N}"],["ℤ","mathbb{Z}"],["ℚ","mathbb{Q}"],["ℝ","mathbb{R}"],["ℂ","mathbb{C}"],
  ["∀","forall"],["∃","exists"],["∈","in"],["∉","notin"],["⊆","subseteq"],["∪","cup"],["∩","cap"],["∅","varnothing"],
  ["≤","le"],["≥","ge"],["≠","ne"],["≈","approx"],["≡","equiv"],["≃","simeq"],["∣","mid"],["∤","nmid"],["∞","infty"],
  ["→","to"],["←","gets"],["↔","leftrightarrow"],["⇒","Rightarrow"],["⇔","Leftrightarrow"],
  ["¬","neg"],["∧","land"],["∨","lor"],["⊢","vdash"],["∑","sum"],["∏","prod"],["∫","int"],["±","pm"],["×","times"],["÷","div"],
  ["□","square"],["∎","blacksquare"],["√","surd"],["∂","partial"],["∇","nabla"],["·","cdot"],["⋅","cdot"],["…","ldots"],["⋯","cdots"],
  ...Array.from("αβγδεζηθικλμνξπρστυφχψω", (c,i)=>[c,"alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi pi rho sigma tau upsilon phi chi psi omega".split(" ")[i]]),
  ...Array.from("ΓΔΘΛΞΠΣΥΦΨΩ", (c,i)=>[c,"Gamma Delta Theta Lambda Xi Pi Sigma Upsilon Phi Psi Omega".split(" ")[i]]),
]);
const superDigits="⁰¹²³⁴⁵⁶⁷⁸⁹", subDigits="₀₁₂₃₄₅₆₇₈₉";
const texChars={"\\":"\\textbackslash{}","{":"\\{","}":"\\}","$":"\\$","&":"\\&","#":"\\#","%":"\\%","_":"\\_","^":"\\textasciicircum{}","~":"\\textasciitilde{}"};
function escaped(s) {
  return Array.from(s, c => texChars[c] || (symbols[c] ? "\\ensuremath{\\"+symbols[c]+"}" :
    superDigits.includes(c) ? "\\textsuperscript{"+superDigits.indexOf(c)+"}" :
    subDigits.includes(c) ? "\\textsubscript{"+subDigits.indexOf(c)+"}" : c==="−" ? "\\ensuremath{-}" : c)).join("");
}
// Only portable mathematical commands are emitted as TeX. All other input is quoted as text.
const commands = new Set(("frac dfrac tfrac sqrt binom dbinom tbinom sum prod int iint iiint oint lim limsup liminf inf sup max min gcd lcm log ln exp sin cos tan arcsin arccos det dim ker mod pmod bmod equiv cong sim simeq approx asymp propto le ge lt gt leq geq neq ne not nmid mid parallel perp pm mp cdot times div circ ast star dots ldots cdots vdots ddots forall exists nexists neg lnot land lor wedge vee implies iff to mapsto gets leftarrow rightarrow Leftarrow Rightarrow leftrightarrow Leftrightarrow longrightarrow Longrightarrow Longleftrightarrow longleftrightarrow longleftarrow Longleftarrow colon biggl biggr Biggl Biggr mathop substack hookrightarrow in notin ni subset supset subseteq supseteq cup cap setminus emptyset varnothing infty surd partial nabla mathbb mathcal mathfrak mathbf mathit mathrm mathsf mathtt boldsymbol text operatorname overline underline widehat hat tilde bar vec left right big Big bigg Bigg bigl bigr Bigl Bigr lfloor rfloor lceil rceil langle rangle lvert rvert lVert rVert vert Vert quad qquad displaystyle textstyle scriptstyle limits nolimits underbrace overbrace prime ell Re Im top bot vdash dashv triangle square qed blacksquare choose angle varphi vartheta varepsilon varrho varpi varsigma omega Omega".split(" ")).concat(Object.values(symbols).filter(v=>/^[A-Za-z]+$/.test(v))));
function portableMath(raw) {
  const t=Array.from(raw,c=>symbols[c] ? "\\"+symbols[c]+" " : c==="−" ? "-" : superDigits.includes(c) ? "^{"+superDigits.indexOf(c)+"}" : subDigits.includes(c) ? "_{"+subDigits.indexOf(c)+"}" : c).join("")
    .replace(/\\lt\b/g,"<").replace(/\\gt\b/g,">").replace(/\\lcm\b/g,"\\operatorname{lcm}").replace(/\\qed\b/g,"\\square");
  if (/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]|\^\^/.test(t)) return null;
  const stack=[];
  let alignments=0;
  for(let i=0;i<t.length;i++){
    const c=t[i];
    if(c==="\\"){
      const m=t.slice(i+1).match(/^([A-Za-z]+|.)/s);
      if(!m) return null;
      if(m[1]==="begin" || m[1]==="end"){
        const env=t.slice(i+1+m[1].length).match(/^\{(aligned|gathered|cases|[pbvBV]?matrix|smallmatrix|split)\}/);
        if(!env)return null;
        if(m[1]==="begin"){stack.push(env[1]);alignments++;}
        else{if(stack.pop()!==env[1])return null;alignments--;}
        i+=m[1].length+env[0].length;
        continue;
      }
      if(!(commands.has(m[1]) || /^[ ,;:!|{}_%&#$\\]$/.test(m[1])))return null;
      i+=m[1].length;
    }else if(c==="{")stack.push("{");
    else if(c==="}"){if(stack.pop()!=="{")return null;}
    else if("%$#".includes(c)||(c==="&"&&!alignments))return null;
  }
  return stack.length?null:t;
}
export function proofDocument(text, context) {
  const blocks=documentBlocks(text);
  const file=context.file || "Proof.lean";
  let title="Proof explanation";
  if(blocks[0]?.kind==="heading" && blocks[0].runs.every(r=>r.kind==="text") && !/^(?:theorem|statement|proof|demonstration)\.?$/i.test(blocks[0].runs[0]?.text||"")){
    title=blocks.shift().runs.map(r=>r.text).join("");
  }
  const source=file+(context.exact && context.range?" · "+context.range.replace(/ · [\d,]+ chars?$/,""):"");
  return {title,source,stem:file.replace(/\.lean$/i,"")+"-proof",blocks};
}
function texRun(r) {
  if(r.kind==="math"){
    const math=portableMath(r.text);
    if(math!==null)return r.display?"\\["+math+"\\]":"\\("+math+"\\)";
    return "\\texttt{"+escaped(r.text)+"}";
  }
  const t=escaped(r.text);
  return r.kind==="code"?"\\texttt{"+t+"}":r.kind==="bold"?"\\textbf{"+t+"}":r.kind==="italic"?"\\textit{"+t+"}":t;
}
export function proofLatex(doc) {
  const body=doc.blocks.map(b=>{
    if(b.kind==="code")return b.runs[0].text.split("\n").map(l=>"\\noindent\\texttt{"+escaped(l).replace(/ /g,"\\ ")+"}\\par").join("\n");
    const t=b.runs.map(texRun).join("");
    return b.kind==="heading"?"\\subsection*{"+t+"}":t+"\\par";
  }).join("\n\n");
  return ["% MIЯA proof explanation — UTF-8 source", "\\documentclass[11pt]{article}","\\usepackage{iftex}","\\ifPDFTeX\\usepackage[T1]{fontenc}\\usepackage[utf8]{inputenc}\\IfFileExists{lmodern.sty}{\\usepackage{lmodern}}{}\\else\\usepackage{fontspec}\\fi","\\usepackage{amsmath,amssymb}","\\usepackage[margin=1in]{geometry}","\\setlength{\\parindent}{0pt}","\\setlength{\\parskip}{0.6em}","\\begin{document}","\\section*{"+escaped(doc.title)+"}","{\\small "+escaped(doc.source)+"}\\par",body,"\\end{document}",""].join("\n");
}
const attachments = new WeakMap();
export function downloadSection(message) {
  if(attachments.has(message))return attachments.get(message);
  const {context,formats}=message.download;
  const doc=proofDocument(message.text,context);
  const section=document.createElement("div"),links=document.createElement("div"),status=document.createElement("small");
  section.className="reply-files";links.className="proof-downloads";
  status.setAttribute("role","status");section.append(links,status);attachments.set(message,section);
  if(formats.includes("tex"))addLink("tex",new Blob([proofLatex(doc)],{type:"application/x-tex;charset=utf-8"}));
  if(formats.includes("pdf"))preparePDF();
  async function preparePDF(){
    status.textContent="Preparing PDF…";
    try{
      const {proofPDF}=await import("/proof-pdf.mjs");
      const bytes=await proofPDF(doc);
      addLink("pdf",new Blob([bytes],{type:"application/pdf"}));
      status.textContent="";
    }catch{
      status.textContent="PDF could not be prepared. ";
      const retry=document.createElement("button");
      retry.type="button";retry.className="text-action";retry.textContent="Retry PDF";
      retry.onclick=preparePDF;status.append(retry);
    }
  }
  function addLink(ext,blob){
    const a=document.createElement("a"),name=doc.stem+"."+ext;
    a.textContent="Download "+name;a.download=name;
    // A data URL stays attached to this message and is collected with its conversation.
    const reader=new FileReader();
    reader.onload=()=>{
      a.href=reader.result;links.append(a);
      a.onclick=async e=>{
        if(e.button!==0||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return;
        e.preventDefault();
        if(a.getAttribute("aria-busy")==="true")return;
        a.setAttribute("aria-busy","true");
        try {
          const saved=await api("exports/save",{source:doc.stem,format:ext,content:reader.result.split(",")[1]});
          status.textContent="Saved "+saved.name+" to Downloads.";
        } catch(error) {status.textContent=error.message;}
        finally{a.removeAttribute("aria-busy");}
      };
    };
    reader.readAsDataURL(blob);
  }
  return section;
}
