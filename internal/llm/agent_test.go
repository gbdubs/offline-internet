package llm

import (
	"context"
	"fmt"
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
