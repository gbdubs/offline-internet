package findex

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
)

// Many sources carry translations beside their English pages, as "Page/es" or
// under a site's "/ko/" section. Each indexed entry is tagged with a language
// so these can be hidden by default without being lost.

type language struct{ Code, Name string }

// Languages lists what entries are tagged with. Index 0 is English, which is
// also what anything undetected counts as.
var Languages = []language{{"en", "English"}, {"es", "Spanish"}, {"fr", "French"}, {"de", "German"}, {"pt", "Portuguese"}, {"it", "Italian"},
	{"nl", "Dutch"}, {"ru", "Russian"}, {"uk", "Ukrainian"}, {"pl", "Polish"}, {"cs", "Czech"}, {"ro", "Romanian"}, {"hu", "Hungarian"},
	{"sv", "Swedish"}, {"da", "Danish"}, {"no", "Norwegian"}, {"fi", "Finnish"}, {"el", "Greek"}, {"tr", "Turkish"}, {"ar", "Arabic"},
	{"fa", "Persian"}, {"he", "Hebrew"}, {"ur", "Urdu"}, {"hi", "Hindi"}, {"bn", "Bengali"}, {"ne", "Nepali"}, {"ta", "Tamil"}, {"te", "Telugu"},
	{"zh", "Chinese"}, {"ja", "Japanese"}, {"ko", "Korean"}, {"vi", "Vietnamese"}, {"th", "Thai"}, {"id", "Indonesian"}, {"ms", "Malay"},
	{"tl", "Tagalog"}, {"my", "Burmese"}, {"km", "Khmer"}, {"lo", "Lao"}, {"sw", "Swahili"}, {"am", "Amharic"}, {"so", "Somali"}, {"ha", "Hausa"},
	{"ht", "Haitian Creole"}, {"ca", "Catalan"}, {"mr", "Marathi"}, {"gu", "Gujarati"}, {"pa", "Punjabi"}, {"kn", "Kannada"}, {"ml", "Malayalam"},
	{"si", "Sinhala"}, {"bg", "Bulgarian"}, {"sk", "Slovak"}, {"sl", "Slovenian"}, {"hr", "Croatian"}, {"sr", "Serbian"}, {"bs", "Bosnian"}, {"lt", "Lithuanian"},
	{"lv", "Latvian"}, {"et", "Estonian"}, {"sq", "Albanian"}, {"hy", "Armenian"}, {"ka", "Georgian"}, {"az", "Azerbaijani"}, {"kk", "Kazakh"}, {"uz", "Uzbek"},
	{"ps", "Pashto"}, {"ku", "Kurdish"}, {"af", "Afrikaans"}, {"is", "Icelandic"}, {"ga", "Irish"}, {"cy", "Welsh"}, {"eu", "Basque"}, {"gl", "Galician"},
	{"zu", "Zulu"}, {"xh", "Xhosa"}, {"yo", "Yoruba"}, {"ig", "Igbo"}, {"mg", "Malagasy"}, {"rw", "Kinyarwanda"}, {"mul", "Multiple languages"}, {"other", "Other languages"}}

var langIndex = func() map[string]uint8 {
	m := map[string]uint8{}
	for i, l := range Languages {
		m[l.Code] = uint8(i)
		m[strings.ToLower(l.Name)] = uint8(i)
	}
	for k, v := range map[string]string{"spa": "es", "espanol": "es", "español": "es", "fra": "fr", "fre": "fr", "francais": "fr", "français": "fr",
		"deu": "de", "ger": "de", "deutsch": "de", "por": "pt", "ita": "it", "nld": "nl", "dut": "nl", "rus": "ru", "zho": "zh", "chi": "zh",
		"jpn": "ja", "kor": "ko", "ara": "ar", "hin": "hi", "vie": "vi", "tha": "th", "ind": "id", "swa": "sw", "tur": "tr", "pol": "pl"} {
		m[k] = m[v]
	}
	return m
}()

const (
	langEnglish = uint8(0)
	langAll     = uint8(255)
)

func langOther() uint8 { return langIndex["other"] }

// NormalizeLang maps what someone typed to a language code, "all", or "".
func NormalizeLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "all" || s == "any" {
		return "all"
	}
	if i, ok := langIndex[s]; ok {
		return Languages[i].Code
	}
	return ""
}

func langCode(i uint8) string {
	if int(i) < len(Languages) {
		return Languages[i].Code
	}
	return "other"
}

// exactLang recognizes a language tag such as "es", "pt-br" or "zh-hans". Only
// short codes count here, so ordinary path words aren't mistaken for one.
func exactLang(seg string) (uint8, bool) {
	s := strings.ToLower(seg)
	if s != seg {
		return 0, false
	}
	if i := strings.IndexAny(s, "-_"); i == 2 || i == 3 {
		s = s[:i]
	}
	// These are also everyday path words on crawled sites.
	if len(s) < 2 || len(s) > 3 || s == "no" || s == "my" || s == "id" || s == "so" || s == "am" || s == "he" || s == "is" || s == "af" || s == "ga" {
		return 0, false
	}
	i, ok := langIndex[s]
	return i, ok && i != langEnglish
}

// pathLang reads the language from a crawled site's address, such as
// "www.ready.gov/ko/plan" or "medlineplus.gov/spanish/ency".
func pathLang(u string) uint8 {
	parts := strings.Split(u, "/")
	if len(parts) < 2 || !strings.Contains(parts[0], ".") {
		return langEnglish
	}
	seg := parts[1]
	if seg == "languages" {
		return langIndex["mul"]
	}
	if seg == "spanish" || seg == "espanol" || seg == "es" {
		return langIndex["es"]
	}
	if i, ok := exactLang(seg); ok {
		return i
	}
	return langEnglish
}

// subpageLang finds a translation stored as "Page/es", returning the page it
// translates. The caller confirms that page exists.
func subpageLang(u, name string) (uint8, string) {
	i := strings.LastIndexByte(u, '/')
	j := strings.LastIndexByte(name, '/')
	if i <= 0 || j <= 0 {
		return 0, ""
	}
	m := subpageCode.FindStringSubmatch(u[i+1:])
	if m == nil || m[1] == "en" {
		return 0, ""
	}
	l, ok := langIndex[m[1]]
	if !ok {
		l = langOther()
	}
	return l, strings.TrimSpace(name[:j])
}

// scriptLang recognizes names written mostly in a non-Latin script.
func scriptLang(name string) uint8 {
	type script struct {
		table *unicode.RangeTable
		code  string
	}
	scripts := []script{{unicode.Cyrillic, "ru"}, {unicode.Arabic, "ar"}, {unicode.Han, "zh"}, {unicode.Hiragana, "ja"}, {unicode.Katakana, "ja"},
		{unicode.Hangul, "ko"}, {unicode.Devanagari, "hi"}, {unicode.Bengali, "bn"}, {unicode.Thai, "th"}, {unicode.Greek, "el"}, {unicode.Hebrew, "he"},
		{unicode.Tamil, "ta"}, {unicode.Telugu, "te"}, {unicode.Myanmar, "my"}, {unicode.Khmer, "km"}, {unicode.Lao, "lo"}, {unicode.Ethiopic, "am"}}
	letters, other := 0, 0
	counts := map[string]int{}
	for _, r := range name {
		if !unicode.IsLetter(r) {
			continue
		}
		letters++
		if r < 0x250 {
			continue
		}
		other++
		for _, s := range scripts {
			if unicode.Is(s.table, r) {
				counts[s.code]++
				break
			}
		}
	}
	if letters == 0 || other*10 < letters*6 {
		return langEnglish
	}
	best, code := 0, "other"
	for c, n := range counts {
		if n > best {
			best, code = n, c
		}
	}
	return langIndex[code]
}

var commonWords = func() map[string]map[string]bool {
	m := map[string]map[string]bool{}
	for code, list := range map[string]string{
		"en": "the of and to in is that for it with as was on are by this be from at or an which have can you",
		"es": "el la los las de del y en que un una por con para es se como más su al lo pero sus este esta",
		"fr": "le la les des du et en que un une pour dans est sur au avec par qui ce plus sont aux ou nous",
		"de": "der die das und den von zu mit ist für auf des ein eine nicht sich dem im auch werden wird",
		"pt": "o a os as de do da em que um uma para com não dos das por é se na no mais como ao",
		"it": "il la di che e un una per con del della in è sono le gli dei nel alla si più anche",
		"nl": "de het een en van in is dat op te voor met zijn niet aan er ook bij naar om",
		"id": "yang dan di untuk dengan dari ini pada dalam itu tidak ke adalah atau juga",
		"sw": "na ya wa kwa ni za katika la hii kama au cha vya kuwa",
	} {
		m[code] = map[string]bool{}
		for _, w := range strings.Fields(list) {
			m[code][w] = true
		}
	}
	return m
}()

// textLang identifies running text by its most common words. It returns
// English unless another language clearly leads.
func textLang(text string, need int) (lang uint8, sure bool) {
	counts := map[string]int{}
	seen := 0
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if seen++; seen > 400 {
			break
		}
		for code, words := range commonWords {
			if words[w] {
				counts[code]++
			}
		}
	}
	best, code := 0, ""
	for c, n := range counts {
		if c != "en" && n > best {
			best, code = n, c
		}
	}
	en := counts["en"]
	if best >= need && best*2 > en*3 {
		return langIndex[code], true
	}
	return langEnglish, en >= need
}

var subpageCode = regexp.MustCompile(`^([a-z]{2})(?:-[a-z]{2,4})?$`)

var htmlLangRE = regexp.MustCompile(`(?i)<html[^>]*\blang=["']?([a-zA-Z-]{2,10})`)

// pageLang works out the language of an article from its contents.
func pageLang(page []byte) uint8 {
	var text strings.Builder
	rest := page
	for text.Len() < 3000 {
		i := bytes.Index(rest, []byte("<p"))
		if i < 0 {
			break
		}
		rest = rest[i+2:]
		e := bytes.Index(rest, []byte("</p>"))
		if e < 0 {
			break
		}
		if gt := bytes.IndexByte(rest[:e], '>'); gt >= 0 && e-gt < 8000 {
			text.WriteString(plainText(rest[gt+1 : e]))
			text.WriteByte(' ')
		}
		rest = rest[e:]
	}
	l, sure := textLang(text.String(), 10)
	if l != langEnglish || sure {
		return l
	}
	head := page
	if len(head) > 2048 {
		head = head[:2048]
	}
	if m := htmlLangRE.FindSubmatch(head); m != nil {
		code := strings.ToLower(string(m[1]))
		if i := strings.IndexByte(code, '-'); i > 0 {
			code = code[:i]
		}
		if x, ok := langIndex[code]; ok {
			return x
		}
	}
	return langEnglish
}

// archiveLang reads an archive's declared language; "mul" counts as English
// because its entries are tagged one by one.
func archiveLang(meta string) uint8 {
	first := strings.ToLower(strings.TrimSpace(strings.SplitN(meta, ",", 2)[0]))
	if i, ok := langIndex[first]; ok && first != "mul" {
		return i
	}
	return langEnglish
}

// LikelyEnglish identifies translations that would otherwise crowd out other
// results for a short English query. Unknown languages count as English.
func LikelyEnglish(text, path string) bool {
	if pathLang(path) != langEnglish || scriptLang(text[:min(len(text), 600)]) != langEnglish {
		return false
	}
	if l, _ := subpageLang(path, path); l != langEnglish {
		return false
	}
	l, _ := textLang(text, 6)
	return l == langEnglish
}
