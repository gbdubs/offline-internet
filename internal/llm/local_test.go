package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type toolLibrary struct {
	readerLibrary
	saves int
	fail  NeedsInput
}

func (l *toolLibrary) AboutArk([]string) *ArkHelp {
	return &ArkHelp{Pages: []HelpPage{{Title: "Using Documents"}}}
}
func (l *toolLibrary) LocalTools(q string) []LocalTool {
	if q != "Create a spreadsheet" {
		return nil
	}
	return []LocalTool{{Name: "create_spreadsheet", Creates: true, Run: func(ctx context.Context, args []byte) ([]Hit, error) {
		l.saves++
		if l.fail != "" {
			return nil, l.fail
		}
		return []Hit{{Title: "Chores.xlsx", Link: "#/documents?file=123", Source: "Ark Documents"}}, nil
	}}}
}

func TestLocalToolTurn(t *testing.T) {
	lib := &toolLibrary{}
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Stream   bool
			Messages []chatMsg
			Tools    json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if !req.Stream {
			if strings.Contains(req.Messages[len(req.Messages)-1].Content.(string), "Read the sheet") {
				t.Error("explicit follow-up went to the passage reader")
			}
			if !strings.Contains(req.Messages[0].Content.(string), "Ark saved a file") {
				t.Error("expected a follow-up routing decision")
			}
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"action\":\"tools\"}"}}]}`)
			return
		}
		last := req.Messages[len(req.Messages)-1]
		enabled := strings.Contains(string(req.Tools), "create_spreadsheet")
		if last.Content == "Create a spreadsheet" {
			if !enabled {
				t.Error("creation tool hidden by handbook or passage reader")
			}
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"create_spreadsheet","arguments":"{}"}},{"index":1,"id":"b","function":{"name":"create_spreadsheet","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}

data: [DONE]

`)
			return
		}
		if last.Role == "tool" {
			if !enabled || !strings.Contains(last.Content.(string), "Already saved [1]") || !strings.Contains(req.Messages[len(req.Messages)-2].Content.(string), "Chores.xlsx") {
				t.Errorf("bad receipts: %+v", req.Messages)
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		} else if enabled {
			t.Error("tool leaked into next turn")
		} else if len(req.Messages) < 3 || !strings.Contains(req.Messages[len(req.Messages)-2].Content.(string), `Previous saved file [1] "Chores.xlsx"`) {
			t.Error("missing previous saved file")
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	})
	e.model = readerModel
	var saved []Source
	var reply string
	history := []UIMessage{{Role: "user", Text: "Create a spreadsheet"}}
	err := e.Chat(t.Context(), lib, ModelChoice{Model: readerModel}, history, func(ev Event) {
		if ev.Type == "sources" {
			saved = ev.Sources
		} else if ev.Type == "delta" {
			reply += ev.Text
		}
	})
	if err != nil || lib.saves != 1 || len(saved) != 1 || !saved[0].Created || saved[0].Link != "#/documents?file=123" {
		t.Fatal(err, lib.saves, saved)
	}
	if !strings.Contains(reply, "Saved in Ark Documents") {
		t.Fatal(reply)
	}
	history = append(history, UIMessage{Role: "assistant", Text: reply, Saved: saved}, UIMessage{Role: "user", Text: "Who's doing laundry?"})
	if err := e.Chat(t.Context(), lib, ModelChoice{Model: readerModel}, history, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	history[2].Text = "Read the sheet to check."
	if err := e.Chat(t.Context(), lib, ModelChoice{Model: readerModel}, history, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	s := newTestSession()
	s.lib = lib
	if got := s.runTool(t.Context(), "create_spreadsheet", "{}"); !strings.Contains(got, "Unknown tool") || lib.saves != 1 {
		t.Fatal(got)
	}
	// The first call requires clarification. Skip the other queued call
	// and return the question directly, without a speculative retry.
	lib.fail = "Which destination did you mean?"
	reply = ""
	var done bool
	err = e.Chat(t.Context(), lib, ModelChoice{Model: readerModel}, history[:1], func(ev Event) {
		if ev.Type == "delta" {
			reply += ev.Text
		}
		if ev.Type == "done" {
			done = true
		}
	})
	if err != nil || !done || strings.TrimSpace(reply) != string(lib.fail) || lib.saves != 2 {
		t.Fatal(err, done, reply, lib.saves)
	}
}

func TestNewSubjectAfterSave(t *testing.T) {
	lib := &readerLibrary{hits: []Hit{{Title: "Guide", Link: "/files/guide", Passage: "Keep it outside."}}}
	e := readerEngine(t, `{"action":"search","query":"generator safety"}`, `{"blocks":[0]}`, func(last string, tools bool) {
		if tools || !strings.Contains(last, "Keep it outside.") {
			t.Errorf("expected reader evidence: %q", last)
		}
	})
	history := []UIMessage{
		{Role: "user", Text: "Make a spreadsheet"},
		{Role: "assistant", Text: "Saved", Saved: []Source{{Title: "Chores.xlsx", Link: "#/documents?file=123", Created: true}}},
		{Role: "user", Text: "Is it safe to use a generator inside?"},
	}
	done, _ := readTurn(t, e, lib, history)
	if len(done.Sources) != 1 || done.Sources[0].Link != "/files/guide" || done.Sources[0].N != 1 {
		t.Fatal(done.Sources)
	}
}
