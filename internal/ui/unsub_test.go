package ui

import "testing"

func TestUnsubTarget(t *testing.T) {
	cases := map[string]string{
		"<mailto:u@x.com>, <https://x.com/u?a=1>": "https://x.com/u?a=1",
		"<mailto:u@x.com>":                        "mailto:u@x.com",
		"":                                        "",
		"garbage":                                 "",
	}
	for in, want := range cases {
		if got := unsubTarget(in); got != want {
			t.Errorf("unsubTarget(%q) = %q, want %q", in, got, want)
		}
	}
	if humanBytes(1536) != "1.5 KiB" || thousands(1234567) != "1,234,567" {
		t.Error("formatting helpers")
	}
}
