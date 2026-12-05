package mail

import "testing"

func TestParseFrom(t *testing.T) {
	cases := []struct{ in, name, addr string }{
		{`"Shop News" <News@Shop.com>`, "Shop News", "news@shop.com"},
		{`plain@x.org`, "", "plain@x.org"},
		{`Broken "Name <a@b.c>`, "Broken \"Name", "a@b.c"},
	}
	for _, c := range cases {
		n, a := parseFrom(c.in)
		if a != c.addr || (c.name != "" && n != c.name) {
			t.Errorf("parseFrom(%q) = %q, %q", c.in, n, a)
		}
	}
}
