package llm

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gbdubs/offline-internet/internal/findex"
)

// Files the user attaches are sources like library articles. Small models
// don't page through a long file well, so they are given the passages that
// match the question, and search_library searches the files too.

// inlineFiles is how much of the conversation's files goes in with the
// messages, so the model's memory has room left for reading.
const inlineFiles = 2 * readChunk

// passageLen is the size of the pieces a long file is searched in.
const passageLen = 1500

const filesPrompt = `
Attached files:
- The user attached files. Each is numbered like a search result. Answer questions about a file from its text and cite it by number.
- A long file shows only its beginning and the passages that best match the question. search_library searches attached files too, and read_article reads a whole part of one.
- Never say a file doesn't mention something until you have searched for it.
- Search the library only for what the files don't cover.
`

// fileFallback is the reply when a model produces nothing about a file.
const fileFallback = "I couldn't answer from the attached file. Try asking about one part of it."

// fileWords say that a question is about a file, not what to look for in it.
var fileWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("file document attached attachment attach summarize summary pdf doc docx spreadsheet sheet page slide") {
		fileWords[w] = true
	}
}

// addFile makes an attached file a source the model can read and cite.
func (s *session) addFile(f File) int {
	n := len(s.sources) + 1
	s.sources = append(s.sources, Source{N: n, Title: f.Name, Book: "Attached file"})
	s.files[n] = f.Text
	return n
}

// number makes the files in a conversation sources, in the order they were
// attached, and returns their numbers by message.
func (s *session) number(history []UIMessage) map[int][]int {
	nums := map[int][]int{}
	for i, m := range history {
		if m.Role != "user" {
			continue
		}
		for _, f := range m.Files {
			nums[i] = append(nums[i], s.addFile(f))
		}
	}
	return nums
}

// fileNotes returns what each message shows of its files when they may use
// budget bytes in all, newer messages first. It also names the newest
// message's files that aren't shown whole.
func fileNotes(history []UIMessage, nums map[int][]int, budget int) (map[int]string, []string) {
	notes := map[int]string{}
	var partial []string
	if len(history) == 0 || len(nums) == 0 {
		return notes, nil
	}
	newest := len(history) - 1
	q, left := terms(history[newest].Text), budget
	for i := newest; i >= 0; i-- {
		var note string
		for j, n := range nums[i] {
			f := history[i].Files[j]
			_, _, parts := part(f.Text, 1)
			whole := false
			switch {
			case parts == 0:
				note += fmt.Sprintf("\n\n[Attached file [%d] “%s”: its text is no longer here. Ask the user to attach it again.]", n, f.Name)
				whole = true // nothing more to show
			case len(f.Text) <= left:
				note += fmt.Sprintf("\n\n[Attached file [%d] “%s”]\n%s\n[End of file [%d]]", n, f.Name, f.Text, n)
				left -= len(f.Text)
				whole = true
			case left >= passageLen:
				ex := excerpt(f.Text, q, min(left, readChunk))
				note += fmt.Sprintf("\n\n[Attached file [%d] “%s”, %d parts. Shown: its beginning and the passages that best match the question. Read a whole part with read_article, source %d.]\n%s\n[End of excerpt from [%d]]", n, f.Name, parts, n, ex, n)
				left -= len(ex)
			default:
				note += fmt.Sprintf("\n\n[Attached file [%d] “%s”, %d parts. Search it with search_library or read it with read_article, source %d.]", n, f.Name, parts, n)
			}
			if i == newest && !whole {
				partial = append(partial, f.Name)
			}
		}
		if note != "" {
			notes[i] = note
		}
	}
	return notes, partial
}

// terms are the words of a question worth looking for.
func terms(q string) []string {
	var out []string
	for _, t := range findex.Tokenize(q) {
		if !t.Extra && !findex.IsStop(t.Text) && !fileWords[t.Text] && !slices.Contains(out, t.Text) {
			out = append(out, t.Text)
		}
	}
	return out
}

type span struct{ start, end int }

// passages splits text into pieces of about passageLen bytes, at line ends
// where it can.
func passages(text string) []span {
	var out []span
	for start := 0; start < len(text); {
		end := min(start+passageLen, len(text))
		if end < len(text) {
			if i := strings.LastIndexByte(text[start:end], '\n'); i > passageLen/3 {
				end = start + i + 1
			} else if i := strings.LastIndexByte(text[start:end], ' '); i > passageLen/3 {
				end = start + i + 1
			}
			for end < len(text) && !utf8.RuneStart(text[end]) {
				end++
			}
		}
		out = append(out, span{start, end})
		start = end
	}
	return out
}

// scores rates each passage by the question's words in it; rarer words count more.
func scores(text string, ps []span, q []string) []float64 {
	out := make([]float64, len(ps))
	if len(q) == 0 {
		return out
	}
	has := make([]map[string]bool, len(ps))
	df := map[string]int{}
	for i, p := range ps {
		has[i] = map[string]bool{}
		for _, t := range findex.Tokenize(text[p.start:p.end]) {
			if slices.Contains(q, t.Text) && !has[i][t.Text] {
				has[i][t.Text] = true
				df[t.Text]++
			}
		}
	}
	for i := range ps {
		for t := range has[i] {
			out[i] += math.Log(1 + float64(len(ps))/float64(df[t]))
		}
	}
	return out
}

// best lists the passages that match, best first.
func best(sc []float64) []int {
	var out []int
	for i, v := range sc {
		if v > 0 {
			out = append(out, i)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return sc[out[a]] > sc[out[b]] })
	return out
}

// excerpt is as much of a long text as fits in budget: its beginning, then
// the passages that best match the question, in the order they appear.
func excerpt(text string, q []string, budget int) string {
	ps := passages(text)
	pick := map[int]bool{0: true}
	used := ps[0].end - ps[0].start
	for _, i := range best(scores(text, ps, q)) {
		if l := ps[i].end - ps[i].start; used+l <= budget {
			pick[i], used = true, used+l
		}
	}
	_, _, parts := part(text, 1)
	if len(pick) == 1 { // nothing matched: as much of the beginning as fits
		end := min(budget, len(text))
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		return fmt.Sprintf("[Part 1 of %d]\n%s", parts, text[:end])
	}
	var sb strings.Builder
	for i, p := range ps {
		if !pick[i] {
			continue
		}
		if i == 0 || !pick[i-1] {
			if i > 0 {
				sb.WriteString("\n…\n")
			}
			fmt.Fprintf(&sb, "[Part %d of %d]\n", p.start/readChunk+1, parts)
		}
		sb.WriteString(text[p.start:p.end])
	}
	return sb.String()
}

// searchFiles finds the passages of attached files that match a search, as
// numbered results like the library's.
func (s *session) searchFiles(query string) string {
	q := terms(query)
	if len(q) == 0 || len(s.files) == 0 {
		return ""
	}
	type hit struct {
		n     int
		score float64
		p     span
	}
	var hits []hit
	for n, text := range s.files {
		ps := passages(text)
		sc := scores(text, ps, q)
		top := best(sc)
		for _, i := range top[:min(2, len(top))] {
			hits = append(hits, hit{n, sc[i], ps[i]})
		}
	}
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].score != hits[b].score {
			return hits[a].score > hits[b].score
		}
		return hits[a].n < hits[b].n
	})
	var sb strings.Builder
	for _, h := range hits {
		text := s.files[h.n]
		fmt.Fprintf(&sb, "[%d] %s, part %d (attached file)\n    %s\n", h.n, s.sources[h.n-1].Title, h.p.start/readChunk+1, truncate(bestLine(text[h.p.start:h.p.end], q), 300))
	}
	return sb.String()
}

// bestLine is the line of a passage with most of the question's words.
func bestLine(passage string, q []string) string {
	top, most := "", -1
	for _, line := range strings.Split(passage, "\n") {
		n := 0
		for _, t := range findex.Tokenize(line) {
			if slices.Contains(q, t.Text) {
				n++
			}
		}
		if n > most {
			top, most = strings.TrimSpace(line), n
		}
	}
	return top
}
