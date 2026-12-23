// Copyright (2026) Christophe Pallier <christophe@pallier.org>
// Licensed under the Apache License, Version 2.0 (see LICENSE.txt).

package main

import (
	"slices"
	"testing"
)

// Position (1-4) of the correct word for the practice item and items 1-36,
// copied from the answer sheet independently of items.csv.
var key = []int{2,
	1, 2, 3, 2, 3, 2, 3, 1, 4, 1, 3, 3,
	2, 4, 1, 2, 1, 1, 4, 2, 2, 1, 3, 1,
	4, 3, 2, 1, 4, 2, 2, 1, 4, 3, 2, 3,
}

func TestItems(t *testing.T) {
	items, err := loadItems()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 37 {
		t.Fatalf("got %d items, want 37", len(items))
	}
	for i, it := range items {
		if it.number != i {
			t.Errorf("item %d is numbered %d", i, it.number)
		}
		if got := slices.Index(it.words[:], it.correct) + 1; got != key[i] {
			t.Errorf("item %d: correct word at position %d, want %d", i, got, key[i])
		}
		if _, err := assets.ReadFile(imagePath(it.number)); err != nil {
			t.Errorf("item %d: %v", i, err)
		}
	}
}

// The handout has no entry for these three words.
func TestGlossary(t *testing.T) {
	items, err := loadItems()
	if err != nil {
		t.Fatal(err)
	}
	glossary, err := loadGlossary()
	if err != nil {
		t.Fatal(err)
	}
	absent := []string{"bored", "excited", "shy"}
	for _, it := range items {
		for _, w := range it.words {
			d, ok := glossary[w]
			if ok == slices.Contains(absent, w) {
				t.Errorf("item %d: %q in glossary: %v", it.number, w, ok)
			}
			if ok && (d.meaning == "" || d.example == "") {
				t.Errorf("%q: incomplete entry", w)
			}
		}
	}
}

func TestHits(t *testing.T) {
	for i, p := range wordPos {
		if got := tapHit(p[0], p[1]); got != i {
			t.Errorf("tap on word %d: got %d", i, got)
		}
	}
	if got := tapHit(0, buttonY); got != hitGlossary {
		t.Errorf("tap on the definitions button: got %d", got)
	}
	if got := tapHit(0, 0); got != hitNone {
		t.Errorf("tap on the eyes: got %d", got)
	}
}
