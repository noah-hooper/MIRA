import {api} from "./desktop.mjs";

export function lookupRequest(reply) {
  const text = (reply || "").trim().replace(/^\x60\x60\x60(?:json)?\s*\n/i,"").replace(/\n\x60\x60\x60$/,"");
  if(!text.startsWith("{"))return null;
  try{
    const obj=JSON.parse(text);
    if(obj.kind!=="lookup" || !Array.isArray(obj.requests))return null;
    return obj.requests.slice(0,3).filter(x=>x && ["theorems","source","packages","papers","community","dependents","project_file","project_source","online"].includes(x.action) && typeof x.query==="string" && x.query.trim().length>0 && x.query.length<=512);
  }catch{return null;}
}

export async function readForAssistant(request,c,signal) {
  const {action,query}=request;
  if(action==="source"){
    const s=await api("catalog/source",{name:query},signal);
    const lines=s.code.split("\n");
    const start=Math.max(0,Math.min(lines.length-1,(Number(request.from)||s.theorem.start)-s.theorem.start));
    return {text:[s.theorem.name,"import "+s.theorem.module,s.url,"From line "+(s.theorem.start+start),lines.slice(start,start+100).join("\n").slice(0,8000)].join("\n"),matches:[s.theorem]};
  }
  if(action==="project_file"){
    if(!c.workspace?.manifest.includes(query))return {text:"This file is outside the attached project scope."};
    const result=await api("chat/file",{doc:c.doc,path:query,from:Math.max(1,Number(request.from)||1),active:c.source},signal);
    return {text:query+" · from line "+result.from+" of "+result.total+"\n"+result.text};
  }
  if(action==="project_source"){
    if(!c.online)return {text:"Reading online code needs a request to find or read the source online. Local directory metadata is available now."};
    const id=query, args={doc:c.doc,id};
    const links=await api("catalog/code-links",args,signal);
    if(!links.length)return {text:"No downloadable Lean source was found for "+id};
    const link=request.link?links.find(l=>l.url===request.link):links.length===1?links[0]:null;
    if(!link)return {text:"Choose a source using its link: "+JSON.stringify(links)};
    const {places,revision}=await api("catalog/download-source",{...args,link:link.url,research:true},signal);
    const place=places.find(p=>p.path===request.place) || places.find(p=>p.type==="file" && p.path===request.file) || (places.length===1?places[0]:null);
    const location=[id,link.url,revision].filter(Boolean).join(" · ");
    if(!place)return {text:location+"\nChoose a place by path: "+places.map(p=>p.path).slice(0,150).join("\n")};
    const read=await api("catalog/read-source",{doc:c.doc,key:place.key,path:request.file || "",from:Number(request.from)||1},signal);
    if(read.files)return {text:location+"\n"+read.total+" Lean files in "+place.path+" "+(read.toolchain||"")+"\n"+read.files.join("\n")};
    return {text:location+"\n"+(request.file||place.path)+" · from line "+read.from+" of "+read.total+"\n"+read.text};
  }
  if(action==="online"){
    if(!c.online)return {text:"Live repository search is available when the user asks for an online lookup."};
    const hits=await api("catalog/online",{query},signal);
    return {text:JSON.stringify(hits),links:hits};
  }
  const family={theorems:"",packages:"Packages",papers:"Papers",community:"Community",dependents:"Dependents"}[action];
  const r=await api("catalog/search",{doc:c.doc,query,family},signal);
  const rows=r.rows.slice(0,6);
  return {text:action+" search · "+r.total+" results\n"+JSON.stringify(rows),matches:action==="theorems"?rows:[],records:["Papers","Community"].includes(family)?rows:[],packages:["Packages","Dependents"].includes(family)?rows:[]};
}

export async function askWithLookups(ask,c,signal) {
  const seen=new Set(), readings=c.readings?[c.readings]:[];
  for(let round=0;round<4;round++){
    const result=await ask({...c,lookupFinal:round===3,readings:readings.join("\n\n")});
    const requests=lookupRequest(result.answer);
    if(!requests)return result;
    if(round===3)return {...result,answer:"The search reached its limit before the assistant produced an answer. The matching sources are available below."};
    for(const request of requests){
      const key=JSON.stringify([request.action,request.query,request.link,request.place,request.file,request.from||0]);
      if(seen.has(key))continue;
      seen.add(key);
      try{
        const found=await readForAssistant(request,c,signal);
        readings.push(found.text.slice(0,8500));
        for(const [dest,more] of [["catalogMatches",found.matches],["catalogRecords",found.records],["catalogPackages",found.packages],["onlineSources",found.links]]){
          if(more?.length)c[dest]=[...more,...(c[dest]||[])];
        }
      }catch(error){if(signal.aborted)throw error;readings.push(request.action+" lookup failed: "+error.message);}
    }
  }
}
