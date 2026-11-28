import {publishedBooks} from "./publications.mjs";

const sections={browse:"browse-proofs",books:"catalog-books",updates:"manage-repos",bookmarks:"catalog-bookmarks"};
export function selectLibrarySection(el,section){
  const dialog=el("proof-browser");
  dialog.dataset.section=section;
  for(const [name,id] of Object.entries(sections))el(id).setAttribute("aria-pressed",String(name===section));
  for(const [name,id] of [["books","book-manager"],["updates","repo-manager"],["bookmarks","bookmark-manager"]])el(id).hidden=name!==section;
  document.dispatchEvent(new Event("page-context"));
}

export function mountBooks({el,make,openPublication}){
  const dialog=el("proof-browser"),list=el("book-list"),search=el("book-filter");
  function paint(){
    const query=search.value.trim().toLowerCase();
    const books=publishedBooks.filter(b=>[b.title,b.label,b.repository].join(" ").toLowerCase().includes(query));
    list.replaceChildren();
    for(const book of books){
      const row=make("div",null,"source-row"),info=make("div",null,"source-info");
      info.append(make("h3",book.title),make("small",book.label+" · "+book.repository.split("/").slice(-2).join("/")));
      const go=make("button","Open in Verso Preview");
      go.type="button";go.setAttribute("aria-label","Open "+book.title+" in Verso Preview");
      go.onclick=()=>{dialog.close();openPublication({repository:book.repository,openBook:true,backLabel:"Back to books",restore:()=>open(book.url)});};
      go.dataset.url=book.url;
      row.append(info,go);list.append(row);
    }
    if(!books.length)list.append(make("p","No matching books or documentation.","subtle"));
  }
  function open(returnTo){
    el("tools-menu").open=false;
    selectLibrarySection(el,"books");if(!dialog.open)dialog.showModal();
    paint();
    const previous=[...list.querySelectorAll("button")].find(b=>b.dataset.url===returnTo);
    (previous || search).focus();
  }
  search.oninput=paint;
  el("catalog-books").onclick=()=>open();
  el("menu-books").onclick=()=>open();
}
