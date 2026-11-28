import Std

namespace Diffusion

/-- A profile model whose only input is exposure, D × t. -/
theorem same_profile {Q Profile : Type} [Mul Q] (predict : Q → Profile)
    (D₁ t₁ D₂ t₂ : Q) (h : D₁ * t₁ = D₂ * t₂) :
    predict (D₁ * t₁) = predict (D₂ * t₂) := by
  apply congrArg predict
  exact h

/-- Two different parameter pairs give the same prediction. -/
example {Profile : Type} (predict : Nat → Profile) :
    predict (2 * 6) = predict (3 * 4) := by
  apply same_profile predict 2 6 3 4
  decide

end Diffusion
