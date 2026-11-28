const generalTactics = {
  constructor: "`constructor` applies a constructor of the goal’s type. For a conjunction `P ∧ Q`, it splits the proof into two goals. The first is `P` and the second is `Q`.",
  exact:
    "The term following `exact` must already have the type of the current goal. Lean checks that they match and closes the goal when they do.",
  rfl: "`rfl` closes an equality when both sides reduce to the same expression by definition.",
  rw: "`rw` replaces a matching expression using a named equality. A left arrow reverses the equality. Adding `at h` rewrites hypothesis h.",
  simp: "`simp` rewrites expressions using simplification lemmas. `simp only` restricts the rewrite list to the explicitly listed lemmas and its basic reductions.",
  refine:
    "`refine` applies a partially constructed proof to the current goal. An explicit hole `?_` becomes a new goal.",
  intro:
    "`intro` moves an assumption, or an arbitrary variable from a universal quantifier, into the local context.",
  ring: "`ring` normalizes both sides of a polynomial identity and compares them.",
  by_cases:
    "`by_cases h : P` splits the work into one branch with h : P and another with h : ¬P.",
};
export function tacticDescription(word) {
  return Object.hasOwn(generalTactics, word) ? generalTactics[word] : "";
}
