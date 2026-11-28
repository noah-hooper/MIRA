namespace MIRA

/-- Adding zero on the left leaves a natural number unchanged. -/
theorem zero_add : ∀ (n : Nat), 0 + n = n
  | 0   => rfl
  | n+1 => congrArg Nat.succ (zero_add n)

end MIRA
