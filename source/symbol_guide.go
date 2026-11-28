package main

import (
	"regexp"
	"strings"
	"unicode"
)

func hoverParts(markdown string) (signature, docs string) {
	text := strings.TrimSpace(strings.ReplaceAll(markdown, "\r\n", "\n"))
	line, body, fence := strings.Cut(text, "\n")
	if fence && (line == "```lean" || line == "```lean4" || line == "```") {
		if code, rest, ok := strings.Cut(body, "\n```"); ok {
			signature, text = code, strings.TrimSpace(rest)
		}
	}
	lines := strings.Split(text, "\n")
	rule := func(s string) bool {
		s = strings.TrimSpace(s)
		return s == "***" || s == "---" || s == "___"
	}
	for len(lines) > 0 && (strings.TrimSpace(lines[0]) == "" || rule(lines[0])) {
		lines = lines[1:]
	}
	if len(lines) > 0 {
		tail := strings.TrimSpace(lines[len(lines)-1])
		if strings.HasPrefix(tail, "*") && strings.HasSuffix(tail, "*") && strings.HasPrefix(strings.Trim(tail, "*` "), "import ") {
			lines = lines[:len(lines)-1]
		}
	}
	for len(lines) > 0 && (strings.TrimSpace(lines[len(lines)-1]) == "" || rule(lines[len(lines)-1])) {
		lines = lines[:len(lines)-1]
	}
	return signature, strings.TrimSpace(strings.Join(lines, "\n"))
}

// Read only the outer binder groups and result separator of Lean's printed signature.
// Keep nested binders and arrows as printed, so their scopes remain visible.
func signatureParts(sig string) (args []string, result string) {
	depth := 0
	open := 0
	resultStart := -1
	var quote rune
	escaped := false
	for at, r := range sig {
		if quote != 0 {
			if !escaped && r == quote {
				quote = 0
			}
			escaped = r == '\\' && !escaped
			continue
		}
		switch r {
		case '"':
			quote = '"'
		case '«':
			quote = '»'
		case '(', '{', '[', '⦃', '⟨':
			if depth == 0 {
				open = at
			}
			depth++
		case ')', '}', ']', '⦄', '⟩':
			if depth == 0 {
				return nil, ""
			}
			depth--
			if resultStart < 0 && depth == 0 && sig[open] == '(' && r == ')' {
				args = append(args, strings.TrimSpace(sig[open+1:at]))
			}
		case ':':
			if depth == 0 && resultStart < 0 {
				resultStart = at + 1
			}
		case '∀', '∃', 'λ':
			if depth == 0 && resultStart >= 0 {
				return args, strings.TrimSpace(sig[resultStart:])
			}
		case '→':
			if depth == 0 && resultStart >= 0 {
				premise := strings.TrimSpace(sig[resultStart:at])
				if premise == "" {
					return nil, ""
				}
				args = append(args, premise)
				resultStart = at + len("→")
			}
		}
	}
	if resultStart >= 0 {
		return args, strings.TrimSpace(sig[resultStart:])
	}
	return nil, ""
}

var simpleArgument = regexp.MustCompile(`^[ \t]+([\pL_][\pL\pM\pN_'!?]*(?:\.[\pL\pN_][\pL\pM\pN_'!?]*)*)`)
var qualifiedName = regexp.MustCompile(`^[\pL_][\pL\pM\pN_'!?]*(?:\.[\pL_][\pL\pM\pN_'!?]*)+$`)
var quadraticBinder = regexp.MustCompile(`^\s*refine\s+discrim_le_zero\s+fun\s+([\pL_][\pL\pM\pN_'!?]*)\s*(?:↦|=>)`)

func firstParagraph(text string) string {
	first, _, _ := strings.Cut(text, "\n\n")
	if strings.HasPrefix(first, "```") {
		return ""
	}
	return clip(strings.Join(strings.Fields(first), " "), 750)
}

func applySymbolGuide(c *symbolCard, defPath, line string, end int, fromGoal bool) {
	args, result := signatureParts(c.Signature)
	c.Requires, c.Gives = args, result
	c.Summary = firstParagraph(c.Docs)
	if strings.HasSuffix(defPath, "/Mathlib/Algebra/QuadraticDiscriminant.lean") &&
		(c.Label == "discrim_le_zero" || strings.HasPrefix(c.Signature, "discrim_le_zero.")) &&
		strings.Contains(c.Signature, "discrim a b c ≤ 0") {
		c.PlainLanguage = true
		c.Summary = "A quadratic that stays nonnegative has a nonpositive discriminant."
		c.Requires = []string{"For every value of t, the quadratic a·t² + b·t + c is at least zero."}
		c.Gives = "The discriminant b² − 4ac is at most zero."
		if names := quadraticBinder.FindStringSubmatch(line); names != nil && strings.Contains(c.Before, "discrim") && strings.Contains(c.After, "⊢ 0 ≤") {
			c.Use = "The author introduces an arbitrary `" + names[1] + "`. Proving the quadratic is nonnegative for every such value establishes the discriminant bound."
		}
		return
	}
	if strings.HasSuffix(defPath, "/Mathlib/Analysis/InnerProductSpace/Defs.lean") &&
		(strings.HasPrefix(c.Signature, "InnerProductSpace.Core.normSq.") || strings.HasPrefix(c.expanded, "@InnerProductSpace.Core.normSq ") || strings.HasPrefix(c.expanded, "@normSq ") || strings.Contains(c.Docs, "norm squared function for `PreInnerProductSpace.Core`")) &&
		(c.Label == "normSqF" || c.Label == "normSq" || strings.HasSuffix(c.Label, ".normSq") || strings.HasPrefix(c.Label, "normSq ")) {
		c.PlainLanguage = true
		arg := ""
		if fromGoal {
			if name, rest, ok := strings.Cut(c.Label, " "); ok && name == "normSq" {
				arg = rest
			}
		} else if end >= 0 && end < len(line) {
			if m := simpleArgument.FindStringSubmatch(line[end:]); m != nil {
				arg = m[1]
				c.Label += " " + arg
			}
		}
		c.Summary = "Squared length of a vector, computed from its inner product with itself."
		if arg != "" {
			c.Summary = "Squared length of `" + arg + "`. It is the real part of the inner product of `" + arg + "` with itself."
			if strings.Contains(line, c.Label+" * t * t") || strings.Contains(line, "discrim ("+c.Label+")") ||
				(fromGoal && strings.Contains(c.After, c.Label+" * (t * t)")) {
				c.Use = "This squared length is the coefficient of t² in the quadratic."
			}
		}
		c.Requires = nil
		if arg != "" {
			c.Gives = "A real number."
		} else {
			c.Gives = "A real number for each vector argument."
		}
		return
	}
	if !fromGoal && c.Before != "" && c.After != "" {
		fields := strings.Fields(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "·")))
		if len(fields) >= 2 && strings.TrimLeft(fields[1], "@[") == c.Label {
			switch fields[0] {
			case "apply", "refine":
				c.Use = "The author matches the result of `" + c.Label + "` to the current goal. See below for the obligations left by this line."
			case "exact":
				if c.After == "No open goals." {
					c.Use = "This line supplies the required proof and closes the goal."
				}
			}
		}
		if len(fields) > 0 && end >= len(c.Label) && (strings.Contains(c.Gives, " = ") || strings.Contains(c.Gives, " ↔ ")) {
			prefix := strings.TrimSpace(line[:end-len(c.Label)])
			insideList := strings.LastIndex(prefix, "[") > strings.LastIndex(prefix, "]")
			if insideList {
				switch fields[0] {
				case "rw", "rwa", "erw":
					direction := "from left to right"
					if strings.HasSuffix(prefix, "←") {
						direction = "from right to left"
					}
					c.Use = "The author uses `" + c.Label + "` " + direction + " as a rewrite rule on this line."
				case "simp", "simpa":
					c.Use = "This line includes `" + c.Label + "` among the simplifier’s rewrite rules."
				}
			}
		}
	}
	if c.Gives == "" && len(args) == 0 && !strings.ContainsAny(c.Signature, "\n") {
		c.Gives = c.Signature
	}
}

func nonspaceIndex(text string, offset int) (string, int, bool) {
	var b strings.Builder
	units, count, at := 0, 0, -1
	for _, r := range text {
		if !unicode.IsSpace(r) {
			if units == offset {
				at = count
			}
			b.WriteRune(r)
			count++
		}
		if r > 0xffff {
			units += 2
		} else {
			units++
		}
	}
	return b.String(), at, at >= 0
}
