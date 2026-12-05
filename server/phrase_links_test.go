package server

import "testing"

func TestRewritePhraseLinks(t *testing.T) {
	history := []phraseSource{
		{frag: "11111111", text: "stage the rollout"},
		{frag: "22222222", text: "stage the rollout and check the snapshot"},
	}
	for _, tc := range []struct {
		name, input, want string
	}{
		{"unique", `[earlier](:?"the snapshot")`, `[earlier](/c/cDemo#m-22222222)`},
		{"multiple", `[earlier](:?"stage the rollout")`, `[earlier](#phrase-links-m-11111111-m-22222222)`},
		{"missing", `[earlier](:?"no such phrase")`, `earlier`},
		{"inline code", "`[earlier](:?\"the snapshot\")`", "`[earlier](:?\"the snapshot\")`"},
		{"fenced code", "```\n[earlier](:?\"the snapshot\")\n```", "```\n[earlier](:?\"the snapshot\")\n```"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rewritePhraseLinks(tc.input, "cDemo", history); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
