import Lean

open Lean Elab Meta

private def kindOf : ConstantInfo → String
  | .thmInfo _ => "theorem"
  | .axiomInfo _ => "axiom"
  | .opaqueInfo _ => "opaque"
  | .inductInfo _ => "inductive"
  | .ctorInfo _ => "constructor"
  | _ => "definition"

unsafe def main (args : List String) : IO UInt32 := do
  let [path, mod, marker] := args | return 1
  enableInitializersExecution
  initSearchPath (← findSysroot)
  let input ← (← IO.getStdin).readToEnd
  let ictx := Parser.mkInputContext input path
  let (header, ps, msgs) ← Parser.parseHeader ictx
  let opts := ({} : Options).setBool `Elab.async false
  let (env,msgs) ← processHeader header opts msgs ictx (leakEnv := true) (mainModule := mod.toName)
  let s ← IO.processCommands ictx ps (Command.mkState env msgs opts)
  if s.commandState.messages.hasErrors then return 2
  let env := s.commandState.env
  let inspect : MetaM Json := do
    let mut rows := #[]
    for (n, ci) in env.constants.map₂.toList do
      if n.isInternal || n.isImplementationDetail then continue
      let some loc ← findDeclarationRanges? n | continue
      let dependencies (expr : Expr) := expr.getUsedConstants.filterMap fun nm => Id.run do
        let some c := env.find? nm | return none
        let m := (env.getModuleIdxFor? nm).map (fun i => env.header.moduleNames[i.toNat]!.toString) |>.getD mod
        return some <| Json.mkObj [("name",toJson (privateToUserName nm).toString),("module",toJson m),("kind",toJson (kindOf c))]
      let body := ci.value? (allowOpaque := true)
      let proofState ← if ci matches .thmInfo .. then do
            pure (if (← collectAxioms n).contains ``sorryAx then "unfinished" else "checked")
          else pure ""
      rows := rows.push <| Json.mkObj [("name",toJson (privateToUserName n).toString),
        ("line",toJson loc.selectionRange.pos.line),("kind",toJson (kindOf ci)),("state",toJson proofState),
        ("statement",toJson (← ppExpr ci.type).pretty),("typeRefs",toJson (dependencies ci.type)),
        ("bodyRefs",toJson (body.map dependencies |>.getD #[]))]
    return Json.arr rows
  let (result,_,_) ← inspect.toIO {fileName:=path,fileMap:=ictx.fileMap,options:=opts} {env}
  IO.println (marker ++ result.compress)
  return 0

