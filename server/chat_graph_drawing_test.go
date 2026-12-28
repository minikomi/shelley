package server

import (
	"slices"
	"strconv"
	"testing"
)

func TestDrawGraphSequentialLandings(t *testing.T) {
	nodes := map[string]*graphDrawn{"base": {OID: "base"}}
	tip := "base"
	want := []string{tip}
	for i := range 32 {
		work, land := "work"+strconv.Itoa(i), "land"+strconv.Itoa(i)
		nodes[work] = &graphDrawn{OID: work, Parent: tip}
		nodes[land] = &graphDrawn{OID: land, Parent: tip, Carries: []string{work}}
		want = append(want, work, land)
		tip = land
	}
	slices.Reverse(want)
	for i, c := range orderGraph(nodes) {
		if c.OID != want[i] {
			t.Fatalf("commit %d: got %s, want %s", i, c.OID, want[i])
		}
	}
}

func TestDrawGraph(t *testing.T) {
	a := graphAncestry{
		parent:  map[string]string{"land": "m2", "m2": "m1", "m1": "", "work": "m1", "old": "m1", "tip": "mid", "mid": "start", "start": "m1"},
		subject: map[string]string{"m2": "Other", "m1": "Base", "mid": "Middle"},
		time:    map[string]int64{"land": 9, "m2": 8, "m1": 1, "work": 7, "old": 6, "tip": 5, "mid": 4, "start": 3},
		main:    map[string]bool{"land": true, "m2": true, "m1": true},
	}
	got := drawGraph([]graphCommit{
		{OID: "land", Subject: "Fix", Role: "upstream"},
		{OID: "work", Subject: "Fix", Role: "work", Landed: "land", Kind: "equivalent"},
		{OID: "old", Subject: "Fix", Role: "work", Landed: "land", Kind: "absorbed"},
		{OID: "tip", Subject: "Try", Role: "work"},
		{OID: "mid", Subject: "Middle", Role: "work"},
		{OID: "start", Subject: "Start", Role: "work"},
	}, a)
	var order []string
	byID := map[string]graphDrawn{}
	for _, c := range got {
		order = append(order, c.OID)
		byID[c.OID] = c
	}
	if want := []string{"land", "old", "work", "tip", "mid", "start", "m1"}; !slices.Equal(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	land := byID["land"]
	if land.Parent != "m1" || land.Skipped != 1 || !slices.Equal(land.Carries, []string{"old", "work"}) {
		t.Errorf("land = %+v", land)
	}
	if !byID["work"].Same || !byID["m1"].Base || byID["tip"].Parent != "mid" {
		t.Errorf("work = %+v, base = %+v, tip = %+v", byID["work"], byID["m1"], byID["tip"])
	}
}

func TestDrawGraphDetail(t *testing.T) {
	if got := graphDetail("This is the change:\n\n- Keep the list open after a jump.\n- More fixes."); got != "Keep the list open after a jump." {
		t.Errorf("bullet = %q", got)
	}
	if got := graphDetail("Co-authored-by: Jane <example@example.com>"); got != "" {
		t.Errorf("trailer = %q", got)
	}
}

func TestDrawGraphReplayedDraft(t *testing.T) {
	patch := &graphPatch{distinctive: 2, lines: map[string]int{"+a": 1, "-b": 1}}
	a := graphAncestry{
		parent:   map[string]string{"land": "b", "local": "b", "draft": "b", "old": "a", "other": "a", "b": "a"},
		main:     map[string]bool{"land": true, "b": true, "a": true},
		time:     map[string]int64{"draft": 5, "old": 1, "other": 1},
		rewrites: map[string]*graphRewrite{"local": {From: "draft"}},
		patches:  map[string]*graphPatch{"draft": patch, "old": patch, "other": {lines: map[string]int{"+a": 1}}},
	}
	got := drawGraph([]graphCommit{
		{OID: "land"}, {OID: "local", Branch: "topic", Landed: "land", Kind: "equivalent"},
		{OID: "draft", Branch: "topic", Landed: "land", Kind: "absorbed"},
		{OID: "old", Branch: "topic", Landed: "land", Kind: "absorbed"},
		{OID: "other", Branch: "topic", Landed: "land", Kind: "absorbed"},
	}, a)
	for _, c := range got {
		if c.SupersededBy != (map[string]string{"old": "draft"})[c.OID] {
			t.Errorf("unexpected replacement for %s: %s", c.OID, c.SupersededBy)
		}
	}
}
