import Lean

open Lean Elab Meta

namespace MiraStatement

-- Each link originates from syntax in the very buffer elaborated below.
structure BinderSource where
  name : Option Name
  term : Syntax
  deriving Inhabited

structure Header where
  name : Syntax
  binders : Array BinderSource
  result : Syntax
  written : Syntax
  tailCount : Nat

def binderSources (b : Syntax) : Array BinderSource := Id.run do
  if b.isIdent then return #[⟨some b.getId,b⟩]
  if b.getKind == ``Parser.Term.instBinder then
    let names := b[1].getArgs.filter Syntax.isIdent
    return #[⟨names[0]?.map Syntax.getId,b⟩]
  if [``Parser.Term.explicitBinder, ``Parser.Term.implicitBinder, ``Parser.Term.strictImplicitBinder].contains b.getKind then
    let names := b[1].getArgs.filter Syntax.isIdent
    return names.map fun n => ⟨some n.getId,b⟩
  return #[]

partial def splitResult (s : Syntax) (acc : Array BinderSource) : Array BinderSource × Syntax := Id.run do
  if s.getKind == ``Parser.Term.paren then return splitResult s[1] acc
  if s.getKind == ``Parser.Term.arrow then return splitResult s[2] (acc.push ⟨none,s[0]⟩)
  if s.getKind == ``Parser.Term.forall then
    return splitResult s[3] (acc ++ (s[1].getArgs.flatMap binderSources))
  return (acc,s)

def getHeader (cmd : Syntax) : Option Header := do
  let body := if cmd.getKind == ``Parser.Command.declaration then cmd[1] else cmd
  let n ← body.getArgs.find? fun s => s.getKind == ``Parser.Command.declId
  let sig ← body.getArgs.find? fun s => s.getKind == ``Parser.Command.declSig
  let before := sig[0].getArgs.flatMap binderSources
  let (bs,tail) := splitResult sig[1][1] before
  return ⟨n[0],bs,tail,sig[1][1],bs.size-before.size⟩

-- A mutual block contains several declarations with distinct source extents.
partial def declarationNodes (cmd : Syntax) : Array Syntax :=
  if (getHeader cmd).isSome then #[cmd] else cmd.getArgs.flatMap declarationNodes

def syntaxRange (map : FileMap) (s : Syntax) : Json :=
  match s.getRange? with
  | some r => toJson (map.utf8RangeToLspRange r)
  | none => Json.null

def pp (e : Expr) : MetaM String := do return (← ppExpr e).pretty 120

-- Only recognized logical constants receive natural-language connective labels.
-- The full expression is always retained, including any nested operation.
def describe (e : Expr) : MetaM Json := do
  let exact ← pp e
  if let .forallE n t body bi := e then
    return ← withLocalDecl n bi t fun x => do
      let condition ← isProp t
      let kind := if condition && !body.hasLooseBVars then "if" else "forall"
      return Json.mkObj [("exact",toJson exact),("kind",toJson kind),("var",toJson (← pp x)),("domain",toJson (← pp t)),("rhs",toJson (← pp (body.instantiate1 x)))]
  if e.isProp then return Json.mkObj [("exact",toJson exact),("kind","propType")]
  let args := e.getAppArgs
  let op := e.getAppFn.constName?.getD .anonymous
  for (typeName,kind) in [(``Nat,"natType"),(``Int,"intType")] do
    if op == typeName && args.isEmpty then return Json.mkObj [("exact",toJson exact),("kind",toJson kind)]
  let binary := [( ``Eq,"eq"),(``Ne,"ne"),(``LT.lt,"lt"),(``LE.le,"le"),(``And,"and"),(``Or,"or"),(``Iff,"iff")]
  if let some (_,kind) := binary.find? (·.1 == op) then
    if args.size ≥ 2 then
      return Json.mkObj [("exact",toJson exact),("kind",toJson kind),("lhs",toJson (← pp args[args.size-2]!)),("rhs",toJson (← pp args.back!))]
  if op == ``Not && args.size==1 then
    return Json.mkObj [("exact",toJson exact),("kind","not"),("rhs",toJson (← pp args.back!))]
  if op == ``Exists && args.size==2 then
    if let .lam n t body bi := args.back! then
      return ← withLocalDecl n bi t fun x => do
        return Json.mkObj [("exact",toJson exact),("kind","exists"),("var",toJson (← pp x)),("domain",toJson (← pp t)),("rhs",toJson (← pp (body.instantiate1 x)))]
  return Json.mkObj [("exact",toJson exact)]

def inspectType (ci : ConstantInfo) (h : Header) (map : FileMap) (writtenArity? : Option Nat) : MetaM Json := do
  let full ← pp ci.type
  forallTelescope ci.type fun xs result => do
    let mut rows := #[]
    -- The elaborator records the type expression to the right of the colon.
    -- Its forall depth separates section variables and explicit arguments from
    -- quantifiers inside the author's conclusion, even for custom notation.
    let before := h.binders.size - h.tailCount
    let tail := writtenArity?.getD h.tailCount
    let cutoff := xs.size - tail
    let shift := cutoff - before
    let mut aligned := cutoff ≥ before && xs.size ≥ tail && tail ≥ h.tailCount
    if writtenArity?.isNone && shift != 0 then aligned := false
    for i in [:h.binders.size] do
      if let some named := h.binders[i]!.name then
        if let some x := xs[shift+i]? then
          if (← x.fvarId!.getDecl).userName.eraseMacroScopes != named.eraseMacroScopes then aligned := false
    for i in [:xs.size] do
      let x := xs[i]!
      let d ← x.fvarId!.getDecl
      let t ← inferType x
      let prop ← isProp t
      let kind : String := if d.binderInfo.isInstImplicit then "instance" else if prop then "hypothesis" else "parameter"
      let anchor := if aligned && i≥shift then (h.binders[i-shift]?).map fun b => syntaxRange map b.term else none
      let label ← pp x
      rows := rows.push <| Json.mkObj [("role",toJson kind),("name",toJson label),("implicit",toJson (d.binderInfo.isImplicit || d.binderInfo.isStrictImplicit)),("expr",← describe t),("span",anchor.getD .null)]
    let resultRange := if aligned && tail == h.tailCount then syntaxRange map h.result else Json.null
    rows := rows.push <| Json.mkObj [("role","conclusion"),("expr",← describe result),("span",resultRange)]
    let shown ← if aligned then forallBoundedTelescope ci.type (some cutoff) fun _ expr => do
        return (rows.extract 0 cutoff).push <| Json.mkObj [("role","conclusion"),("expr",← describe expr),("span",syntaxRange map h.written)]
      else pure #[Json.mkObj [("role","conclusion"),("expr",← describe ci.type),("span",Json.null)]]
    return Json.mkObj [("name",toJson (privateToUserName ci.name).toString),("full",toJson full),("rows",Json.arr shown),("application",if shown.size != rows.size then Json.arr rows else Json.arr #[])]

abbrev TermKey := Nat × Nat × Name
def key? (s : Syntax) : Option TermKey := do
  let r ← s.getRange?
  return (r.start.byteIdx, r.stop.byteIdx, s.getKind)


def admissionOrigin (ci : ConstantInfo) : MetaM String := do
  let env ← getEnv
  let refs := ci.getUsedConstantsAsSet
  if refs.contains ``sorryAx then return "Direct use of sorryAx in " ++ ci.name.toString
  for name in refs.toArray.qsort Name.lt do
    if (← collectAxioms name).contains ``sorryAx then
      let mod := (env.getModuleIdxFor? name).map fun i => env.header.moduleNames[i.toNat]!
      let place := mod.map (fun m => " from " ++ m.toString) |>.getD ""
      let range ← findDeclarationRanges? name
      let line := range.map (fun r => ", line " ++ toString r.selectionRange.pos.line) |>.getD ""
      return "Depends on sorryAx via " ++ (privateToUserName name).toString ++ place ++ line
  return "Lean reports a transitive dependency on sorryAx"

end MiraStatement

unsafe def main (args : List String) : IO UInt32 := do
  let [path,mod,marker] := args | return 1
  enableInitializersExecution
  initSearchPath (← findSysroot)
  let input ← (← IO.getStdin).readToEnd
  let ictx := Parser.mkInputContext input path
  let (header,ps,msgs) ← Parser.parseHeader ictx
  let opts := ({} : Options).setBool `Elab.async false
  let (env,msgs) ← processHeader header opts msgs ictx (leakEnv := true) (mainModule := mod.toName)
  let init := {(Command.mkState env msgs opts) with infoState.enabled := true}
  let s ← IO.processCommands ictx ps init
  if s.commandState.messages.hasErrors then
    IO.println (marker ++ "{\"error\":\"Lean could not elaborate this draft for statement inspection.\"}")
    return 0
  let map := ictx.fileMap
  let env := s.commandState.env
  let declarations := s.commands.flatMap MiraStatement.declarationNodes
  let mut wanted : Std.HashSet MiraStatement.TermKey := {}
  for cmd in declarations do
    if let some h := MiraStatement.getHeader cmd then
      if let some k := MiraStatement.key? h.written then wanted := wanted.insert k
  let arities ← IO.mkRef ({} : Std.HashMap MiraStatement.TermKey Nat)
  for tree in s.commandState.infoState.substituteLazy.get.trees do
    tree.visitM' (postNode := fun ctx info _ => do
      let .ofTermInfo t := info | return
      let some k := MiraStatement.key? t.stx | return
      if !wanted.contains k then return
      let n? ← t.runMetaM ctx do
        let expr ← instantiateMVars t.expr
        if !(← isProp expr) then return none
        forallTelescope expr fun xs _ => pure (some xs.size)
      if let some n := n? then arities.modify (·.insert k n))
  let counts ← arities.get
  let inspectAll : MetaM Json := do
    let mut byPos : Std.HashMap (Nat × Nat) ConstantInfo := {}
    for (n,c) in env.constants.map₂.toList do
      if c matches .thmInfo .. then
        if let some loc ← findDeclarationRanges? n then
          let key := (loc.selectionRange.pos.line,loc.selectionRange.charUtf16)
          if !byPos.contains key || !n.isInternal then byPos := byPos.insert key c
    let mut out := #[]
    for cmd in declarations do
      let some h := MiraStatement.getHeader cmd | continue
      let some pos := h.name.getPos? | continue
      let p := map.utf8PosToLspPos pos
      let some ci := byPos.get? (p.line+1,p.character) | continue
      let user := (privateToUserName ci.name).toString
      let n := h.name.getId.eraseMacroScopes.toString
      if !(user == n || user.endsWith ("."++n) || n=="_root_."++user) then continue
      let item ← MiraStatement.inspectType ci h map ((MiraStatement.key? h.written).bind fun k => counts[k]?)
      let depends ← collectAxioms ci.name
      let item := item.setObjVal! "proofState" (toJson (if depends.contains ``sorryAx then "unfinished" else "checked"))
      let item ← if depends.contains ``sorryAx then do
        pure <| item.setObjVal! "proofOrigin" (toJson (← MiraStatement.admissionOrigin ci))
        else pure item
      out := out.push <| item.setObjVal! "span" (MiraStatement.syntaxRange map cmd) |>.setObjVal! "nameSpan" (MiraStatement.syntaxRange map h.name)
    return Json.arr out
  let (items,_,_) ← inspectAll.toIO {fileName:=path,fileMap:=map,options:=opts} {env}
  IO.println (marker ++ items.compress)
  return 0
