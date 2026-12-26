package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestUnitPreferences(t *testing.T) {
	if (*ImperialUnits)(nil).prompt() != "" {
		t.Fatal("unexpected defaults for legacy clients")
	}
	for _, tc := range []struct {
		units ImperialUnits
		want  string
	}{
		{ImperialUnits{Temperature: true}, "Fahrenheit for temperatures, kilometers and meters for distance, speed and elevation, and metric units"},
		{ImperialUnits{Distance: true, Other: true}, "Celsius for temperatures, miles and feet for distance, speed and elevation, and imperial units"},
	} {
		if got := tc.units.prompt(); !strings.Contains(got, tc.want) {
			t.Errorf("prompt %q missing %q", got, tc.want)
		}
	}
}

func TestHandbookAnswerUsesThePage(t *testing.T) {
	if got := handbookAnswer(HelpPage{Text: "One.\nTwo.\nThree."}); got != "One. [1]\n\nTwo. [1]" {
		t.Fatalf("got %q", got)
	}
}

func TestReplyFilterHidesToolMarkup(t *testing.T) {
	for _, c := range []struct {
		chunks []string
		want   string
	}{
		{[]string{"<tool_call>\n<function=search_library>"}, ""},
		{[]string{"<to", "ol_c", "all>", "x"}, ""},
		{[]string{"Here is it. <fun", "ction=read>"}, "Here is it. "},
		{[]string{"1 < 2 and ", "<b> stays"}, "1 < 2 and <b> stays"},
		{[]string{"ends with <"}, "ends with <"},
	} {
		var f replyFilter
		got := ""
		for _, s := range c.chunks {
			got += f.write(s)
		}
		got += f.flush()
		if got != c.want {
			t.Errorf("%q: got %q, want %q", c.chunks, got, c.want)
		}
	}
}

func newTestSession() *session {
	return &session{byLink: map[string]int{}, files: map[int]string{}, emit: func(Event) {}}
}

// homesteadLog is a long file with one fact deep inside it.
func homesteadLog() string {
	var sb strings.Builder
	sb.WriteString("# Homestead log\n")
	for i := 1; i < 400; i++ {
		if i == 300 {
			sb.WriteString("Entry 300: Labeled the breakers. The well pump is on breaker C7 in the garage panel.\n")
			continue
		}
		fmt.Fprintf(&sb, "Entry %d: Oiled the hand pump and noted the weather was clear.\n", i)
	}
	return sb.String()
}

func TestAttachedFilesInTheConversation(t *testing.T) {
	s := newTestSession()
	cabin := File{Name: "cabin.docx", Text: "The spare key is under the blue flowerpot. Radio check-in is Sunday at 7 pm on channel 9."}
	log := File{Name: "log.md", Text: homesteadLog()}
	history := []UIMessage{
		{Role: "user", Text: "Where is the key?", Files: []File{cabin}},
		{Role: "assistant", Text: "Under the blue flowerpot [1]."},
		{Role: "user", Text: "Which breaker is the well pump on?", Files: []File{log}},
	}
	nums := s.number(history)
	notes, partial := fileNotes(history, nums, inlineFiles)
	if len(partial) != 1 || partial[0] != "log.md" {
		t.Errorf("partial: %q", partial)
	}
	if len(s.sources) != 2 || s.sources[0].Title != "cabin.docx" || s.sources[1].Book != "Attached file" || s.sources[1].Link != "" {
		t.Fatalf("sources: %+v", s.sources)
	}
	// The short file from earlier is still there in full, for follow-ups.
	if !strings.Contains(notes[0], "[Attached file [1] “cabin.docx”]\n"+cabin.Text) {
		t.Errorf("earlier file: %q", notes[0])
	}
	// The long file shows its beginning and the passage with the answer.
	n := notes[2]
	if !strings.Contains(n, "“log.md”, 5 parts") || !strings.Contains(n, "# Homestead log") || !strings.Contains(n, "breaker C7") || len(n) > readChunk+500 {
		t.Errorf("long file (%d bytes): %.300q", len(n), n)
	}
	if !strings.Contains(n, "[Part 4 of 5]\n") || !strings.Contains(n, "\n…\n") {
		t.Errorf("long file isn't marked with its part: %.300q", n)
	}
	// Asked for a summary, it shows the beginning instead.
	if ex := excerpt(log.Text, terms("Summarize this file"), readChunk); !strings.HasPrefix(ex, "[Part 1 of 5]\n# Homestead log") || len(ex) > readChunk+20 {
		t.Errorf("summary: %.200q", ex)
	}
	// With no room, files are only named, so the model can search them.
	if notes, partial := fileNotes(history, nums, 0); strings.Contains(notes[0], "flowerpot") || !strings.Contains(notes[2], "Search it with search_library") || len(partial) != 1 {
		t.Errorf("no room: %v %q", notes, partial)
	}
	gone := []UIMessage{{Role: "user", Text: "?", Files: []File{{Name: "gone.pdf"}}}}
	if notes, _ := fileNotes(gone, newTestSession().number(gone), inlineFiles); !strings.Contains(notes[0], "attach it again") {
		t.Errorf("empty file: %q", notes[0])
	}
}

func TestSearchingAndReadingAttachedFiles(t *testing.T) {
	s := newTestSession()
	s.addSource(Hit{Title: "Water", Link: "/kiwix/content/water"})
	s.addFile(File{Name: "log.md", Text: homesteadLog()})
	got := s.searchFiles("well pump breaker")
	if !strings.HasPrefix(got, "[2] log.md, part 4 (attached file)\n    Entry 300: Labeled the breakers.") {
		t.Errorf("search: %q", got)
	}
	if s.searchFiles("the of") != "" {
		t.Error("stop words matched")
	}
	got = s.runTool(context.Background(), "read_article", `{"source":2,"part":4}`)
	if !strings.HasPrefix(got, "[2] log.md — part 4 of 5") || !strings.Contains(got, "breaker C7") {
		t.Errorf("read: %.200q", got)
	}
}

func TestChatRejectsRemoteImage(t *testing.T) {
	err := new(Engine).Chat(t.Context(), nil, ModelChoice{}, []UIMessage{{Images: []string{"https://example.com/image.jpg"}}}, nil)
	if err == nil || !strings.Contains(err.Error(), "local image") {
		t.Fatal(err)
	}
}

// loopLibrary answers every search with one passage.
type loopLibrary struct{ searches []string }

func (l *loopLibrary) Collections() map[string][]string {
	return map[string][]string{"water": {"Water guide"}}
}
func (l *loopLibrary) AboutArk([]string) *ArkHelp { return nil }
func (l *loopLibrary) Search(_ context.Context, q, _ string, _ int) ([]Hit, error) {
	l.searches = append(l.searches, q)
	return []Hit{{Title: "Boiling water", Link: "/kiwix/content/water/Boiling", Source: "Water guide", Passage: "Boil for one minute."}}, nil
}
func (l *loopLibrary) Read(context.Context, string) (string, string, error) {
	return "", "", errors.New("unexpected read")
}

// A model often writes before it uses a tool: a note to itself, or an answer
// it then writes again. The person should get one answer, the last.
func TestOnlyWhatFollowsTheLastToolCallIsTheReply(t *testing.T) {
	after := "Boil it for one minute. [1]"
	var first []chatMsg
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r) // use the production token estimate
			return
		}
		var req struct{ Messages []chatMsg }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Messages[len(req.Messages)-1].Role != "tool" {
			first = req.Messages
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"I'll check the library first."}}]}`+"\n\n"+
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"search_library","arguments":"{\"query\":\"how long to boil water\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", after)
	})
	ask := func(history []UIMessage) (reply string, resets int) {
		t.Helper()
		lib := &loopLibrary{}
		err := e.Chat(t.Context(), lib, ModelChoice{Model: "test"}, history, func(ev Event) {
			switch ev.Type {
			case "delta":
				reply += ev.Text
			case "reset":
				reply = ""
				resets++
			}
		})
		if err != nil || len(lib.searches) != 1 {
			t.Fatal(err, lib.searches)
		}
		return
	}
	history := []UIMessage{{Role: "user", Text: "Is the well water safe?"}, {Role: "assistant", Text: "Use two drops [1][2, 3] a liter."}, {Role: "user", Text: "How long do I boil it?"}}
	if reply, resets := ask(history); reply != after || resets != 1 {
		t.Fatalf("reply %q after %d resets", reply, resets)
	}
	if sys := first[0].Content.(string); !strings.Contains(sys, "may be in an emergency") || !strings.Contains(sys, "after your last tool call") {
		t.Error("the prompt should put the person first and say what they see:", sys)
	}
	// Numbers from an earlier answer would point at this answer's sources.
	if earlier := first[2].Content; earlier != "Use two drops a liter." {
		t.Errorf("the earlier answer went back as %q", earlier)
	}
	// A model that answered before its last tool call and added nothing after
	// it has still answered.
	after = ""
	if reply, _ := ask(history[2:]); reply != "I'll check the library first." {
		t.Fatalf("reply %q", reply)
	}
}

// The same search made twice for one answer is turned back, not run again.
func TestARepeatedSearchIsNotRunAgain(t *testing.T) {
	lib := &loopLibrary{}
	s := &session{lib: lib, byLink: map[string]int{}, files: map[int]string{}, emit: func(Event) {}}
	first := s.runTool(t.Context(), "search_library", `{"query":"How long to  boil water"}`)
	again := s.runTool(t.Context(), "search_library", `{"query":"how long to boil water"}`)
	other := s.runTool(t.Context(), "search_library", `{"query":"how much bleach"}`)
	if !strings.Contains(first, "Boil for one minute") || !strings.Contains(again, "already made this search") || !strings.Contains(other, "Boil for one minute") || len(lib.searches) != 2 {
		t.Fatal(first, again, other, lib.searches)
	}
	// Several searches at a time, round after round, stop at what one answer allows.
	last := ""
	for i := 0; i < maxToolRounds; i++ {
		last = s.runTool(t.Context(), "search_library", fmt.Sprintf(`{"query":"question %d"}`, i))
	}
	if !strings.Contains(last, "all the searches one answer allows") || len(lib.searches) != maxToolRounds {
		t.Fatal(last, lib.searches)
	}
}

// A model that reasons and then says nothing is asked again for the reply
// alone, rather than the person being told nothing was found.
func TestAModelThatOnlyReasonedIsAskedForTheReplyAlone(t *testing.T) {
	var plain []bool
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Kwargs map[string]any `json:"chat_template_kwargs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		plain = append(plain, req.Kwargs["enable_thinking"] == false)
		if len(plain) == 1 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"reasoning_content":"Let me think about this at length"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Boil it for one minute."},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	})
	reply := ""
	err := e.Chat(t.Context(), &loopLibrary{}, ModelChoice{Model: "test"}, []UIMessage{{Role: "user", Text: "How long do I boil it?"}}, func(ev Event) {
		if ev.Type == "delta" {
			reply += ev.Text
		}
	})
	if err != nil || reply != "Boil it for one minute." || len(plain) != 2 || plain[0] || !plain[1] {
		t.Fatal(err, reply, plain)
	}
}

// sheetLibrary works out a sheet: a line that says "broken" fails.
type sheetLibrary struct{ loopLibrary }

func (l *sheetLibrary) CheckSheet(_ context.Context, text string) ([]SheetLine, error) {
	if strings.Contains(text, "broken") {
		return []SheetLine{{Line: 1, Source: text, Kind: "error", Error: "Unknown name."}}, nil
	}
	return []SheetLine{{Line: 1, Source: text, Kind: "value", Result: "3 days"}}, nil
}

// A model that answers over a sheet with lines marked wrong is asked once to
// fix it first: the person sees the sheet under the reply.
func TestAReplyOverABrokenSheetIsAskedToFixItFirst(t *testing.T) {
	sheet := func(text string) string {
		args, _ := json.Marshal(map[string]string{"title": "Water", "text": text})
		call, _ := json.Marshal(string(args))
		return `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"write_calculator","arguments":` + string(call) + `}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"
	}
	say := func(text string) string {
		return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
	}
	turn, asked := 0, 0
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct{ Messages []chatMsg }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if last := req.Messages[len(req.Messages)-1]; last.Role == "user" && strings.Contains(fmt.Sprint(last.Content), "still has lines that are wrong") {
			asked++
		}
		turn++
		switch turn {
		case 1:
			fmt.Fprint(w, sheet("broken: stock / use"))
		case 2:
			fmt.Fprint(w, say("It lasts a while."))
		case 3:
			fmt.Fprint(w, sheet("Supply lasts: 6 L / (2 L/day)"))
		default:
			fmt.Fprint(w, say("It lasts 3 days."))
		}
	})
	var reply string
	var last *SheetDraft
	err := e.Chat(t.Context(), &sheetLibrary{}, ModelChoice{Model: "test"}, []UIMessage{{Role: "user", Text: "How long will 6 L last at 2 L a day?"}}, func(ev Event) {
		switch ev.Type {
		case "delta":
			reply += ev.Text
		case "reset":
			reply = ""
		case "sheet":
			last = ev.Sheet
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 || turn != 4 || reply != "It lasts 3 days." || last == nil || last.Problems != 0 {
		t.Fatalf("asked %d times in %d turns; reply %q; sheet %+v", asked, turn, reply, last)
	}
}

// An earlier sheet goes back to the model as the call that made it. Written
// into the earlier answer as text, it teaches the model to type the next one.
func TestAnEarlierSheetIsReplayedAsTheCallThatMadeIt(t *testing.T) {
	var seen []chatMsg
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct{ Messages []chatMsg }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		seen = req.Messages
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"About half a week.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	})
	history := []UIMessage{{Role: "user", Text: "How long will 6 L last?"},
		{Role: "assistant", Text: "It lasts 3 days.", Sheet: &SheetDraft{Title: "Water", Text: "Supply lasts: 6 L / (2 L/day)\n"}},
		{Role: "user", Text: "And in weeks?"}}
	if err := e.Chat(t.Context(), &sheetLibrary{}, ModelChoice{Model: "test"}, history, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 6 || len(seen[2].ToolCalls) != 1 || seen[2].ToolCalls[0].Function.Name != "write_calculator" ||
		!strings.Contains(seen[2].ToolCalls[0].Function.Arguments, "6 L / (2 L/day)") || seen[3].Role != "tool" || seen[3].ToolCallID != seen[2].ToolCalls[0].ID ||
		seen[4].Content != "It lasts 3 days." {
		t.Fatalf("%+v", seen)
	}
	// Without the calculator tool the sheet can only be text.
	text := "It lasts 3 days."
	if earlierSheet(1, history[1].Sheet, false, &text) != nil || !strings.Contains(text, "(The calculator sheet I wrote, “Water”:)\n```\nSupply lasts") {
		t.Fatal(text)
	}
}
