package rag

import (
	"strings"
	"testing"
)

func TestSplitKeepsHeadingsAndSizes(t *testing.T) {
	long := strings.Repeat("Boil the water for one minute. ", 120) // one 3,700 byte paragraph
	text := "# Water\n\nIntro paragraph about water that is long enough to keep as a passage of its own.\n\n" +
		"## Treatment\n\n### Boiling\n\n" + long + "\n\n### Bleach\n\nAdd eight drops of unscented household bleach to each gallon of clear water and wait thirty minutes.\n\n" +
		"## Storage\n\nok\n"
	ps := Split(text, DefaultSplit)
	if len(ps) < 5 {
		t.Fatalf("got %d passages, want the long paragraph cut into several", len(ps))
	}
	if ps[0].Section != "" || !strings.HasPrefix(ps[0].Text, "Intro") {
		t.Errorf("first passage = %+v, want the intro with no section", ps[0])
	}
	var bleach *Passage
	for i, p := range ps {
		if len(p.Text) > DefaultSplit.Max+DefaultSplit.Target/2 {
			t.Errorf("passage %d is %d bytes", i, len(p.Text))
		}
		if p.Section == "Treatment > Boiling" && !strings.HasSuffix(p.Text, ".") {
			t.Errorf("passage %d does not end at a sentence: %q", i, p.Text[len(p.Text)-20:])
		}
		if strings.Contains(p.Text, "eight drops") {
			bleach = &ps[i]
		}
		if p.Text == "ok" {
			t.Errorf("kept a passage shorter than Min")
		}
	}
	if bleach == nil || bleach.Section != "Treatment > Bleach" {
		t.Errorf("bleach passage = %+v, want section Treatment > Bleach", bleach)
	}
	if bleach != nil && bleach.Line != 13 {
		t.Errorf("bleach passage starts at line %d, want 13", bleach.Line)
	}
}

func TestSplitLongRunWithoutSpaces(t *testing.T) {
	ps := Split(strings.Repeat("é", 4000), DefaultSplit)
	if len(ps) < 3 {
		t.Fatalf("got %d passages", len(ps))
	}
	for _, p := range ps {
		if !strings.HasPrefix(p.Text, "é") || strings.ToValidUTF8(p.Text, "") != p.Text {
			t.Fatalf("cut inside a character")
		}
	}
}

func TestSplitPages(t *testing.T) {
	text := "\f[page 1]\nIMPALEMENT INJURIES\n14-23. Apply first aid for an impaled object as follows:\n• Tell the casualty to remain still and not to move the\nimpaled object.\n\n" +
		"\f[page 2]\n\n\f[page 3]\n# not a heading in a document, just a line that is long enough to be kept as a passage\n"
	ps := SplitPages(text, DefaultSplit)
	if len(ps) != 2 {
		t.Fatalf("got %d passages, want 2: %+v", len(ps), ps)
	}
	if ps[0].Page != 1 || ps[0].Section != "page 1" || !strings.Contains(ps[0].Text, "not to move the impaled object.") {
		t.Errorf("first = %+v, want page 1 with its broken line joined", ps[0])
	}
	if ps[1].Page != 3 {
		t.Errorf("second passage is on page %d, want 3", ps[1].Page)
	}
}
