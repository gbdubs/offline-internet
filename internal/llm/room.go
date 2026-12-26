package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The model holds a fixed number of tokens, its context: the request and the
// answer it writes. A long conversation, long files or a lot of reading can
// need more. Before each request Ark measures it and, if it doesn't fit, makes
// room in this order:
//
//  1. It sets aside the oldest earlier messages, keeping a list of what the
//     user asked in them. Files attached to them can still be searched.
//  2. It sets aside what the assistant read earlier in this answer, which it
//     can read again.
//  3. It shows less of the files attached to the newest message, keeping the
//     passages that best match the question.
//
// What is left out is reported under the answer. If the newest message can't
// fit even then, the user is asked to shorten it.

// imageTokens is what one photo costs. Ark sends photos at 1024 pixels at most,
// which measured 1,026 tokens with Qwen 3.5.
const imageTokens = 1100

// replyRoom is the room kept for the model's reasoning and answer.
func replyRoom(nctx int) int { return min(max(nctx/4, 1024), 8192) }

// thinkingRoom is how much of that room a model may spend reasoning before it
// must start to answer. Without a limit a model can reason until its memory is
// full, minutes later, and never answer at all.
func thinkingRoom(nctx int) int { return replyRoom(nctx) / 2 }

// thinkingOver closes the reasoning of a model that reached that limit, in
// its own voice, so that it goes on to answer instead of stopping.
const thinkingOver = "\n\nI have thought about this long enough. I will give my answer now, from what I have.\n"

const setAsideRead = "[Set aside to make room. Read it again if you need it.]"

// maxEarlierQuestions is how many set-aside questions the model is reminded of.
const maxEarlierQuestions = 8

var errTooLong = errors.New("Your message is too long for this model's memory. Shorten it, attach long text as a file instead, or attach fewer files or photos.")

// ctxFullError is the model refusing a request that doesn't fit.
type ctxFullError struct{ need, have int }

func (e ctxFullError) Error() string {
	return fmt.Sprintf("the request needs %d tokens but the model holds %d", e.need, e.have)
}

// room fits a conversation into the model's context.
type room struct {
	count  func(ctx context.Context, msgs []chatMsg, tools []map[string]any) int
	limit  int    // tokens the request may use
	system string // the system prompt before any note about set-aside messages
	newest int    // index of the newest user message in msgs
	emit   func(Event)

	setAside int      // earlier messages left out
	earlier  []string // what the user asked in them
	reads    int      // things read earlier in this answer that were set aside
	hasFiles bool     // some files can be searched though their messages were set aside

	fileBudget int                  // bytes of the newest message's files that are shown
	showFiles  func(budget int) any // the newest message's content with that much of its files
}

func (r *room) fit(ctx context.Context, msgs []chatMsg, tools []map[string]any) ([]chatMsg, error) {
	for r.count(ctx, msgs, tools) > r.limit {
		switch {
		case r.newest > 1: // the oldest earlier message, and the replies to it
			end := 2
			for end < r.newest && msgs[end].Role != "user" {
				end++
			}
			for _, m := range msgs[1:end] {
				if q, ok := m.Content.(string); ok && m.Role == "user" {
					q, files, _ := strings.Cut(q, "\n\n[Attached file")
					r.earlier = append(r.earlier, truncate(strings.Join(strings.Fields(q), " "), 200))
					r.hasFiles = r.hasFiles || files != ""
				}
			}
			for _, m := range msgs[1:end] {
				if m.Role != "tool" && len(m.ToolCalls) == 0 { // a sheet's call and result belong to its answer
					r.setAside++
				}
			}
			msgs = append(msgs[:1], msgs[end:]...)
			r.newest -= end - 1
			msgs[0].Content = r.system + r.earlierNote()
		case r.setAsideRead(msgs):
			r.emit(Event{Type: "status", Text: "Setting aside earlier reading to make room"})
		case r.showFiles != nil && r.fileBudget > 0:
			r.fileBudget /= 2
			if r.fileBudget < passageLen {
				r.fileBudget = 0
			}
			msgs[r.newest].Content = r.showFiles(r.fileBudget)
		default:
			return msgs, errTooLong
		}
	}
	return msgs, nil
}

// setAsideRead replaces the oldest search or reading of this answer that is
// still there.
func (r *room) setAsideRead(msgs []chatMsg) bool {
	for i := r.newest + 1; i < len(msgs); i++ {
		if c, ok := msgs[i].Content.(string); ok && msgs[i].Role == "tool" && len(c) > len(setAsideRead) {
			msgs[i].Content = setAsideRead
			r.reads++
			return true
		}
	}
	return false
}

func (r *room) earlierNote() string {
	qs := r.earlier[max(0, len(r.earlier)-maxEarlierQuestions):]
	note := "\n\nThe start of this conversation was set aside to make room. In it, the user asked: “" + strings.Join(qs, "”; “") + "”."
	if r.hasFiles {
		note += " Files attached then can still be found with search_library and read with read_article."
	}
	return note
}

// notices tell the user what the model didn't see.
func (r *room) notices(partial []string) []string {
	var out []string
	if r.setAside > 0 {
		n := fmt.Sprintf("the first %d messages", r.setAside)
		if r.setAside == 1 {
			n = "the first message"
		}
		s := "This conversation is too long for the model's memory, so it didn't see " + n + "; it was only reminded of the questions in them."
		if r.hasFiles {
			s += " Files attached there could still be searched."
		}
		out = append(out, s+" For a fresh start, begin a new conversation.")
	}
	if r.reads > 0 {
		out = append(out, "The assistant ran out of room while reading, so some of what it read earlier had to be set aside.")
	}
	for _, name := range partial {
		out = append(out, "“"+name+"” is too long to read whole, so the assistant read its beginning and the parts that best match your question. Ask about a specific part for more.")
	}
	return out
}

// promptTokens counts a request exactly, as the model will see it. Photos
// are counted separately, since the count can't include them.
func (e *Engine) promptTokens(ctx context.Context, base string, msgs []chatMsg, tools []map[string]any) int {
	images := 0
	plain := make([]chatMsg, len(msgs))
	for i, m := range msgs {
		if parts, ok := m.Content.([]map[string]any); ok {
			var text strings.Builder
			for _, p := range parts {
				if t, ok := p["text"].(string); ok {
					text.WriteString(t)
				} else {
					images++
				}
			}
			m.Content = text.String()
		}
		plain[i] = m
	}
	n, err := tokens(ctx, base, plain, tools)
	if err != nil { // an estimate: English has about four bytes a token, other text fewer
		b, _ := json.Marshal(map[string]any{"messages": plain, "tools": tools})
		n = len(b) / 3
	}
	return n + images*imageTokens
}

func tokens(ctx context.Context, base string, msgs []chatMsg, tools []map[string]any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	body := map[string]any{"messages": msgs}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	var t struct {
		Prompt string `json:"prompt"`
	}
	if err := postJSON(ctx, base+"/apply-template", body, &t); err != nil {
		return 0, err
	}
	var tok struct {
		Tokens []json.RawMessage `json:"tokens"`
	}
	if err := postJSON(ctx, base+"/tokenize", map[string]any{"content": t.Prompt, "parse_special": true}, &tok); err != nil {
		return 0, err
	}
	return len(tok.Tokens), nil
}

func postJSON(ctx context.Context, url string, body, out any) error {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
