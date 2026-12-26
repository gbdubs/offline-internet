package llm

import (
	"context"
	"strings"
	"testing"
)

type fakeSheets struct {
	Library
	lines []SheetLine
}

func (f fakeSheets) CheckSheet(ctx context.Context, text string) ([]SheetLine, error) {
	return f.lines, nil
}

func TestWriteSheetReportsProblemsAndPlainNumbers(t *testing.T) {
	var events []Event
	s := &session{lib: fakeSheets{lines: []SheetLine{
		{Line: 1, Source: "doses = 2", Kind: "assign", Result: "2"},
		{Line: 2, Source: "bottle = 100 mL", Kind: "assign", Result: "100 mL"},
		{Line: 3, Source: "lasts = bottle / dose", Kind: "error", Error: "Unknown name “dose”."},
	}}, emit: func(e Event) { events = append(events, e) }}
	out := s.writeSheet(t.Context(), `{"title":"Medicine","text":"doses = 2\nbottle = 100 mL\nlasts = bottle / dose"}`)
	if !strings.Contains(out, "couldn't work out 1 line") || !strings.Contains(out, "line 3: lasts = bottle / dose") || !strings.Contains(out, "call write_calculator again") {
		t.Fatal(out)
	}
	if s.sheet == nil || s.sheet.Problems != 1 || !s.sheet.Checked || s.sheet.Title != "Medicine" {
		t.Fatalf("%+v", s.sheet)
	}
	if events[len(events)-1].Type != "sheet" {
		t.Fatalf("the person should see the draft: %+v", events)
	}

	s.lib = fakeSheets{lines: []SheetLine{
		{Line: 1, Source: "doses = 2", Kind: "assign", Result: "2"},
		{Line: 2, Source: "lasts = bottle / doses", Kind: "assign", Result: "50"},
	}}
	out = s.writeSheet(t.Context(), `{"title":"Medicine","text":"x"}`)
	if !strings.Contains(out, "every line") || !strings.Contains(out, "line 2 gives a plain number, 50") || strings.Contains(out, "line 1 gives") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "These inputs have no unit: doses = 2") {
		t.Fatal("the plain input should be named:", out)
	}
	if s.sheetCalls != 2 || s.sheetProblems != 0 {
		t.Fatal(s.sheetCalls, s.sheetProblems)
	}
	// A conversion done by hand on a rate shows up as time squared.
	s.lib = fakeSheets{lines: []SheetLine{
		{Line: 1, Source: "t = fuel / burner", Kind: "assign", Result: "2 h/day"},
		{Line: 2, Source: "Minutes: t * 60 min", Kind: "value", Result: "2 h²/day"},
		{Line: 3, Source: "g = 9.81 m/s^2", Kind: "assign", Result: "9.81 m/s²"},
	}}
	out = s.writeSheet(t.Context(), `{"title":"Stove","text":"x"}`)
	if !strings.Contains(out, "line 2 comes out as 2 h²/day") || strings.Contains(out, "line 3 comes") || strings.Contains(out, "missing its unit") {
		t.Fatal(out)
	}
	s.sheetCalls = 2
	// In a conversation the person asked a question, and the sheet doesn't
	// answer it for them. In the calculator the sheet is the answer.
	if !strings.Contains(out, "complete without it") || strings.Contains(out, "one to three short sentences") {
		t.Fatal("a sheet in a conversation still needs a full reply:", out)
	}
	s.fromCalc = true
	if out = s.writeSheet(t.Context(), `{"title":"Medicine","text":"x"}`); !strings.Contains(out, "one to three short sentences") || strings.Contains(out, "complete without it") {
		t.Fatal("the calculator wants a few words:", out)
	}
	s.fromCalc, s.sheetCalls = false, 2
	if out := s.writeSheet(t.Context(), `{"title":"x","text":"  "}`); !strings.Contains(out, "empty") {
		t.Fatal(out)
	}
}

func TestSheetRescuedFromAReply(t *testing.T) {
	s := &session{lib: fakeSheets{lines: []SheetLine{{Line: 2, Source: "a = 1 L", Kind: "assign", Result: "1 L"}}}, emit: func(Event) {}}
	s.sheetFromReply(t.Context(), "Here you go:\n```\n# Water plan\na = 1 L\n```\nChange a.")
	if s.sheet == nil || s.sheet.Title != "Water plan" || s.sheet.Text != "# Water plan\na = 1 L\n" {
		t.Fatalf("%+v", s.sheet)
	}
}

func TestSheetMessageCarriesTheOpenSheetOnlyWhenNewest(t *testing.T) {
	open := &SheetDraft{Title: "Water", Text: "stock = 36 L\n"}
	if got := sheetMessage("add a dog", open, true); !strings.Contains(got, "“Water”") || !strings.Contains(got, "stock = 36 L") {
		t.Fatal(got)
	}
	if got := sheetMessage("add a dog", open, false); strings.Contains(got, "stock") {
		t.Fatal("older questions shouldn't repeat their sheet:", got)
	}
	if got := sheetMessage("water for 4", &SheetDraft{}, true); !strings.Contains(got, "empty") {
		t.Fatal(got)
	}
	if !strings.Contains(calcPrompt(open), "keeping their lines") || strings.Contains(calcPrompt(&SheetDraft{}), "keeping their lines") {
		t.Fatal("revising keeps the person's lines; a new sheet has none")
	}
}

func TestUnitHint(t *testing.T) {
	for line, want := range map[string]string{
		"doses_per_day = 2 # twice a day": "doses_per_day = 2 per day",
		"daily_doses = 3":                 "daily_doses = 3 per day",
		"servings_per_person = 2":         "servings_per_person = 2 per person",
		"people = 4":                      "people = 4 per day, people = 4 people or people = 4 kg",
	} {
		if got := unitHint(line); got != want {
			t.Errorf("%s: %s", line, got)
		}
	}
}
