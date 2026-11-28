import subjects from "./subjects.json" with {type:"json"};
export const areaNames=new Map([["other","Unclassified"]]);
for(const area of subjects){
  areaNames.set(area.id,area.label);
  for(const topic of area.children)areaNames.set(topic.id,topic.label);
}
export function subjectTabs(host, changed) {
  function control(label){
    const wrapper=document.createElement("label"),select=document.createElement("select");
    wrapper.textContent=label+" ";wrapper.append(select);host.append(wrapper);return select;
  }
  const primary=control("Area"),topic=control("Subfield");
  primary.add(new Option("All areas",""));
  for(const row of subjects)primary.add(new Option(row.label,row.id));
  primary.add(new Option("Unclassified","other"));
  function topics(){
    topic.replaceChildren(new Option("All subfields",""));
    const list=subjects.find(s=>s.id===primary.value)?.children||[];
    for(const t of list)topic.add(new Option(t.label,t.id));
    topic.parentElement.hidden=!list.length;
  }
  primary.onchange=()=>{topics();changed();};topic.onchange=changed;topics();
  return {value:()=>topic.value||primary.value,reset:()=>{primary.value="";topics();}};
}
