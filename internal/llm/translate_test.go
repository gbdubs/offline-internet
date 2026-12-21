package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestTranslationFigures(t *testing.T) {
	if !sameFigures("From 2 to 5", "5 et 2") || sameFigures("12 km", "2 km") || sameFigures("5 and 5", "5") {
		t.Error("check that the same numbers appear equally often, in any order")
	}
	if !sameFigures("1.5 litres and 2.3 litres", "2.3 L et 1.5 L.") {
		t.Error("whole quantities may move within the sentence")
	}
	for _, pair := range [][2]string{{"1.5", "5.1"}, {"1.5", "1 and 5"}, {"1,5", "5,1"}, {"١٫٥", "٥٫١"}} {
		if sameFigures(pair[0], pair[1]) {
			t.Errorf("missed changed quantity %q to %q", pair[0], pair[1])
		}
	}
}

func TestTranslationModel(t *testing.T) {
	st := Status{Models: []Model{{ID: "large", Fits: true, Weights: "l"}, {ID: "llm-small", Fits: true, Weights: "s"}}}
	if translationModel(st, "") != "llm-small" {
		t.Fatal("expected Small on cold start")
	}
	st.Running, st.Model = true, "large"
	if translationModel(st, "") != "large" {
		t.Fatal("should reuse running model")
	}
	if translationModel(st, "llm-small") != "llm-small" {
		t.Fatal("ignored the smaller model selected in the warning")
	}
	st.Models[0].Fits = false
	if translationModel(st, "large") != "" {
		t.Fatal("should reject oversized selection")
	}
	if translationModel(st, "") != "llm-small" {
		t.Fatal("should skip oversized model")
	}
	st.Models[1].Weights = ""
	if translationModel(st, "") != "" {
		t.Fatal("should reject missing weights")
	}
}

func TestTranslationPrefix(t *testing.T) {
	for _, s := range []string{"paragraph\nnext line", "sentence. next word", "first word", "日本語の文章です。次の文章です。", strings.Repeat("☀", 20)} {
		for n := 4; n <= len(s); n++ {
			part := translationPrefix(s, n)
			if part == "" || len(part) > n || !utf8.ValidString(part) || !strings.HasPrefix(s, part) {
				t.Fatalf("%q at %d: %q", s, n, part)
			}
		}
	}
	if p := translationPrefix("paragraph\nnext. word", 16); p != "paragraph\n" {
		t.Fatal(p)
	}
}

func TestTranslationKeepsDecimalsTogether(t *testing.T) {
	if got := translationPrefix("Pour 1.5 litres into the pan", 10); got != "Pour 1.5 " {
		t.Errorf("decimal point treated as a sentence ending: %q", got)
	}
	for _, amount := range []string{"1.5", "12,75", "١٫٥", "1,234.56"} {
		for _, before := range []string{"Pour ", "加入"} {
			text := before + amount + " litres"
			for n := len(before) + 1; n < len(before)+len(amount); n++ {
				if got := translationPrefix(text, n); got != before {
					t.Errorf("split %q at byte %d: %q", text, n, got)
				}
			}
		}
	}
}

func translationEngine(t *testing.T, handler http.HandlerFunc) *Engine {
	t.Helper()
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Put(&library.Installed{ID: "test", Item: &catalog.Item{Kind: catalog.KindModel, Model: &catalog.ModelInfo{}}, Files: []library.File{{Path: "weights"}}}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Engine{Lib: lib, inUse: make(chan struct{}, 1), cmd: &exec.Cmd{}, model: "test", port: srv.Listener.Addr().(*net.TCPAddr).Port}
}

func TestTranslationRetriesOnlyCutOffText(t *testing.T) {
	first, second := strings.Repeat("a", 48), strings.Repeat("b", 48)
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages    []chatMsg
			Tools       []any
			Temperature float64
			Options     map[string]any `json:"chat_template_kwargs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 1 || req.Messages[0].Role != "user" || req.Tools != nil || req.Temperature != 0 || req.Options["enable_thinking"] != false {
			t.Errorf("unexpected request %+v", req)
			return
		}
		prompt := req.Messages[0].Content.(string)
		if !strings.Contains(prompt, "English text into Spanish") {
			t.Error(prompt)
		}
		finish, reply := "stop", "uno"
		switch {
		case strings.Contains(prompt, first+"\n"+second):
			finish, reply = "length", "partial"
		case strings.Contains(prompt, second):
			reply = "dos"
		case !strings.Contains(prompt, first):
			t.Error(prompt)
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"hidden\",\"content\":%q},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", reply, finish)
	})
	var events []string
	err := e.Translate(t.Context(), first+"\n"+second, "English", "Spanish", ModelChoice{}, func(ev Event) {
		if ev.Type != "status" {
			events = append(events, ev.Type+ev.Text)
		}
	})
	if err != nil || strings.Join(events, ",") != "deltapartial,reset,deltauno,part,deltados,part,done" {
		t.Fatalf("%v: %v", events, err)
	}
}

func TestTranslationRejectsIncompleteStream(t *testing.T) {
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`)
	})
	if err := e.Translate(t.Context(), "a phrase", "", "French", ModelChoice{}, func(ev Event) {
		if ev.Type == "done" {
			t.Error("unexpected success")
		}
	}); err == nil {
		t.Fatal("accepted broken stream")
	}
}

func TestTranslationSharesModelWithChat(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := translationEngine(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"hola"},"finish_reason":"stop"}]}`)
	})
	waiting := false
	err := e.Translate(ctx, "a phrase", "", "Spanish", ModelChoice{}, func(ev Event) {
		if ev.Type != "delta" {
			return
		}
		// An Ask request for a different model must wait, and be cancellable.
		err := e.Chat(ctx, nil, ModelChoice{Model: "other"}, []UIMessage{{Role: "user", Text: "hello"}}, func(ev Event) {
			if strings.Contains(ev.Text, "Waiting") {
				waiting = true
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("waiting chat: %v", err)
		}
	})
	if !waiting || len(e.inUse) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting=%v err=%v", waiting, err)
	}
}

func TestInvalidTranslation(t *testing.T) {
	for _, args := range [][3]string{{"", "", "French"}, {"text", "German", "German"}, {"text", "invalid", "French"}, {"text", "", ""}, {strings.Repeat("a", 129<<10), "", "Spanish"}} {
		if err := new(Engine).Translate(t.Context(), args[0], args[1], args[2], ModelChoice{}, func(Event) {}); err == nil {
			t.Fatal("accepted invalid translation")
		}
	}
}
