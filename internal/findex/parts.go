package findex

import (
	"regexp"
	"strconv"
	"strings"
)

// Keep the slash and pitch significant. Ordinary word search can read 1/16
// as 116, or drop the decimal part of a pitch as an unknown word.
var partSize = regexp.MustCompile(`(?i)\b(?:(?:\d+\s+)?\d+/\d+(?:-\d+)?|m\d+(?:\.\d+)?\s*[x×]\s*\d+(?:\.\d+)?)\b`)

func partSizeKey(s string) string {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	if strings.HasPrefix(s, "m") {
		s = strings.ReplaceAll(s, " ", "")
		s = strings.ReplaceAll(s, "×", "x")
		d, p, _ := strings.Cut(s, "x")
		trim := func(n string) string {
			if strings.Contains(n, ".") {
				return strings.TrimSuffix(strings.TrimRight(n, "0"), ".")
			}
			return n
		}
		s = trim(d) + "x" + trim(p)
	}
	return "\x00" + s // outside the ordinary word dictionary
}

func indexPartSizes(sink *wordSink, text string, id int32, mask uint8) {
	for _, size := range partSize.FindAllString(text, -1) {
		key := partSizeKey(size)
		sink.add(key, id, mask)
		if diameter, _, ok := strings.Cut(key, "-"); ok {
			sink.add(diameter, id, mask) // 1/4 also finds 1/4-20
		}
	}
}

// Reparse with each marking represented by one word, preserving operators.
func partSizePlan(q *Query, shards []*openShard, total int, opt Options) *plan {
	if !partSize.MatchString(q.Raw) {
		return nil
	}
	keys := map[string]string{}
	raw := partSize.ReplaceAllStringFunc(q.Raw, func(size string) string {
		word := "arksize" + strconv.Itoa(len(keys))
		keys[word] = partSizeKey(size)
		return word
	})
	parsed := ParseQuery(raw)
	parsed.Match = q.Match
	for i := range parsed.Terms {
		t := &parsed.Terms[i]
		for j, word := range t.Words {
			if key, ok := keys[word]; ok {
				t.Words[j], t.Exact, t.Prefix = key, true, false
			}
		}
	}
	p := makePlan(parsed, shards, total, opt)
	for _, w := range p.ignored {
		if strings.HasPrefix(w, "\x00") {
			return &plan{} // never fall back to a different size
		}
	}
	p.need = len(p.clauses)
	return p
}
