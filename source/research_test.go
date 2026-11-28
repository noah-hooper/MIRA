package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadContentsUsesDocumentedDeclarations(t *testing.T) {
	const src = `/-!
# Natural numbers
## Successors
-/
namespace Chapter2
section
/-- Proposition 2.1.6 (four differs from zero) -/
theorem Nat.four_ne : 4 ≠ 0 := by decide
/- unparsed /- nested -/ theorem phantom : True := trivial -/
def label := "theorem phantomText : True := trivial"
end
end Chapter2
theorem outer : True := trivial`
	rows := indexContents("Analysis/Section_2_1.lean", src)
	if rows[0].Title != "Natural numbers" || rows[1].Title != "Successors" || rows[1].Line != 3 {
		t.Fatal(rows)
	}
	var numbered bool
	for _, r := range rows {
		if strings.HasPrefix(r.Title, "Proposition 2.1.6") && r.Name == "Chapter2.Nat.four_ne" && r.Line == 8 {
			numbered = true
		}
		if strings.Contains(r.Name, "phantom") {
			t.Fatal(r)
		}
	}
	if !numbered || rows[len(rows)-1].Name != "outer" {
		t.Fatal(rows)
	}
}
func TestCitationsKeepPinnedVersionAndPreferredDOI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CITATION.cff"), []byte("preferred-citation:\n  type: article\n  doi: '10.1234/example'\ndoi: 10.4567/software\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := preferredDOI(dir); got != "10.1234/example" {
		t.Fatal(got)
	}
	sha := strings.Repeat("a", 40)
	u := citeURL("https://github.com/leanprover-community/mathlib4", sha, "File X.lean", 9, 12)
	if !strings.HasSuffix(u, sha+"/File%20X.lean#L9-L12") || citeURL("https://github.com/leanprover-community/mathlib4", "main", "X.lean", 1, 1) != "" {
		t.Fatal(u)
	}
}

func TestStatementReaderKeepsWrittenScope(t *testing.T) {
	lean, err := exec.LookPath("lean")
	if err != nil {
		t.Skip("Lean is not installed")
	}
	version, err := exec.Command(lean, "--version").Output()
	if err != nil || !strings.Contains(string(version), "version 4.36.") {
		t.Skip("requires the bundled reference toolchain")
	}
	const src = `namespace Lab
variable {α : Type}
theorem use (P : α → Prop) (x : α) (h : P x) : P x ∧ P x := ⟨h,h⟩
theorem arrows (P Q : Prop) : (P → Q) → (P → Q) := fun h => h
set_option quotPrecheck false
local notation "UniversalTruth" => ∀ n : Nat, n = n
theorem macroScope : UniversalTruth := fun _ => rfl
theorem decision (P : Prop) [Decidable P] (hp : P) : decide P = true := by simp [hp]
/- 🧮 -/ theorem shadow (a : Nat) : ∃ b, b = a := ⟨a,rfl⟩
mutual
theorem mutualA : True := True.intro
theorem mutualB : True ∧ True := ⟨True.intro, True.intro⟩
end
theorem exercise : False := by sorry
theorem inheritedAdmission : False := exercise
end Lab
`
	dir := t.TempDir()
	file := filepath.Join(dir, "Reading.lean")
	helper := filepath.Join(dir, "Statement.lean")
	if err = os.WriteFile(helper, statementReader, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(lean, "--run", helper, file, "Reading", "MIRA_RESULT")
	cmd.Stdin = strings.NewReader(src)
	cmd.Dir = dir
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	var records []checkedStatement
	for _, line := range strings.Split(string(data), "\n") {
		if s, ok := strings.CutPrefix(line, "MIRA_RESULT"); ok {
			if err := json.Unmarshal([]byte(s), &records); err != nil {
				t.Fatal(line, err)
			}
		}
	}
	if len(records) != 9 {
		t.Fatalf("Missing declarations: %s", data)
	}
	rows := records[0].Rows
	if len(rows) != 5 || !rows[0].Implicit || rows[0].Span != nil || rows[1].Role != "parameter" || rows[3].Role != "hypothesis" || rows[3].Expr.Exact != "P x" || rows[4].Expr.Kind != "and" {
		t.Fatal(rows)
	}
	rows = records[1].Rows
	if len(rows) != 3 || rows[0].Expr.Kind != "propType" || rows[2].Expr.Kind != "if" || rows[2].Expr.Domain != "P → Q" || rows[2].Expr.Right != "P → Q" || len(records[1].Application) != 5 {
		t.Fatal(records[1])
	}
	rows = records[2].Rows
	if len(rows) != 1 || rows[0].Expr.Kind != "forall" || rows[0].Span == nil {
		t.Fatal(records[2])
	}
	if s := records[3].Rows; s[1].Role != "instance" || s[2].Role != "hypothesis" {
		t.Fatal(s)
	}
	if records[0].ProofState != "checked" || records[7].ProofState != "unfinished" || records[8].ProofState != "unfinished" {
		t.Fatal("Unfinished dependency", records[7:])
	}
	if records[5].Name != "Lab.mutualA" || records[6].Name != "Lab.mutualB" || records[5].Span.End.Line >= records[6].Span.Start.Line {
		t.Fatal(records[5:])
	}
	if s := records[4]; s.NameSpan.Start.Character != 17 || s.Rows[0].Expr.Kind != "natType" || s.Rows[1].Expr.Kind != "exists" {
		t.Fatal(s)
	}
}
