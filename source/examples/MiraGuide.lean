import VersoManual
open Verso.Genre Manual InlineLean

set_option verso.code.warnLineLength 0

#doc (Manual) "Approximating an Integral" =>

The integral of sine from zero to $`k` is $$`\int_0^k \sin(x)\,dx = 1 - \cos(k)`

```lean (name := area)
#eval 1 - Float.cos 1.5
```

```leanOutput area
0.929263
```

# DFA language equivalence

The two machines recognize the same language over the one-letter alphabet $`\{a\}`. Every reachable state is accepting.

```diagram
open Illuminate Diagram in
let cfg : StateDiagramConfig := {}
cfg.start 0 |>.atop (cfg.accept 0 "q0") |>.atop (cfg.loop 0 "a")
```

```diagram
open Illuminate Diagram in
let cfg : StateDiagramConfig := {}
cfg.start 0 |>.atop (cfg.accept 0 "q0") |>.atop (cfg.accept 1 "q1")
  |>.atop (cfg.arc 0 1 "a" 30) |>.atop (cfg.arc 1 0 "a" 30)
```

# Cantor's diagonal argument

For any alleged enumeration $`f` of predicates, the diagonal predicate $`D(x) = \neg f(x)(x)` disagrees with entry $`x` at position $`x`.

```lean
theorem cantorDiagonal {α : Type} (f : α → α → Prop) :
    ¬ (∀ p : α → Prop, ∃ x, f x = p) := by
  intro covers
  obtain ⟨x, hx⟩ := covers (fun x => ¬ f x x)
  have diagonal : f x x ↔ ¬ f x x := Iff.of_eq (congrFun hx x)
  have no : ¬ f x x := fun yes => (diagonal.mp yes) yes
  exact no (diagonal.mpr no)
```
