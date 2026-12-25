package main

import "fmt"

// Trigram is one row of the canonical Bagua table.
type Trigram struct {
	Glyph   string
	Name    string
	Bits    string
	Code    int
	Meaning string
	Act     string
}

var trigrams = []Trigram{
	{"☰", "qian", "111", 7, "full-triad-oracle", "synthesize"},
	{"☱", "dui", "110", 6, "structural-policy", "validate"},
	{"☲", "li", "101", 5, "evidenced-policy", "ground"},
	{"☳", "zhen", "100", 4, "policy-boundary", "act"},
	{"☴", "xun", "011", 3, "typed-claim", "tension"},
	{"☵", "kan", "010", 2, "ontology-only", "uncertainty"},
	{"☶", "gen", "001", 1, "epistemic-only", "halt"},
	{"☷", "kun", "000", 0, "ungrounded-prose", "eof"},
}

// Bagua is the JSON form of the annotation.
type Bagua struct {
	V            int    `json:"v"`
	Trigram      string `json:"trigram"`
	Bits         string `json:"bits"`
	Code         int    `json:"code"`
	Meaning      string `json:"meaning"`
	Act          string `json:"act"`
	EvidenceTier string `json:"evidence_tier"`
	EvidenceRank int    `json:"evidence_rank"`
	ParetoParity bool   `json:"pareto_parity"`
	Holds        bool   `json:"holds"`
	Byte         int    `json:"byte"`
}

// OracleByte computes code + rank*8 + parity*64 + holds*128.
func OracleByte(code, rank int, parity, holds bool) int {
	b := code + rank*8
	if parity {
		b += 64
	}
	if holds {
		b += 128
	}
	return b
}

// LookupTrigram finds a trigram by name.
func LookupTrigram(name string) (Trigram, bool) {
	for _, t := range trigrams {
		if t.Name == name {
			return t, true
		}
	}
	return Trigram{}, false
}

// Tag renders the greppable tag.
func (t Trigram) Tag() string {
	return fmt.Sprintf("[bagua:%s:%s:%d:%s:%s]", t.Name, t.Bits, t.Code, t.Meaning, t.Act)
}

// NewBagua builds the JSON annotation. Only li (evidenced) is marked as
// holding with pareto parity; every other posture is reported as not holding.
func NewBagua(name string) Bagua {
	t, ok := LookupTrigram(name)
	if !ok {
		t, _ = LookupTrigram("kun")
	}
	ev := t.Name == "li"
	return Bagua{
		V: 1, Trigram: t.Name, Bits: t.Bits, Code: t.Code, Meaning: t.Meaning, Act: t.Act,
		EvidenceTier: "eval", EvidenceRank: 0, ParetoParity: ev, Holds: ev,
		Byte: OracleByte(t.Code, 0, ev, ev),
	}
}

// SelectBagua picks the posture for a report. Precedence is defensive first:
// gen (budget exceeded) > kan (unreachable, auth failure, health not ok) >
// xun (failure_rate >= 0.2) > li.
func SelectBagua(reachable, healthOK, budgetExceeded bool, failureRate float64) string {
	switch {
	case budgetExceeded:
		return "gen"
	case !reachable || !healthOK:
		return "kan"
	case failureRate >= 0.2:
		return "xun"
	default:
		return "li"
	}
}
