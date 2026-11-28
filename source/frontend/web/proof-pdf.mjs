import {
  PDFDocument, PDFHexString, PDFName, PDFOperator, StandardFonts, TextRenderingMode,
  beginText, endText, popGraphicsState, pushGraphicsState, rgb, setFontAndSize,
  setTextMatrix, setTextRenderingMode, showText
} from "./vendor/pdf-lib/pdf-lib.mjs";

const ink=rgb(.12,.18,.15), muted=rgb(.32,.39,.34);
const paper=[595.28,841.89], margin=56, usable=paper[0]-margin*2;
const bodySize=12;

// Keep both a typeset image and a searchable representation of a formula.
function copyMath(formula, root) {
  const row=root.querySelector("semantics")?.firstElementChild;
  if (!row || row.querySelector("mfrac, msqrt, mroot, msup, msub, msubsup, mtable, munder, mover, munderover")) return formula;
  return Array.from(row.querySelectorAll("mi, mn, mo, mtext"), node=>node.textContent).join(" ") || row.textContent || formula;
}

async function mathPicture(formula,display) {
  const wrapper=document.createElement("span"),formulaSpan=document.createElement("span"),baseline=document.createElement("span");
  wrapper.style.cssText="position:fixed;left:-20000px;top:0;display:inline-block;white-space:nowrap;line-height:normal;font:24px serif;color:#1e2e26;pointer-events:none";
  baseline.style.cssText="display:inline-block;width:0;height:0;vertical-align:baseline";
  wrapper.append(formulaSpan,baseline);document.body.append(wrapper);
  try {
    window.katex.render(formula,formulaSpan,{throwOnError:true,trust:false,maxExpand:200,maxSize:12,output:"htmlAndMathml",displayMode:display});
    if(display){const block=wrapper.querySelector(".katex-display");if(block)block.style.cssText="display:inline-block;margin:0";}
    void wrapper.offsetWidth;
    await document.fonts.ready;
    const box=wrapper.getBoundingClientRect();
    const scale=Math.min(3,3000/Math.max(1,box.width),1600/Math.max(1,box.height));
    const canvas=document.createElement("canvas"),pad=2;
    canvas.width=Math.ceil((box.width+2*pad)*scale);canvas.height=Math.ceil((box.height+2*pad)*scale);
    const ctx=canvas.getContext("2d");
    ctx.scale(scale,scale);ctx.translate(pad-box.left,pad-box.top);ctx.fillStyle="#1e2e26";
    const html=formulaSpan.querySelector(".katex-html");
    const walker=document.createTreeWalker(html,NodeFilter.SHOW_TEXT);
    for(let node=walker.nextNode();node;node=walker.nextNode()){
      const value=node.data.replace(/\u200b/g,""),el=node.parentElement;
      if(!value.trim()||el.closest("svg")||getComputedStyle(el).visibility==="hidden")continue;
      const style=getComputedStyle(el),range=document.createRange();
      range.selectNodeContents(node);const rect=range.getBoundingClientRect();
      if(!rect.width||!rect.height)continue;
      ctx.font=[style.fontStyle,style.fontWeight,style.fontSize,style.fontFamily].join(" ");
      const metrics=ctx.measureText(value);
      const a=metrics.fontBoundingBoxAscent??metrics.actualBoundingBoxAscent,d=metrics.fontBoundingBoxDescent??metrics.actualBoundingBoxDescent;
      ctx.fillText(value,rect.left,rect.top+(rect.height-a-d)/2+a);
    }
    for(const el of html.querySelectorAll("span, svg")){
      const rect=el.getBoundingClientRect(),cs=getComputedStyle(el);
      if(!rect.width||cs.visibility==="hidden")continue;
      for(const edge of ["Top","Bottom"]){
        const h=parseFloat(cs["border"+edge+"Width"]);
        if(h&&cs["border"+edge+"Style"]!=="none")ctx.fillRect(rect.left,edge==="Top"?rect.top:rect.bottom-h,rect.width,h);
      }
      if(el.localName!=="svg"||!rect.height)continue;
      const svg=el.cloneNode(true);svg.setAttribute("xmlns","http://www.w3.org/2000/svg");
      svg.setAttribute("width",String(rect.width));svg.setAttribute("height",String(rect.height));svg.setAttribute("fill","#1e2e26");svg.style.color="#1e2e26";
      const img=new Image();img.src="data:image/svg+xml;charset=utf-8,"+encodeURIComponent(new XMLSerializer().serializeToString(svg));
      await img.decode();ctx.drawImage(img,rect.left,rect.top,rect.width,rect.height);
    }
    const ratio=bodySize/24;
    return {png:canvas.toDataURL("image/png"),copy:copyMath(formula,formulaSpan),width:(box.width+pad*2)*ratio,
      height:(box.height+pad*2)*ratio,ascent:(baseline.getBoundingClientRect().top-box.top+pad)*ratio};
  }finally{wrapper.remove();}
}

function unicodePicture(word,size,bold,mono){
  const canvas=document.createElement("canvas"),ctx=canvas.getContext("2d"),scale=3;
  const css=(bold?"bold ":"")+(size*scale)+"px "+(mono?"monospace":"serif");
  ctx.font=css;const w=ctx.measureText(word).width;
  canvas.width=Math.max(1,Math.ceil(w+4));canvas.height=Math.ceil(size*1.6*scale);
  ctx.font=css;ctx.fillStyle="#1e2e26";ctx.fillText(word,1,size*1.12*scale);
  return {png:canvas.toDataURL("image/png"),copy:word,width:canvas.width/scale,height:canvas.height/scale,ascent:size*1.12};
}

export async function proofPDF(doc){
  const pdf=await PDFDocument.create();pdf.setTitle(doc.title);pdf.setCreator("MIЯA");
  const [regular,bold,mono,italic]=await Promise.all([StandardFonts.TimesRoman,StandardFonts.TimesRomanBold,StandardFonts.Courier,StandardFonts.TimesRomanItalic].map(f=>pdf.embedFont(f)));
  let page,copyFont,y,row=[],width=0;
  const cache=new Map();
  function newPage(){
    page=pdf.addPage(paper);
    copyFont=page.node.newFontDictionary("CopyMath",regular.ref);
    y=paper[1]-margin;
  }
  function gap(v){y-=v;}
  function flush(){
    if(!row.length)return;
    const a=Math.max(...row.map(c=>c.ascent)),d=Math.max(...row.map(c=>c.height-c.ascent));
    if(y-a-d<margin)newPage();
    const base=y-a;let x=margin;
    for(const c of row){
      if(c.image){
        const properties=pdf.context.obj({ActualText:PDFHexString.fromText(c.copy)});
        page.pushOperators(pushGraphicsState(),beginText(),setFontAndSize(copyFont,bodySize),
          setTextRenderingMode(TextRenderingMode.Invisible),
          setTextMatrix(c.w/regular.widthOfTextAtSize("x",bodySize),0,0,1,x,base),
          PDFOperator.of("BDC",[PDFName.of("Span"),properties]),showText(regular.encodeText("x")),
          PDFOperator.of("EMC"),endText(),popGraphicsState());
        page.drawImage(c.image,{x,y:base-(c.height-c.ascent),width:c.w,height:c.height});
      }
      else if(c.text.trim())page.drawText(c.text,{x,y:base,size:c.size,font:c.font,color:c.color||ink});
      x+=c.w;
    }
    y-=a+d+3;row=[];width=0;
  }
  function add(c){
    if(c.space&&!row.length)return;
    if(width+c.w>usable&&row.length){flush();if(c.space)return;}
    row.push(c);width+=c.w;
  }
  async function picture(key,get){
    if(!cache.has(key)){
      const pic=await get(),image=await pdf.embedPng(pic.png);
      const fit=Math.min(1,usable/pic.width,(paper[1]-2*margin)/pic.height);
      cache.set(key,{image,copy:pic.copy,w:pic.width*fit,height:pic.height*fit,ascent:pic.ascent*fit});
    }
    return cache.get(key);
  }
  async function word(t,f,size,color){
    let w;
    try{w=f.widthOfTextAtSize(t,size);}
    catch{
      const render=()=>unicodePicture(t,size,f===bold,f===mono);
      const c=await picture([f.name,size,t].join("/"),render);add(c);return;
    }
    if(w>usable && t.length>1){for(const ch of t)await word(ch,f,size,color);return;}
    add({text:t,w,font:f,size,ascent:size*.82,height:size*1.14,color,space:/^\s+$/.test(t)});
  }
  async function plain(t,f,size,color){
    for(const w of t.split(/(\s+)/u)){
      if(!w)continue;
      if(w.includes("\n")){flush();continue;}
      await word(w,f,size,color);
    }
  }
  newPage();
  await plain(doc.title,bold,23,ink);flush();gap(5);
  await plain(doc.source,regular,10,muted);flush();gap(18);
  for(const b of doc.blocks){
    if(b.kind==="heading")gap(5);
    for(const r of b.runs){
      const f=b.kind==="heading"||r.kind==="bold"?bold:r.kind==="code"?mono:r.kind==="italic"?italic:regular;
      const size=b.kind==="heading"?15:r.kind==="code"?10:bodySize;
      if(r.kind!=="math"){await plain(r.text,f,size,ink);continue;}
      if(r.display)flush();
      try{add(await picture("math/"+r.display+"/"+r.text,()=>mathPicture(r.text,r.display)));}
      catch{await plain(r.text,mono,10,ink);}
      if(r.display)flush();
    }
    flush();gap(b.kind==="heading"?4:8);
  }
  const pages=pdf.getPages();
  pages.forEach((p,i)=>{
    p.drawLine({start:{x:margin,y:41},end:{x:paper[0]-margin,y:41},thickness:.5,color:rgb(.82,.84,.82)});
    p.drawText(String(i+1)+" / "+pages.length,{x:paper[0]-margin-30,y:28,size:9,font:regular,color:muted});
  });
  return pdf.save();
}
