package main

import "testing"

func TestTitleCleanerSpinnersAndCounts(t *testing.T) {
	tc := NewTitleCleaner()
	cases := map[string]string{
		"◐ RescueTime time tracking — claude": "RescueTime time tracking — claude",
		"◑ RescueTime time tracking — claude": "RescueTime time tracking — claude",
		"⠙ building project":                  "building project",
		"✳ Claude Code":                       "Claude Code",
		"(3) Inbox - Gmail - Google Chrome":   "Inbox - Gmail",
		"Plain title":                         "Plain title",
	}
	for in, want := range cases {
		if got := tc.Clean("app", in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}
