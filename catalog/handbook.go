package catalog

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
)

//go:embed handbook.json
var embeddedHandbook []byte

// HandbookPage explains one part of Ark. The assistant answers questions about
// Ark from these pages, so they must stay true when Ark changes.
type HandbookPage struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Keywords   string   `json:"keywords"`
	Link       string   `json:"link"`
	LinkLabel  string   `json:"linkLabel"`
	Guide      string   `json:"guide,omitempty"`
	GuideLabel string   `json:"guideLabel,omitempty"`
	Text       []string `json:"text"`
}

// Href is where the page opens in Ark.
func (p HandbookPage) Href() string { return "#/help?p=" + p.ID }

// LoadHandbook returns Ark's own documentation.
func LoadHandbook() ([]HandbookPage, error) {
	var f struct {
		Pages []HandbookPage `json:"pages"`
	}
	err := json.Unmarshal(embeddedHandbook, &f)
	return f.Pages, err
}

func helpWords(s string) []string {
	s = strings.NewReplacer("'", "", "’", "").Replace(strings.ToLower(s))
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func wordSet(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

var (
	notTheApp  = wordSet("noah noahs covenant biblical bible genesis flood survival evolved encounter invest etf")
	arcBefore  = wordSet("a an the this that of electric story character plot narrative circular reflex plasma welding")
	arcAfter   = wordSet("welding welder weld flash lamp lamps length second seconds minute minutes furnace fault light reactor discharge browser de")
	appCues    = wordSet("work works working edit editing change changing modify modifying customize update updating install source code app program software open built made license")
	appPhrases = []string{"this app", "this application", "this program", "this software", "the app we", "how do you work", "who made you", "who built you", "your source code", "your code"}
	helpStop   = wordSet(`a about also am an and any app application are arc ark as at be been but by can could did do does doing for from get go got had has have
		how i if im in into is it its just know like me meant mean mine my need of on or our out please possible program re really run running should so software
		some sorry tell than that the their them then there these they thing things this to too us use using very want was we were what when where which who why
		will with would you your`)
)

// asksAboutArk reports whether a message is about this app rather than, say,
// Noah's ark or an electric arc. "Arc" is a common way to mistype the name.
func asksAboutArk(text string) bool {
	lower := " " + strings.Join(helpWords(text), " ") + " "
	for _, p := range appPhrases {
		if strings.Contains(lower, " "+p+" ") {
			return true
		}
	}
	w := helpWords(text)
	if slices.ContainsFunc(w, func(x string) bool { return notTheApp[x] }) {
		return false
	}
	cue := slices.ContainsFunc(w, func(x string) bool { return appCues[x] })
	for i, x := range w {
		before, after := "", ""
		if i > 0 {
			before = w[i-1]
		}
		if i+1 < len(w) {
			after = w[i+1]
		}
		switch x {
		case "ark":
			if before != "the" && before != "an" || cue {
				return true
			}
		case "arc":
			if cue && !arcBefore[before] && !arcAfter[after] && !slices.Contains(w, "browser") {
				return true
			}
		}
	}
	return false
}

func helpStem(w string) string {
	for _, end := range []string{"ing", "ed", "es", "s"} {
		if len(w) > len(end)+3 && strings.HasSuffix(w, end) {
			return strings.TrimSuffix(w, end)
		}
	}
	return w
}

func helpTerms(text string) []string {
	var out []string
	for _, w := range helpWords(text) {
		if !helpStop[w] && !slices.Contains(out, helpStem(w)) {
			out = append(out, helpStem(w))
		}
	}
	return out
}

func stems(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range helpWords(text) {
		out[helpStem(w)] = true
	}
	return out
}

// FindHandbook chooses the pages that answer the newest of a person's messages,
// or nothing if it isn't about Ark. A short follow-up or correction, such as
// "sorry, I meant Ark", is read together with the message before it.
func FindHandbook(messages []string) []HandbookPage {
	if len(messages) == 0 {
		return nil
	}
	last := messages[len(messages)-1]
	prev := ""
	if len(messages) > 1 && len(helpWords(last)) <= 15 {
		prev = messages[len(messages)-2]
	}
	if !asksAboutArk(last) && (prev == "" || !asksAboutArk(prev)) {
		return nil
	}
	if !asksAboutArk(last) && len(helpTerms(last)) > 4 {
		return nil // a new subject, not a follow-up
	}
	pages, err := LoadHandbook()
	if err != nil {
		return nil
	}
	lastTerms, prevTerms := helpTerms(last), helpTerms(prev)
	scores := make([]int, len(pages))
	best := 0
	for i, p := range pages {
		title, keys, body := stems(p.Title+" "+p.Summary), stems(p.Keywords), stems(strings.Join(p.Text, " "))
		score := func(t string) int {
			switch {
			case keys[t]:
				return 4
			case title[t]:
				return 3
			case body[t]:
				return 1
			}
			return 0
		}
		for _, t := range lastTerms {
			scores[i] += 2 * score(t)
		}
		for _, t := range prevTerms {
			scores[i] += score(t)
		}
		best = max(best, scores[i])
	}
	if best == 0 {
		if len(lastTerms)+len(prevTerms) == 0 { // "What is Ark?"
			return pages[:1]
		}
		return nil
	}
	if best < 4 { // only passing mentions: probably a question for the library
		return nil
	}
	var out []HandbookPage
	for range 3 {
		top := -1
		for i := range pages {
			if scores[i]*3 >= best && scores[i] > 0 && (top < 0 || scores[i] > scores[top]) {
				top = i
			}
		}
		if top < 0 {
			break
		}
		out = append(out, pages[top])
		scores[top] = 0
	}
	return out
}
