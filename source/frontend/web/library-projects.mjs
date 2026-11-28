// Reading entry points can accompany ordinary catalog records and repository search results.
const guides = [
  {slug:"ImperialCollegeLondon/FLT",title:"Fermat’s Last Theorem",aliases:["Fermat","FLT","Fermats last theorem"],description:"Imperial College’s ongoing formalization. Begin with the statement for positive integers.",module:"FermatsLastTheorem",revision:"019805815d7da565ed1e9f427b6fbd0cbc9d00d3",guide:["Blueprint","https://imperialcollegelondon.github.io/FLT/blueprint/"]},
  {slug:"leanprover-community/flt-regular",title:"Fermat’s Last Theorem for regular primes",aliases:["Fermat","FLT regular","regular primes"],description:"Read the formalization for regular primes.",module:"FltRegular.FltRegular",revision:"44c57d474ca2929edfa522baa5d3eedbfa9b3a8d",guide:["Blueprint","https://leanprover-community.github.io/flt-regular/blueprint/"]},
  {slug:"Verified-zkEVM/ArkLib",title:"ArkLib",aliases:["arguments of knowledge","SNARK","cryptography"],description:"Formalized arguments of knowledge. Begin with the messages in the sumcheck protocol.",module:"ArkLib.ProofSystem.Sumcheck.Message.Basic",revision:"51a35e417c2ebbace76e4fff746d3f521bf1f812",guide:["Blueprint","https://verified-zkevm.github.io/ArkLib/blueprint/"]},
  {slug:"TauCetiProject/TauCeti",title:"Tau Ceti",aliases:["TauCeti","Tau Ceti Roadmap"],description:"A mathematical library downstream of Mathlib. Start with Jordan’s theorem for permutation groups, or explore the project roadmap.",module:"TauCeti.GroupTheory.Perm.Jordan",revision:"f8d14463441316af7d3ef8f796eb621076596458",guide:["Roadmap","https://github.com/TauCetiProject/TauCetiRoadmap"]},
  {slug:"verse-lab/veil",title:"Veil",aliases:["distributed protocols","FloodSet"],description:"Explore the FloodSet protocol and its invariants.",module:"Examples.Demo.FloodSet.FloodSet",revision:"46243794e012ce4cc2b1b9ed330b77459338a687",guide:["Protocol examples","https://github.com/verse-lab/veil/tree/main/Examples"]},
  {slug:"cedar-policy/cedar-spec",title:"Cedar",aliases:["AWS Cedar","Cedar policy"],description:"Read the Lean specification of the Cedar authorization algorithm.",module:"cedar-lean.Cedar.Spec.Authorizer",revision:"0e8c45ca4e920ebe78b6bc705263a0b56467bb66"},
  {slug:"AeneasVerif/icfp-tutorial",title:"Aeneas",aliases:["Rust verification","Aeneas tutorial"],description:"Follow the worked Lean tutorial for verifying Rust programs with Aeneas.",module:"Tutorial.Tutorial",revision:"806615d0fb470c96ed723ee17aaaac866bdecb51",guide:["Tutorial materials","https://github.com/AeneasVerif/icfp-tutorial"]},
  {slug:"leanprover-community/mathlib4",title:"Mathlib",aliases:["mathlib4","math library"],description:"Browse the Lean mathematics library. Start with prime numbers in the natural numbers.",module:"Mathlib.Data.Nat.Prime.Basic",guide:["Library documentation","https://leanprover-community.github.io/mathlib4_docs/"]},
  ...[["grh","Readable",5],["grh-compact","Compact",4]].map(([edition,label,line])=>({slug:"lsernau/grh-lean",edition,title:"Riemann Hypothesis · "+label+" edition",aliases:["Riemann","Riemann zeta","GRH","Generalized Riemann Hypothesis","Luke Sernau",label],description:edition==="grh"?"Luke Sernau’s annotated Lean edition with a guide to the mathematical argument.":"The shorter Lean source for the same five headline theorems.",module:"Main",line,revision:"72fead102f663d5c7a407964a13dc0cf9d977207",guide:["Edition on GitHub","https://github.com/lsernau/grh-lean/tree/72fead102f663d5c7a407964a13dc0cf9d977207/"+edition]})),
  {slug:"1337isnot1337/riemann-hypothesis-solved",title:"Riemann Hypothesis · Original edition",aliases:["Riemann","Riemann zeta"],description:"Open the project's main statement and follow the Lean declarations it uses.",module:"Main",line:4}
].map(g=>({...g,repository:"https://github.com/"+g.slug}));
const key = url => (url||"").replace(/\/$/,"").toLowerCase();
const normalized = value => value.normalize("NFKD").toLowerCase().replace(/[’']/g,"").replace(/[^a-z0-9]+/g," ").trim();
export function guideFor(item) {
  const repo = key(item.repository||item.code);
  return guides.find(g=>key(g.repository)===repo&&(!item.edition||g.edition===item.edition));
}
export function projectMatches(query, packages) {
  const term = normalized(query);
  if (term.length < 2) return [];
  const words = term.split(" "), found = new Map();
  const isMatch = s => words.every(w=>normalized(s).includes(w));
  for(const guide of guides){
    if(![guide.title,guide.slug,...guide.aliases].some(isMatch)) continue;
    found.set(key(guide.repository)+(guide.edition==="grh-compact"?"#compact":""),{...guide,name:guide.slug.split("/")[1],owner:guide.slug.split("/")[0]});
  }
  for (const item of packages) {
    const id = key(item.repository);
    if(!id || found.has(id) || !isMatch(item.owner+"/"+item.name)) continue;
    // A package for the companion roadmap is available from the Tau Ceti result.
    if(id.endsWith("/taucetiproject/taucetiroadmap") && found.has("https://github.com/taucetiproject/tauceti")) continue;
    const guide = guideFor(item);
    found.set(id,{...item,...guide,title:guide?.title||item.name,revision:item.revision||guide?.revision});
    if(found.size>=6)break;
  }
  return [...found.values()];
}
