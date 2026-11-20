package llm

import "testing"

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
