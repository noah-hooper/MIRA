package main

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSymbolSignatureParts(t *testing.T) {
	tests := []struct {
		sig    string
		inputs []string
		output string
	}{
		{"transfer.{u_1} {p q : Prop} (f : p → q) (h : p) : q", []string{"f : p → q", "h : p"}, "q"},
		{"h : p → q → r", []string{"p", "q"}, "r"},
		{"h : (p → q) → ∀ x, A x → B x", []string{"(p → q)"}, "∀ x, A x → B x"},
		{"g (h : ∀ (x : K), 0 ≤ f x) : 0 ≤ a", []string{"h : ∀ (x : K), 0 ≤ f x"}, "0 ≤ a"},
		{"Q : Type u", nil, "Type u"},
	}
	for _, test := range tests {
		got, out := signatureParts(test.sig)
		if !reflect.DeepEqual(got, test.inputs) || out != test.output {
			t.Fatalf("%s: %v, %q", test.sig, got, out)
		}
	}
}

func TestSymbolResolvesInOpenDocument(t *testing.T) {
	if _, err := leanTool("lean"); err != nil {
		t.Skip("requires Lean 4")
	}
	d := fixture(t, "Lookup.lean", "import Std\nnamespace Lab\n/-- Transfer a proof along an implication. -/\ntheorem transport {p q : Prop} (f : p → q) (h : p) : q := f h\nexample {p q : Prop} (f : p → q) (h : p) : q := by\n  exact Lab.transport f h\nexample (discrim_le_zero : Nat) : Nat := discrim_le_zero\nend Lab\n", false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	hit := symbolHit{Doc: d.id, Offset: d.starts[5] + utf16Length("  exact Lab.tr")}
	got, err := d.inspectSymbol(ctx, hit)
	if err != nil || got.Mode != "live" || got.DefinedLine != 4 || got.Defined != "Lookup.lean" || got.Label != "Lab.transport" || len(got.Requires) != 2 || got.Gives != "q" || !strings.Contains(got.Docs, "Transfer a proof") || got.After != "No open goals." || got.SourceRange == nil {
		t.Fatal(got, err)
	}
	data, err := assistantInput(askRequest{Question: "What does it do?", Context: excerpt{File: d.name, Symbol: got.Label, Note: got.Docs}})
	if err != nil || !strings.Contains(data, "Lab.transport") || strings.Contains(data, d.path) {
		t.Fatal(data, err)
	}

	other, err := d.inspectSymbol(ctx, symbolHit{Doc: d.id, Offset: d.starts[6] + utf16Length(d.lines[6]) - 2})
	if err != nil || other.Gives != "Nat" || other.PlainLanguage || strings.Contains(other.Summary, "quadratic") {
		t.Fatal(other, err)
	}
	if _, err = d.inspectSymbol(ctx, symbolHit{Doc: d.id, Offset: 99999}); err == nil {
		t.Fatal("invalid position accepted")
	}
}

func TestGoalSymbolUsesLeanSubexpression(t *testing.T) {
	if _, err := leanTool("lean"); err != nil {
		t.Skip("requires Lean 4")
	}
	d := demo(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pos := tactic(d).End
	if err := d.lean.wait(ctx); err != nil {
		t.Fatal(err)
	}
	goal, err := d.lean.goalAt(ctx, d.pos(pos))
	if err != nil || len(goal.Targets) != 1 {
		t.Fatal(goal, err)
	}
	target := goal.Targets[0]
	i := strings.Index(target, "D₁")
	if i < 0 {
		t.Fatal(target)
	}
	h := symbolHit{Doc: d.id, Offset: pos, Goal: &goalHit{Index: 0, Text: target, Offset: utf16Length(target[:i]), Kind: "tactic"}}
	card, err := d.inspectSymbol(ctx, h)
	if err != nil || card.Mode != "live" || card.TypeAtPoint != "Q" || card.Label != "D₁" {
		t.Fatal(card, err)
	}
	h.Goal.Text = strings.Replace(target, "D₁", "D₃", 1)
	card, err = d.inspectSymbol(ctx, h)
	if err != nil || card.Mode == "live" {
		t.Fatal("resolved text from a stale goal", card, err)
	}
	b, _ := json.Marshal(card)
	if strings.Contains(string(b), "sessionId") {
		t.Fatal("exposed a Lean RPC session")
	}
}

func TestSymbolUTF16(t *testing.T) {
	line := "theorem 𝕜x' (x₁ : ℝ)"
	w, _ := wordAt(line, strings.Index(line, "𝕜"))
	if w != "𝕜x'" {
		t.Fatal(w)
	}
	norm, idx, ok := nonspaceIndex(" 𝕜\n + x", 5)
	if !ok || idx != 1 || norm != "𝕜+x" {
		t.Fatal(norm, idx, ok)
	}
	if _, _, ok = nonspaceIndex("𝕜", 1); ok {
		t.Fatal("accepted half a surrogate")
	}
}
