// Read the import header while preserving the original text and its comments.
export function leanHeader(source) {
  const modules = new Set();
  let insert = source.startsWith("\uFEFF") ? 1 : 0, depth = 0;
  for (let start = insert; start < source.length;) {
    const stop = source.indexOf("\n", start);
    const next = stop < 0 ? source.length : stop + 1;
    const line = source.slice(start, next);
    let code = "", docComment = false;
    for (let i = 0; i < line.length; i++) {
      if (line.startsWith("/-", i)) {
        if (!depth && (line[i+2] === "!" || line[i+2] === "-")) docComment = true;
        depth++; i++;
      } else if (depth && line.startsWith("-/", i)) { depth--; i++; }
      else if (!depth && line.startsWith("--", i)) break;
      else if (!depth) code += line[i];
    }
    if (docComment) break;
    const clean = code.trim();
    const imports = clean.match(/^(?:(?:public|private|meta|all)\s+)*import\s+(.+)$/u);
    if (imports) for (const mod of imports[1].split(/\s+/u)) modules.add(mod);
    else if (clean && !/^(?:module|prelude)(?:\s|$)/u.test(clean)) break;
    if (!depth && (clean || line.trim())) insert = next;
    start = next;
  }
  return {insert, modules};
}

export function theoremInsertion(source, from, to, hit) {
  const {insert, modules} = leanHeader(source);
  const prefix = !modules.has(hit.module) ? (insert && source[insert-1] !== "\n" ? "\n" : "") + "import " + hit.module + "\n" : "";
  let usage = hit.name;
  const blank = !source.trim() || !source.slice(source.lastIndexOf("\n", Math.max(0,from-1))+1,from).length &&
    !source.slice(to).split("\n")[0].trim();
  if (from === to && (blank || from < insert)) {
    from = to = Math.max(from, insert);
    const left = source.slice(0,from);
    const afterHeader = from === insert && (prefix || modules.size);
    usage = (afterHeader || left.trim() && !left.endsWith("\n") ? "\n" : "") + "#check " + hit.name;
    if (source.slice(from) && !source.slice(from).startsWith("\n")) usage += "\n";
  }
  if (prefix && from < insert && to > insert) throw Error("Select a proof expression below the import header.");
  if (prefix && insert === from) return [{from, to, insert:prefix + usage}];
  const changes = [{from,to,insert:usage}];
  if (prefix) changes.push({from:insert,to:insert,insert:prefix});
  return changes.sort((a,b)=>a.from-b.from);
}
