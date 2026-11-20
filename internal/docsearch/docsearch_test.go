package docsearch

import "testing"

func TestIsAudio(t *testing.T) {
	for name, want := range map[string]bool{
		"/files/docs/music/Bessie Smith - St. Louis Blues (1925).mp3": true,
		"Track.M4A":                      true,
		"/files/docs/survival/Guide.pdf": false,
		"notes.txt":                      false,
	} {
		if got := IsAudio(name); got != want {
			t.Errorf("IsAudio(%q) = %v, want %v", name, got, want)
		}
	}
}
