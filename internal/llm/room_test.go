package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// byteRoom counts a byte as a token and photos as imageTokens.
func byteRoom(limit int) *room {
	return &room{limit: limit, system: "sys", emit: func(Event) {}, count: func(_ context.Context, msgs []chatMsg, _ []map[string]any) int {
		n := 0
		for _, m := range msgs {
			switch c := m.Content.(type) {
			case string:
				n += len(c)
			case []map[string]any:
				n += len(c[0]["text"].(string)) + (len(c)-1)*imageTokens
			}
		}
		return n
	}}
}

func TestRoomSetsAsideTheOldestMessagesFirst(t *testing.T) {
	long := strings.Repeat("x", 400)
	msgs := []chatMsg{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "Where is the key?\n\n[Attached file [1] “cabin.docx”]\n" + long},
		{Role: "assistant", Content: long},
		{Role: "user", Content: "And the fuel?"},
		{Role: "assistant", Content: long},
		{Role: "user", Content: "When is the radio check-in?"},
	}
	r := byteRoom(300)
	r.newest = 5
	out, err := r.fit(context.Background(), msgs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[1].Content != "When is the radio check-in?" || r.newest != 1 || r.setAside != 4 {
		t.Fatalf("%d messages, newest %d, set aside %d", len(out), r.newest, r.setAside)
	}
	sys := out[0].Content.(string)
	if !strings.HasPrefix(sys, "sys\n\nThe start of this conversation was set aside") || !strings.Contains(sys, "“Where is the key?”; “And the fuel?”") || !strings.Contains(sys, "Files attached then can still be found") {
		t.Errorf("system: %q", sys)
	}
	if n := r.notices(nil); len(n) != 1 || !strings.Contains(n[0], "didn't see the first 4 messages") || !strings.Contains(n[0], "could still be searched") {
		t.Errorf("notices: %q", n)
	}
}

func TestRoomSetsAsideReadingThenFiles(t *testing.T) {
	article := strings.Repeat("a", 3000)
	msgs := []chatMsg{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "q"},
		{Role: "assistant", Content: "", ToolCalls: []toolCall{{ID: "1"}, {ID: "2"}}},
		{Role: "tool", ToolCallID: "1", Content: article},
		{Role: "tool", ToolCallID: "2", Content: article},
	}
	r := byteRoom(4000)
	r.newest = 1
	out, err := r.fit(context.Background(), msgs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out[3].Content != setAsideRead || out[4].Content != article || r.reads != 1 {
		t.Errorf("reading: %v %d", out[3].Content, r.reads)
	}

	// The newest message's files shrink once nothing else is left.
	r = byteRoom(5000)
	r.newest, r.fileBudget = 1, inlineFiles
	var budgets []int
	r.showFiles = func(b int) any {
		budgets = append(budgets, b)
		return []map[string]any{{"text": "q" + strings.Repeat("f", b)}, {"type": "image_url"}}
	}
	msgs = []chatMsg{{Role: "system", Content: "sys"}, {Role: "user", Content: r.showFiles(inlineFiles)}}
	if _, err := r.fit(context.Background(), msgs, nil); err != nil {
		t.Fatal(err)
	}
	if want := []int{inlineFiles, inlineFiles / 2, inlineFiles / 4}; fmt.Sprint(budgets) != fmt.Sprint(want) {
		t.Errorf("budgets %v, want %v", budgets, want)
	}
	if n := r.notices([]string{"log.md"}); len(n) != 1 || !strings.HasPrefix(n[0], "“log.md” is too long to read whole") {
		t.Errorf("notices: %q", n)
	}

	// When even the question doesn't fit, the user is told.
	r = byteRoom(10)
	r.newest = 1
	if _, err := r.fit(context.Background(), []chatMsg{{Role: "system", Content: "sys"}, {Role: "user", Content: strings.Repeat("q", 50)}}, nil); err != errTooLong {
		t.Errorf("got %v", err)
	}
}

// A model must be able to answer after it has reasoned for as long as it may.
func TestThinkingLeavesRoomToAnswer(t *testing.T) {
	for nctx, want := range map[int][2]int{4096: {1024, 512}, 8192: {2048, 1024}, 16384: {4096, 2048}, 32768: {8192, 4096}, 131072: {8192, 4096}} {
		if got := [2]int{replyRoom(nctx), thinkingRoom(nctx)}; got != want {
			t.Errorf("context %d: reply and thinking room %v, want %v", nctx, got, want)
		}
	}
}

func TestModelReportsRunningOutOfRoom(t *testing.T) {
	full := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apply-template":
			io.WriteString(w, `{"prompt":"<|im_start|>user\nhi"}`)
		case "/tokenize":
			io.WriteString(w, `{"tokens":[1,2,3,4]}`)
		case "/v1/chat/completions":
			if full {
				w.WriteHeader(400)
				io.WriteString(w, `{"error":{"code":400,"message":"request (3010 tokens) exceeds the available context size (2048 tokens), try increasing it","type":"exceed_context_size_error","n_prompt_tokens":3010,"n_ctx":2048}}`)
				return
			}
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Boil it for\"}}]}\n\n")
			io.WriteString(w, "data: {\"choices\":[{\"finish_reason\":\"length\",\"delta\":{}}]}\n\ndata: [DONE]\n\n")
		}
	}))
	defer srv.Close()
	e := &Engine{}
	msgs := []chatMsg{{Role: "user", Content: []map[string]any{{"type": "text", "text": "hi"}, {"type": "image_url"}}}}
	if n := e.promptTokens(context.Background(), srv.URL, msgs, nil); n != 4+imageTokens {
		t.Errorf("tokens: %d", n)
	}
	text, _, cut, err := e.complete(context.Background(), srv.URL, msgs, nil, false, func(Event) {})
	if err != nil || text != "Boil it for" || !cut {
		t.Errorf("cut off: %q %v %v", text, cut, err)
	}
	full = true
	_, _, _, err = e.complete(context.Background(), srv.URL, msgs, nil, false, func(Event) {})
	if err != (ctxFullError{3010, 2048}) {
		t.Errorf("full: %v", err)
	}
}

// Direct turns must use a reasoning level the current chat template accepts.
func TestDirectTurnTurnsReasoningDown(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, "data: {\"choices\":[{\"finish_reason\":\"stop\",\"delta\":{\"content\":\"Yes.\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	e := &Engine{model: "llm-inkling-mini"}
	msgs := []chatMsg{{Role: "user", Content: "hi"}}
	if _, _, _, err := e.complete(context.Background(), srv.URL, msgs, nil, true, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	kw, _ := got["chat_template_kwargs"].(map[string]any)
	if kw["enable_thinking"] != false || kw["reasoning_effort"] != "none" {
		t.Errorf("direct turn kwargs: %v", kw)
	}
	e.model = "llm-qwen4-35b"
	got = nil
	if _, _, _, err := e.complete(context.Background(), srv.URL, msgs, nil, true, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	kw, _ = got["chat_template_kwargs"].(map[string]any)
	if kw["enable_thinking"] != false || kw["reasoning_effort"] != "off" {
		t.Errorf("Qwen 4 direct turn kwargs: %v", kw)
	}
	got = nil
	if _, _, _, err := e.complete(context.Background(), srv.URL, msgs, nil, false, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["chat_template_kwargs"]; ok {
		t.Errorf("a full turn should leave reasoning to the model: %v", got["chat_template_kwargs"])
	}
}
