package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type readerLibrary struct {
	queries     []string
	hits        []Hit
	unavailable bool
	onSearch    func()
}

func (l *readerLibrary) Collections() map[string][]string { return nil }
func (l *readerLibrary) AboutArk([]string) *ArkHelp       { return nil }
func (l *readerLibrary) Search(context.Context, string, string, int) ([]Hit, error) {
	return nil, errors.New("unexpected article search")
}
func (l *readerLibrary) Read(context.Context, string) (string, string, error) {
	return "", "", errors.New("unexpected read")
}
func (l *readerLibrary) FindsPassages() bool { return !l.unavailable }
func (l *readerLibrary) ReaderPassages(ctx context.Context, query string) ([]Hit, error) {
	l.queries = append(l.queries, query)
	if l.onSearch != nil {
		l.onSearch()
	}
	if query == "failed" {
		return nil, errors.New("search failed")
	}
	return l.hits, ctx.Err()
}

// Exercise Chat across the actual HTTP and streaming boundaries. Only the
// local model responses and the archive search are fixtures.
func readerEngine(t *testing.T, route, selection string, checkAnswer func(string, bool)) *Engine {
	t.Helper()
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r) // use the production token estimate
			return
		}
		var body struct {
			Stream   bool
			Messages []chatMsg
			Tools    []json.RawMessage
			Seed     int
			Max      int `json:"max_tokens"`
			Options  struct {
				Think bool `json:"enable_thinking"`
			} `json:"chat_template_kwargs"`
			Format struct {
				Schema struct {
					Name   string
					Strict bool
				} `json:"json_schema"`
			} `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body.Stream {
			if len(body.Tools) == 0 && (!body.Options.Think || body.Seed != 728 || body.Max != 2048) {
				t.Error("incorrect reader answer settings")
			}
			last := body.Messages[len(body.Messages)-1]
			checkAnswer(last.Content.(string), len(body.Tools) > 0)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Answer.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		if len(body.Tools) != 0 || body.Options.Think || body.Max != 256 || body.Seed != 728 || !body.Format.Schema.Strict {
			t.Error("expected a short, constrained decision without tools")
		}
		answer := route
		switch body.Format.Schema.Name {
		case "route":
		case "select":
			answer = selection
		default:
			t.Errorf("unknown stage %q", body.Format.Schema.Name)
		}
		if answer == "" {
			t.Errorf("unexpected %s", body.Format.Schema.Name)
		}
		finish := "stop"
		if strings.HasPrefix(answer, "cut:") {
			finish = "length"
			answer = strings.TrimPrefix(answer, "cut:")
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":%q,"message":{"content":%q}}]}`, finish, answer)
	})
	e.model = readerModel
	return e
}

func readTurn(t *testing.T, e *Engine, lib *readerLibrary, history []UIMessage) (done Event, notice bool) {
	t.Helper()
	var text string
	err := e.Chat(t.Context(), lib, ModelChoice{Model: readerModel}, history, func(ev Event) {
		switch ev.Type {
		case "done":
			done = ev
		case "notice":
			notice = true
		case "delta":
			text += ev.Text
		}
	})
	if err != nil || done.Type != "done" || text != "Answer." {
		t.Fatalf("Chat: %v, %q, %+v", err, text, done)
	}
	return
}

func TestReaderSearchAndReuse(t *testing.T) {
	lib := &readerLibrary{hits: []Hit{
		{Title: "Other", Link: "/files/other", Passage: "Rejected text"},
		{Title: "Guide", Link: "/files/guide.pdf#page=6", Source: "Manual", Passage: "Verbatim fact"},
	}}
	history := []UIMessage{{Role: "user", Text: "First question"}}
	check := func(last string, tools bool) {
		if tools || !strings.Contains(last, "Verbatim fact") || strings.Contains(last, "Rejected text") || !strings.Contains(last, `"source":1`) {
			t.Errorf("unexpected answer context: %s, tools=%v", last, tools)
		}
	}
	e := readerEngine(t, `{"action":"search","query":"failed","alternative":"   a   fact "}`, `{"blocks":[1,1]}`, check)
	done, notice := readTurn(t, e, lib, history)
	if notice || !slices.Equal(lib.queries, []string{"failed", "a fact"}) || done.Reading == nil || !slices.Equal(done.Reading.Queries, lib.queries) || len(done.Reading.Excerpts) != 1 || len(done.Sources) != 1 || done.Sources[0].Link != lib.hits[1].Link {
		t.Fatalf("unexpected record: %+v, queries %v", done, lib.queries)
	}
	history = append(history, UIMessage{Role: "assistant", Text: "Answer.", Reading: done.Reading}, UIMessage{Role: "user", Text: "Follow-up"})
	e = readerEngine(t, `{"action":"reuse"}`, "", check)
	again, _ := readTurn(t, e, lib, history)
	if len(lib.queries) != 2 || again.Reading != nil || !slices.Equal(again.Sources, done.Sources) {
		t.Errorf("reuse: %+v", again)
	}
	e = readerEngine(t, `{"action":"search","query":"A FACT","alternative":"last"}`, `{"blocks":[]}`, func(last string, tools bool) {
		if tools || last != "Follow-up" {
			t.Errorf("stale evidence: %q", last)
		}
	})
	last, notice := readTurn(t, e, lib, history)
	if !notice || len(last.Sources) != 0 || !slices.Equal(lib.queries, []string{"failed", "a fact", "last"}) {
		t.Errorf("duplicate search or stale evidence: %+v %v", last, lib.queries)
	}
}

func TestReaderRejectsBadSelection(t *testing.T) {
	for _, s := range []string{`{}`, `{"blocks":[null]}`, `{"blocks":[0,-1]}`, `{"blocks":[1]}`, `{"blocks":[0,0,0,0]}`, `cut:{"blocks":[0]}`} {
		t.Run(s, func(t *testing.T) {
			e := readerEngine(t, `{"action":"search","query":"lookup"}`, s, func(last string, tools bool) {
				if tools || last != "Question" {
					t.Errorf("invalid selection was included: %q", last)
				}
			})
			lib := &readerLibrary{hits: []Hit{{Passage: "Unverified"}}}
			done, notice := readTurn(t, e, lib, []UIMessage{{Role: "user", Text: "Question"}})
			if !notice || len(done.Sources) > 0 || done.Reading == nil || len(done.Reading.Excerpts) > 0 {
				t.Errorf("unexpected sources: %+v", done)
			}
		})
	}
}

func TestReaderRouting(t *testing.T) {
	for _, tc := range []struct {
		route string
		tools bool
	}{
		{`{"action":"direct"}`, false},
		{`{"action":"tools"}`, true},
		{`cut:{"action":"search"}`, true},
		{`bad JSON`, true},
	} {
		e := readerEngine(t, tc.route, "", func(last string, tools bool) {
			if tools != tc.tools || last != "Question" {
				t.Errorf("route %q tools=%v, content %q", tc.route, tools, last)
			}
		})
		lib := &readerLibrary{}
		done, _ := readTurn(t, e, lib, []UIMessage{{Role: "user", Text: "Question"}})
		if len(lib.queries) > 0 || done.Reading != nil || len(done.Sources) > 0 {
			t.Error("unexpected reading")
		}
	}
	if canRead("llm-small", &readerLibrary{}, nil) || canRead(readerModel, &readerLibrary{unavailable: true}, nil) {
		t.Error("reader needs Medium and Passage finder")
	}
	for _, m := range []UIMessage{
		{Images: []string{"photo"}}, {Calc: &SheetDraft{}}, {Files: []File{{Name: "list"}}},
		{Text: "(I'm reading “Article”)"},
		{Sheet: &SheetDraft{Title: "Cost"}},
	} {
		if canRead(readerModel, &readerLibrary{}, []UIMessage{m, {Text: "Follow-up"}}) {
			t.Errorf("bypassed tools for %+v", m)
		}
	}
}

func TestReaderHistoryAndLimits(t *testing.T) {
	ex := Excerpt{Link: "/kiwix/content/book/article#heading", Text: "local"}
	old := UIMessage{Role: "assistant", Reading: &Reading{Queries: []string{"One", "Two"}, Excerpts: []Excerpt{ex, {Link: "https://example.org", Text: "bad"}}}}
	last := UIMessage{Role: "assistant", Reading: &Reading{Queries: []string{"THREE"}}}
	q := UIMessage{Role: "user", Text: "Question"}
	h := []UIMessage{q, old, q, last, q}
	packet, queries := recentReading(h)
	if !slices.Equal(packet, []Excerpt{ex}) || !slices.Equal(queries, []string{"three", "one", "two"}) {
		t.Fatalf("history %+v %v", packet, queries)
	}
	// Three searches are behind it. A new question may still look once, but
	// not a second time.
	e := readerEngine(t, `{"action":"search","query":"four","alternative":"five"}`, "", func(last string, tools bool) {
		if tools || last != q.Text {
			t.Error("a search that found nothing should answer without evidence")
		}
	})
	lib := &readerLibrary{}
	done, notice := readTurn(t, e, lib, h)
	if !notice || !slices.Equal(lib.queries, []string{"four"}) || done.Reading == nil || !slices.Equal(done.Reading.Queries, []string{"four"}) {
		t.Fatalf("search budget: %v %+v", lib.queries, done.Reading)
	}
	for range 4 {
		h = append(h, UIMessage{Role: "assistant"}, q)
	}
	if packet, queries := recentReading(h); len(packet)+len(queries) > 0 {
		t.Fatal("didn't expire old work")
	}
}

func TestReaderContextAndCancellation(t *testing.T) {
	e := readerEngine(t, `{"action":"search","query":"fact"}`, `{"blocks":[0]}`, func(string, bool) { t.Error("unexpected answer") })
	lib := &readerLibrary{hits: []Hit{{Link: "/files/manual", Passage: "Useful fact"}}}
	base, _, err := e.ensure(t.Context(), ModelChoice{Model: readerModel}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newTestSession()
	noticed := false
	s.emit = func(ev Event) {
		if ev.Type == "notice" {
			noticed = true
		}
	}
	msgs := []chatMsg{{Role: "system"}, {Role: "user", Content: "Latest"}}
	r := &room{limit: 100, newest: 1, count: func(_ context.Context, m []chatMsg, _ []map[string]any) int {
		if strings.Contains(m[1].Content.(string), "Passages Ark looked up") {
			return 101
		}
		return 99
	}}
	record, ok := s.prepareReading(t.Context(), base, lib, nil, msgs, r)
	if !ok || !noticed || len(s.sources) != 0 || msgs[1].Content != "Latest" || record == nil || len(record.Excerpts) != 0 {
		t.Fatalf("oversized excerpts displaced the user message: %+v", record)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	lib.onSearch = cancel
	err = e.Chat(ctx, lib, ModelChoice{Model: readerModel}, []UIMessage{{Role: "user", Text: "Question"}}, func(Event) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestReaderBlocksAndMemory(t *testing.T) {
	text := strings.Repeat("界", 250) + ". " + strings.Repeat("é", 2300)
	hits := make([]Hit, 7)
	for i := range hits {
		hits[i] = Hit{Passage: text, Title: "Book"}
	}
	blocks := passageBlocks(hits)
	if len(blocks) == 0 || blocks[0].Text != strings.Repeat("界", 250)+"." {
		t.Fatal("expected a sentence break")
	}
	total := 0
	for _, b := range blocks {
		n := utf8.RuneCountInString(b.Text)
		if !utf8.ValidString(b.Text) || n > 520 || !strings.Contains(text, b.Text) {
			t.Fatalf("bad block of %d characters", n)
		}
		total += n
	}
	if total != 6*2399 {
		t.Errorf("got %d characters", total)
	}
	for _, tc := range []struct {
		model         string
		ram, expected int
	}{
		{readerModel, 8, 8192}, {readerModel, 16, 16384}, {readerModel, 32, 32768}, {"llm-small", 16, 32768},
	} {
		if got := modelContext(Model{ID: tc.model, Context: 32768}, tc.ram); got != tc.expected {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}

// A reader that tells the person about its passages is asked once for the
// same answer without that, and without its reasoning.
func TestAReaderAnswerThatReportsOnItsPassagesIsWrittenAgain(t *testing.T) {
	first := "Boil it for one minute [1].\n\n**Note:** The provided excerpt on pressure cookers does not apply here."
	again := "Boil it for one minute [1]."
	var thought []bool
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Stream   bool
			Messages []chatMsg
			Options  struct {
				Think bool `json:"enable_thinking"`
			} `json:"chat_template_kwargs"`
			Format struct {
				Schema struct{ Name string } `json:"json_schema"`
			} `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if !body.Stream {
			answer := `{"action":"search","fact":"how long to boil water","query":"boiling water to make it safe","alternative":""}`
			if body.Format.Schema.Name == "select" {
				answer = `{"blocks":[0]}`
			}
			fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, answer)
			return
		}
		thought = append(thought, body.Options.Think)
		say := first
		if last := body.Messages[len(body.Messages)-1]; strings.Contains(fmt.Sprint(last.Content), "cannot see") {
			if body.Messages[len(body.Messages)-2].Content != first {
				t.Errorf("asked again after %+v", body.Messages[len(body.Messages)-2])
			}
			say = again
		}
		b, _ := json.Marshal(say)
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":`+string(b)+`},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	})
	e.model = readerModel
	lib := &readerLibrary{hits: []Hit{{Title: "Boiling water", Link: "/kiwix/content/water/Boiling", Source: "Water guide", Passage: "Boil for one minute."}}}
	ask := func(question string) string {
		thought = nil
		reply := ""
		err := e.Chat(t.Context(), lib, ModelChoice{Model: readerModel}, []UIMessage{{Role: "user", Text: question}}, func(ev Event) {
			switch ev.Type {
			case "delta":
				reply += ev.Text
			case "reset":
				reply = ""
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if reply := ask("How long do I boil it?"); reply != again || len(thought) != 2 || !thought[0] || thought[1] {
		t.Fatalf("reply %q; reasoning %v", reply, thought)
	}
	// A rewrite that comes back empty, or no better, leaves the first answer
	// standing, after the other wording has been tried.
	for _, worse := range []string{"", first + " The provided excerpt is short."} {
		again = worse
		if reply := ask("How long do I boil it?"); reply != first || len(thought) != 3 {
			t.Fatalf("reply %q after %d answers", reply, len(thought))
		}
	}
	// Someone asking about a passage of their own is answered about it.
	if reply := ask("What does the passage I pasted say about boiling?"); reply != first || len(thought) != 1 {
		t.Fatalf("reply %q; asked %d times", reply, len(thought))
	}
	for _, ok := range []string{"Boil it for one minute [1].", "Check the sources listed in your county's guide.", "The reference range is 4 to 6 mmol/L [2].", "Your county library may lend a pressure canner."} {
		if sourceTalk.MatchString(ok) {
			t.Errorf("%q is not talk about the passages", ok)
		}
	}
	for _, talk := range []string{"Regarding the Library Passages: they do not confirm it.", "The provided library text is about gasification.", "The provided density table is messy.", "Note on Reference [1]: not relevant.", "The search results did not cover dogs."} {
		if !sourceTalk.MatchString(talk) {
			t.Errorf("%q is talk about the passages", talk)
		}
	}
}
