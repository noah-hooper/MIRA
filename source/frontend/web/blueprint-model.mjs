const heading=/^#doc\s*\(\s*(?:Verso\.Genre\.)?Manual\s*\)\s*"([^"]*)"\s*=>[^\n]*$/m;
const block=/^(:{3,})\s*(theorem|lemma|definition|proof|axiom|corollary|example|lemma_|theorem_|group|author|source_document)\s+"([^"]+)"(.*)$/;
export function blueprintModel(source){
  const head=heading.exec(source),start=head?head.index+head[0].length:0;
  const sections=[],includes=[];
  const lines=[...source.slice(start).matchAll(/[^\n]+|\n/g)];
  let active=null,code="",meta=false;
  for(const item of lines){
    const line=item[0];if(line==="\n")continue;
    const at=start+item.index,trim=line.trim();
    const fence=/^(\x60{3,}|~{3,})/.exec(trim)?.[1];
    if(fence){if(!code)code=fence;else if(trim===fence&&fence[0]===code[0]&&fence.length>=code.length)code="";continue;}
    if(code)continue;
    if(trim==="%%%"){meta=!meta;if(!meta&&active)active.from=at+line.length+1;continue;}
    if(meta)continue;
    if(active){if(trim===active.delimiter){active.to=Math.max(active.from,at-1);active.end=at+line.length;active=null;}continue;}
    const inc=/^\{include\s+\d+\s+([\w.']+)\}/.exec(trim);if(inc)includes.push({module:inc[1],at,end:at+line.length});
    const h=/^(#{1,6})\s+(.+)$/.exec(line);
    if(h){sections.push({kind:"section",id:h[2],key:"section:"+h[2]+":"+sections.filter(s=>s.kind==="section"&&s.id===h[2]).length,
      start:at,from:at+line.length+1,to:source.length,end:source.length});continue;}
    const m=block.exec(line);
    if(m){
      active={kind:m[2],id:m[3],key:m[2]+":"+m[3],decl:/\blean\s*:=\s*"([^"]+)"/.exec(m[4])?.[1]||"",delimiter:m[1],start:at,from:at+line.length+1,to:source.length,end:source.length};
      sections.push(active);
    }
  }
  for(const [i,part] of sections.entries())if(part.kind==="section"){part.end=sections[i+1]?.start??source.length;part.to=Math.max(part.from,part.end);}
  return {title:head?.[1]||"Blueprint",start,sections,includes};
}
export function blueprintMarkdown(text){
  return text.replace(/\$\$\x60([^\x60]+)\x60/g,(_,s)=>"\n$$\n"+s+"\n$$\n")
    .replace(/\$\x60([^\x60]+)\x60/g,(_,s)=>"$"+s+"$")
    .replace(/\{uses\s+"([^"]+)"\}\[([^\]]*)\]/g,(_,s,t)=>t||"\x60"+s+"\x60");
}
export function relativeSource(from,to){
  const base=from.split("/").slice(0,-1),parts=to.split("/");
  while(base.length&&parts.length&&base[0]===parts[0]){base.shift();parts.shift();}
  return [...base.map(()=>".."),...parts].map(v=>v===".."?v:encodeURIComponent(v)).join("/");
}
export function sourceReference(chapter,href){
  const match=/^([^:#?]+)#L([1-9]\d*)$/.exec(href);if(!match)return null;
  const base=chapter.split("/").slice(0,-1);
  for(const part of match[1].split("/")){
    if(part===".."){if(!base.length)return null;base.pop();}
    else if(part&&part!=="."){let decoded;try{decoded=decodeURIComponent(part);}catch{return null;}
      if(/[\\/:]/.test(decoded)||decoded===".."||decoded===".")return null;base.push(decoded);}
  }
  return base.at(-1)?.endsWith(".lean")?{path:base.join("/"),line:Number(match[2])}:null;
}
export function noteSection(note,chapter,source){
  // Notebook formulas use Markdown delimiters. Verso uses a code span for the math payload.
  let fence="";
  const prose=note.text.split("\n").map(line=>{
    const m=/^\s*(\x60{3,}|~{3,})/.exec(line);
    if(m){fence=fence&&m[1][0]===fence[0]&&m[1].length>=fence.length?"":fence||m[1];return line;}
    if(fence)return line;
    return line.replace(/(?<!\$)\$(?![\x60$])([^$\n]+?)\$(?!\$)/g,(_,s)=>"$\x60"+s+"\x60");
  }).join("\n").replace(/^\$\$\n([\s\S]*?)\n\$\$$/gm,(_,s)=>"$$\x60"+s.trim()+"\x60");
  const links=(note.links||[]).map(l=>"["+l.name+(l.uses?" uses "+l.uses:"")+" · L"+l.line+"]("+relativeSource(chapter,l.path)+"#L"+l.line+")");
  const title=note.title.replace(/[\r\n]+/g," ").trim()||"Notebook entry";
  const heading=/^\s*#{1,6}[ \t]+([^\n]+?)[ \t]*(?:\n|$)/.exec(prose);
  const passage=heading?.[1].trim()===title?prose.slice(heading[0].length).trimStart():prose;
  const body=[passage,...links].filter(Boolean).join("\n\n");
  return {id:title,source:source.trimEnd()+"\n\n# "+title+"\n\n"+body+"\n"};
}
