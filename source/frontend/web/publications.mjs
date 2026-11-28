import guides from "./published-guides.json" with {type:"json"};

const unique=new Map();
for(const [slug,guide] of Object.entries(guides)){
  if(!unique.has(guide.url))unique.set(guide.url,{...guide,repository:"https://github.com/"+slug});
}
const priority=book=>book.format==="module-docs"?0:book.format==="mil"?1:2;
export const publishedBooks=[...unique.values()].sort((a,b)=>priority(a)-priority(b)||a.title.localeCompare(b.title));

export function publishedGuide(repository = "") {
  const match = /^https:\/\/github\.com\/([\w.-]+\/[\w.-]+?)\/?$/i.exec(repository);
  return match && guides[match[1].replace(/\.git$/i,"").toLowerCase()];
}

export function publishedFile(guide, file = "") {
  if (!guide || !file.endsWith(".lean") || file.includes("\\")) return null;
  const parts = file.slice(0,-5).split("/");
  if (parts.some(p => !p || p.startsWith(".") || /[\x00-\x1f#?%]/.test(p))) return null;
  if (guide.format === "mil") {
    const m = /^MIL\/(C\d\d_[A-Za-z_]+)\/(?:solutions\/Solutions_)?S\d\d_([A-Za-z_]+)\.lean$/.exec(file);
    if (!m) return null;
    const anchor = m[2].replaceAll("_","-").toLowerCase();
    return {url:guide.url+m[1]+".html#"+anchor,label:"Book section"};
  }
  if (!guide.roots?.includes(parts[0])) return null;
  if (parts.length === 1 && !guide.base && guide.format === "verso") {
    return parts[0] === guide.roots[0] ? {url:guide.url,label:"Published page"} : null;
  }
  const docs = guide.format === "module-docs";
  const path = parts.map(p => encodeURIComponent(docs || /^[\p{L}_][\p{L}\p{M}\p{N}_']*$/u.test(p) ? p : "«"+p+"»")).join("/");
  return {url:(guide.base || guide.url)+path+(docs?".html":"/"),label:docs?"Module docs":"Published page"};
}
