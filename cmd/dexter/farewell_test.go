package main

import (
	"math/rand/v2"
	"testing"
	"unicode/utf8"
)

func TestFarewells(t *testing.T) {
	if len(farewells) != 20 || len(dexterQuotes) != 6 {
		t.Fatalf("%d farewells, %d Dexter quotes", len(farewells), len(dexterQuotes))
	}
	seen := map[string]bool{}
	for _, f := range append(append([]farewell{}, farewells...), dexterQuotes...) {
		if f.text == "" || seen[f.text] {
			t.Fatalf("empty or duplicate farewell %q", f.text)
		}
		seen[f.text] = true
		if r, _ := utf8.DecodeRuneInString(f.emoji); r < 0x2000 {
			t.Fatalf("%q has no emoji: %q", f.text, f.emoji)
		}
	}
}

func TestPickFarewellMixesInDexter(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	dexter, total := 0, 10000
	got := map[string]bool{}
	for range total {
		f := pickFarewell(r)
		got[f.text] = true
		for _, q := range dexterQuotes {
			if q == f {
				dexter++
			}
		}
	}
	if len(got) != len(farewells)+len(dexterQuotes) {
		t.Fatalf("only %d different farewells came up", len(got))
	}
	// About 1 in dexterOdds: 20% of 10000, give or take.
	if dexter < 1700 || dexter > 2300 {
		t.Fatalf("%d Dexter quotes out of %d", dexter, total)
	}
}
