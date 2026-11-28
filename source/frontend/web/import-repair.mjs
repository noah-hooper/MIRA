// Keep exact import commands from the original header, including public/meta modifiers.
// Removing comments before matching prevents examples in a doc comment from becoming fixes.
function header(text) {
  const imports=[];
  let depth=0, pos=0, insertAt=0;
  for(const line of text.split("\n")){
    let code="";
    for(let i=0;i<line.length;i++){
      const pair=line.slice(i,i+2);
      if(pair==="/-"){depth++;i++;continue;}
      if(depth){if(pair==="-/"){depth--;i++;}continue;}
      if(pair==="--")break;
      code+=line[i];
    }
    code=code.trim();
    const end=Math.min(text.length,pos+line.length+1);
    if(/^(?:(?:public|private|meta|all)\s+)*import\s+[\p{L}_]/u.test(code)){
      imports.push({key:code.replace(/\s+/g," "),text:line.trim(),from:pos,end});
    }else if(code==="module"||code==="prelude"){insertAt=end;}
    else if(code)break;
    pos=end;
  }
  return {imports,insertAt};
}

export function missingImports(original, draft) {
  if(!original || original===draft)return [];
  const old=header(original).imports, now=header(draft);
  const present=new Map(now.imports.map(x=>[x.key,x]));
  return old.flatMap((row,i)=>{
    if(present.has(row.key))return [];
    const after=old.slice(i+1).find(x=>present.has(x.key));
    const before=old.slice(0,i).reverse().find(x=>present.has(x.key));
    const at=after?present.get(after.key).from:before?present.get(before.key).end:now.imports[0]?.from??now.insertAt;
    const insert=(at && draft[at-1]!=="\n"?"\n":"")+row.text+"\n";
    return [{title:"Restore "+row.key,changes:[{from:at,to:at,insert}]}];
  });
}
