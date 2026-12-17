package llm

import (
	"strings"
	"testing"
)

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		have, want string
		ok         bool
	}{
		{"13.3", "13.3", true}, {"13.3.1", "13.3", true}, {"13.2.9", "13.3", false},
		{"12.7", "13.3", false}, {"14", "13.3", true}, {"27.0.1", "13.3", true}, {"13", "13.3", false},
	}
	for _, c := range cases {
		if got := VersionAtLeast(c.have, c.want); got != c.ok {
			t.Errorf("VersionAtLeast(%s, %s) = %v", c.have, c.want, got)
		}
	}
}

func TestUnsupportedMessage(t *testing.T) {
	if m := unsupportedMessage("12.7", "13.3"); !strings.HasPrefix(m, "Ask needs macOS 13.3") || !strings.Contains(m, "12.7") {
		t.Errorf("message %q", m)
	}
	for _, have := range []string{"13.3", "26.1", ""} {
		if m := unsupportedMessage(have, "13.3"); m != "" {
			t.Errorf("%q should be allowed, got %q", have, m)
		}
	}
}
