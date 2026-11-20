package findex

import (
	"encoding/json"
	"strings"
)

// Synonyms holds groups of phrases that mean the same thing to a person but
// don't share words: "heart attack" and "myocardial infarction".
type Synonyms struct {
	byPhrase map[string]string // normalized phrase -> phrase to try instead
	longest  int
}

func normalizePhrase(s string) string {
	var w []string
	for _, t := range Tokenize(s) {
		if !t.Extra {
			w = append(w, t.Text)
		}
	}
	return strings.Join(w, " ")
}

// ParseSynonyms reads {"groups": [["heart attack", "myocardial infarction"]]}.
// The first phrase in a group is the term archives are most likely to use.
func ParseSynonyms(b []byte) (*Synonyms, error) {
	var f struct {
		Groups [][]string `json:"groups"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	s := &Synonyms{byPhrase: map[string]string{}}
	for _, g := range f.Groups {
		if len(g) < 2 {
			continue
		}
		for i, p := range g {
			n := normalizePhrase(p)
			if n == "" {
				continue
			}
			to := g[0]
			if i == 0 {
				to = g[1]
			}
			s.byPhrase[n] = to
			s.longest = max(s.longest, strings.Count(n, " ")+1)
		}
	}
	return s, nil
}

// Rewrite replaces the longest known phrase in text, returning "" if none.
func (s *Synonyms) Rewrite(text string) string {
	if s == nil || text == "" {
		return ""
	}
	var words []string
	for _, t := range Tokenize(strings.ReplaceAll(text, `"`, " ")) {
		if !t.Extra {
			words = append(words, t.Text)
		}
	}
	for n := min(s.longest, len(words)); n >= 1; n-- {
		for i := 0; i+n <= len(words); i++ {
			if to, ok := s.byPhrase[strings.Join(words[i:i+n], " ")]; ok {
				out := append(append(append([]string{}, words[:i]...), to), words[i+n:]...)
				return strings.Join(out, " ")
			}
		}
	}
	return ""
}
