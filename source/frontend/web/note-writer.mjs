import {EditorState} from "@codemirror/state";
import {Decoration, EditorView, ViewPlugin, keymap, placeholder} from "@codemirror/view";
import {defaultKeymap, history, historyKeymap} from "@codemirror/commands";

function blockLines(view){
  const doc=view.state.doc, ranges=[];
  let fence="";
  for(let n=1;n<=doc.lines;n++){
    const line=doc.line(n),match=/^\s*(\x60{3,}|~{3,})(.*)$/.exec(line.text);
    const closes=fence && match && match[1][0]===fence[0] && match[1].length>=fence.length && !match[2].trim();
    const opens=!fence && match && match[2].trim()==="lean";
    if(opens || closes){
      const active=view.state.selection.main.head;
      const editing=active>=line.from&&active<=line.to;
      ranges.push(Decoration.line({class:editing?"nb-fence-edit":"nb-fence"}).range(line.from));
      fence=opens?match[1]:"";
    }else if(fence)ranges.push(Decoration.line({class:"nb-code-line"}).range(line.from));
  }
  return Decoration.set(ranges);
}
export function noteWriter(parent,change,symbols){
  let syncing=false;
  const blocks=ViewPlugin.fromClass(class{
    constructor(view){this.decorations=blockLines(view);}
    update(update){if(update.docChanged||update.selectionSet)this.decorations=blockLines(update.view);}
  },{decorations:p=>p.decorations});
  function state(doc){
    return EditorState.create({doc,extensions:[history(),EditorView.lineWrapping,blocks,
      placeholder("Write an idea, work through a calculation, or paste a proof."),
      EditorView.contentAttributes.of({"aria-label":"Note body",spellcheck:"false"}),
      keymap.of([{key:"Tab",run(view){
        const s=view.state.selection.main;if(!s.empty)return false;
        const m=/\\([^\s\\]+)$/.exec(view.state.sliceDoc(Math.max(0,s.head-70),s.head));
        if(!m||!Object.hasOwn(symbols,m[1]))return false;
        const raw=symbols[m[1]],value=raw.replace("$CURSOR","");
        const pos=raw.indexOf("$CURSOR"),from=s.head-m[0].length;
        view.dispatch({changes:{from,to:s.head,insert:value},selection:{anchor:from+(pos<0?value.length:pos)}});return true;
      }},...defaultKeymap,...historyKeymap]),
      EditorView.updateListener.of(u=>{if(!syncing && u.docChanged)change(u.state.doc.toString());})]});
  }
  const view=new EditorView({state:state(""),parent});
  return {selection(){const s=view.state.selection.main;return {from:s.from,to:s.to,text:view.state.sliceDoc(s.from,s.to)};},set(text){syncing=true;try{view.setState(state(text));}finally{syncing=false;}},focus:()=>view.focus(),
    insert(before,after,fallback){const s=view.state.selection.main,body=view.state.sliceDoc(s.from,s.to)||fallback;
      view.dispatch({changes:{from:s.from,to:s.to,insert:before+body+after},selection:{anchor:s.from+before.length,head:s.from+before.length+body.length},scrollIntoView:true});view.focus();}};
}
