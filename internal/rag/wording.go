package rag

// Wording is the text an embedding model expects around a question and
// around a passage. Models are trained with particular wordings and find
// noticeably less without them.
type Wording struct {
	Query string `json:"query"` // before a question
	Title string `json:"title"` // before a passage's title
	Text  string `json:"text"`  // between the title and the passage
}

// GemmaWording is EmbeddingGemma's.
var GemmaWording = Wording{Query: "task: search result | query: ", Title: "title: ", Text: " | text: "}

// Question words a question for the model.
func (w Wording) Question(q string) string { return w.Query + q }

// Doc words a passage for the model, under its article's title and headings.
func (w Wording) Doc(title, section, text string) string {
	if section != "" {
		title += " > " + section
	}
	if title == "" {
		title = "none"
	}
	if len(text) > passageBudget {
		text = text[:passageBudget]
	}
	sep := w.Text
	if sep == "" {
		sep = "\n"
	}
	return w.Title + title + sep + text
}
