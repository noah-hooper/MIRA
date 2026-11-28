package main

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
)

//go:embed frontend/web/subjects.json
var subjectCatalog []byte

type subjects uint64

const otherSubject subjects = 1 << 63

var subjectIDs = map[string]subjects{"": 0, "other": otherSubject}
var subjectTerms = map[string]subjects{}

func init() {
	type subjectRow struct {
		ID, Terms string
		Children  []struct{ ID, Terms string }
	}
	var rows []subjectRow
	if err := json.Unmarshal(subjectCatalog, &rows); err != nil {
		panic(err)
	}
	next := 0
	register := func(id, terms string, parent subjects) subjects {
		if _, exists := subjectIDs[id]; exists || next >= 63 {
			panic("duplicate or excessive mathematics subjects: " + id)
		}
		bit := subjects(1) << next
		next++
		subjectIDs[id] = bit
		for _, term := range strings.Fields(terms) {
			subjectTerms[strings.ReplaceAll(term, "-", "")] |= bit | parent
		}
		return bit
	}
	for _, row := range rows {
		parent := register(row.ID, row.Terms, 0)
		for _, child := range row.Children {
			register(child.ID, child.Terms, parent)
		}
	}
}

// In Mathlib.Data and Mathlib.Basic the next path component identifies the
// mathematical object. Keep these short Lean names out of free-text matching.
var moduleFields = map[string]string{}

func init() {
	groups := map[string]string{
		"logic":         "Set SetLike Setoid Quot Semiquot Rel Equiv PEquiv FunLike FintypeLite Subtype Sigma Sum Prod ULift PLift ExistsUnique Nonempty IsEmpty Unique Nontrivial Countable Denumerable Bool PFun Part",
		"combinatorics": "Finset Multiset Fintype Finite Fin FinEnum Perm Sym Sym2",
		"computing":     "List DList Vector Vector3 Array BitVec Seq WSeq Stream Option Ordmap Ordnode Finmap HashMap TreeMap Trie TypeVec PFunctor QPF NatTrie Buffer String Char ByteArray",
		"number":        "Nat Int PNat ENat Num Rat NNRat ZMod",
		"analysis":      "Real EReal NNReal ENNReal Complex",
		"algebra":       "Finsupp DFinsupp Holor Matrix Tensor FinsuppToField",
	}
	for id, names := range groups {
		for _, name := range strings.Fields(names) {
			moduleFields[name] = id
		}
	}
}

func moduleSubjectMask(module string) subjects {
	tags := subjectMask(module)
	path := strings.Split(strings.TrimSuffix(strings.ReplaceAll(module, "/", "."), ".lean"), ".")
	for i, part := range path {
		if part != "Mathlib" || i+1 >= len(path) {
			continue
		}
		switch path[i+1] {
		case "Data", "Basic":
			if i+2 < len(path) {
				tags |= subjectIDs[moduleFields[path[i+2]]]
			}
		case "Tactic", "Control", "Lean", "Util", "Testing":
			tags |= subjectIDs["computing"]
		case "Condensed":
			tags |= subjectIDs["category"] | subjectIDs["topology"]
		}
		break
	}
	return tags
}

func subjectMask(s string) subjects {
	var out subjects
	var word []rune
	last := ""
	flush := func() {
		if len(word) == 0 {
			return
		}
		w := strings.ToLower(string(word))
		out |= subjectTerms[w] | subjectTerms[last+w]
		last = w
		word = word[:0]
	}
	var prev rune
	for _, r := range s {
		if !unicode.IsLetter(r) {
			flush()
			prev = 0
			continue
		}
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			flush()
		}
		word = append(word, r)
		prev = r
	}
	flush()
	return out
}
func (s subjects) matches(filter subjects) bool {
	return filter == 0 || (s == 0 && filter == otherSubject) || s&filter != 0
}

func (s subjects) ids() []string {
	if s == 0 {
		return []string{"other"}
	}
	var ids []string
	for id, mask := range subjectIDs {
		if mask&s != 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
