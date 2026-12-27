package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// SheetDraft is a calculator sheet: one the assistant wrote, or the one the
// person had open when they asked.
type SheetDraft struct {
	Title    string `json:"title"`
	Text     string `json:"text"`
	Problems int    `json:"problems,omitempty"` // lines Ark couldn't work out
	Checked  bool   `json:"checked,omitempty"`  // Ark worked it out before showing it
}

// SheetLine is how Ark worked out one line of a sheet.
type SheetLine struct {
	Line   int    `json:"line"` // from 1
	Source string `json:"source"`
	Kind   string `json:"kind"` // value, assign, unit, comment, blank or error
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	// Note is the engine's doubt about a line that worked out, such as a
	// conversion done by hand and then again by "to".
	Note string `json:"note,omitempty"`
}

// SheetChecker works out a sheet with the calculator's own engine, so the
// assistant can see its mistakes and fix them before anyone else does.
type SheetChecker interface {
	CheckSheet(ctx context.Context, text string) ([]SheetLine, error)
}

const (
	maxSheetFixes = 3      // extra turns allowed for fixing a sheet
	maxSheetText  = 20_000 // characters in a drafted sheet
)

// sheetGuide teaches the calculator's language. It is short because it is
// sent with every question, and plain because small models follow it closely.
const sheetGuide = `Ark's calculator works out a sheet of plain-text lines, one calculation per line, top to bottom.
- Numbers carry units: 36 L, 2 L/person/day, 5 ft 6 in, 12 V, 100 Ah, 60 W, 4 h/day, 38.5 °C, 30 US gal, 2 lb.
- Name a value with name = value (letters, digits and _ only), then use the name on later lines. Define every name before it is used.
- A short label before a colon names a result: Supply lasts: stock / use
- Convert with "to": stock / use to days. Several targets: distance to km, mi
- Ark knows every unit conversion. Write amounts in the units you were given (0.5 US gal/dog/day) and end a line with "to weeks" for the unit you want. Never convert by hand or divide by 7, 24, 60 or 3.785.
- Give every input its unit, counts and rates too: 5 people, 2 per day (twice a day), 2000 kcal/person/day, 400 mg/(5 mL). Never leave an input as a bare number. Then results come out in days, kg or L by themselves, and Ark catches mistakes. A result that should be days or an amount but comes out as a plain number means a unit is missing.
- Time per day is a rate: 3000 BTU/day over a 9000 BTU/h burner gives h/day, and 90 min / 3 days gives min/day. End the line with "to min" to see minutes a day. An amount used every day needs /day as well (750 BTU/day), or it won't add to other daily amounts.
- Counted things become units by themselves: 3 people, 60 tablets, 2 servings/person/day. They cancel (people * L/person/day gives L/day) but never convert to anything else. Use one word for each thing.
- A unit of your own with a size: unit cup_rice = 185 g
- Percent: 85%, usable * 85%, price + 15%, 25% of total
- Dates: today + 30 days, 2027-03-01 - today. A date plus a result needs the result in time units: Runs out: today + stock / use, with use in L/day.
- Lists: [128, 132, 125] mmHg, with sum, mean, median, min, max
- Functions: sqrt, round, ceil, floor, min, max, abs. Operators: + - * / ^ and parentheses.
- A line starting with # is a heading or note. Use notes to explain inputs and to name sources.
- Write each input once, as a named line near the top with a # note above it, and use its name after that. Don't repeat an input's number later.
- Never put two calculations on one line. No commas inside numbers (1500, not 1,500). No currency symbols: 4.50 USD.
Example:
# Water for the household
# Who and what you have
people = 4 people
stock = 30 US gal
# About 1 US gal per person per day for drinking and cooking (source)
drink = 1 US gal/person/day

use = people * drink
Supply lasts: stock / use to days`

func sheetTool() map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{
		"name":        "write_calculator",
		"description": "Create or replace a calculator sheet the user can open and change. Ark works out every line and tells you each result or error. If any line has an error, fix it and call write_calculator again with the whole sheet.\n\n" + sheetGuide,
		"parameters": map[string]any{"type": "object", "required": []string{"title", "text"}, "properties": map[string]any{
			"title": map[string]any{"type": "string", "description": "A short name for the sheet, like Water plan"},
			"text":  map[string]any{"type": "string", "description": "The whole sheet, one line per calculation, separated by newlines"},
		}},
	}}
}

const sheetPrompt = `- When the user wants to plan or work out quantities over several steps (supplies, rations, power, budgets, doses over time, conversions with several inputs), or asks for a calculator or sheet, draft one with write_calculator so they can change the numbers later. For a single quick conversion or fact, just answer. Build the sheet from the numbers the person gave and facts you can stand behind; when a number that decides the answer is missing, ask for it instead of assuming one. Call write_calculator before you write your answer, not after it, and call it again with the whole sheet to change one you wrote earlier. Never write a sheet out in your reply: only write_calculator shows the person one.
`

// calcPrompt is added when the question comes from the calculator itself.
func calcPrompt(open *SheetDraft) string {
	var sb strings.Builder
	sb.WriteString(`
The user is in Ark's calculator and wants you to write or change a calculator sheet.
- Do it by calling write_calculator with the complete sheet. Never write the sheet in your reply.
- Put the values a person would change at the top, each on its own named line, with a # note saying what it is.
- If you need a fact, such as how much water a person needs a day, search the library first and name the source in a # note. Never search for unit conversions: Ark knows them.
- When the sheet works, reply in one to three short sentences: the main answer with its number, then which values to change. Don't repeat the sheet.
- The user calls a sheet a calculation, so say calculation, not sheet, when you talk to them.
`)
	if open != nil && strings.TrimSpace(open.Text) != "" {
		sb.WriteString(`- The user has a sheet open. Change it as they ask, keeping their lines, names and notes otherwise.
`)
	}
	return sb.String()
}

// sheetMessage is what the model reads of a question sent from the calculator.
func sheetMessage(text string, open *SheetDraft, newest bool) string {
	if open == nil {
		return text
	}
	if !newest {
		return text + "\n\n(Sent from the calculator.)"
	}
	if strings.TrimSpace(open.Text) == "" {
		return text + "\n\n(The calculator sheet is empty: write a new one.)"
	}
	title := open.Title
	if title == "" {
		title = "Untitled sheet"
	}
	return fmt.Sprintf("%s\n\nThe calculator sheet I have open, “%s”:\n```\n%s\n```", text, title, strings.TrimRight(open.Text, "\n"))
}

// earlierSheet replays a sheet written with an earlier answer the way it was
// made, as a call to write_calculator. Shown as text in the answer, the model
// takes it for something it typed and types the next one too. Without the
// tool it can only be text.
func earlierSheet(i int, sheet *SheetDraft, canSheet bool, answer *string) []chatMsg {
	if sheet == nil {
		return nil
	}
	if !canSheet {
		*answer += "\n\n(The calculator sheet I wrote, “" + sheet.Title + "”:)\n```\n" + strings.TrimRight(sheet.Text, "\n") + "\n```"
		return nil
	}
	args, _ := json.Marshal(map[string]string{"title": sheet.Title, "text": strings.TrimRight(sheet.Text, "\n")})
	call := toolCall{ID: fmt.Sprintf("sheet%d", i), Type: "function"}
	call.Function.Name, call.Function.Arguments = "write_calculator", string(args)
	return []chatMsg{{Role: "assistant", Content: "", ToolCalls: []toolCall{call}},
		{Role: "tool", ToolCallID: call.ID, Content: "The user was shown this sheet under the answer that follows."}}
}

// writeSheet checks a drafted sheet, shows it to the person, and tells the
// model what Ark made of it.
func (s *session) writeSheet(ctx context.Context, args string) string {
	var a struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "Invalid arguments: " + err.Error() + ". Send the title and the whole sheet as text."
	}
	a.Text = strings.TrimSpace(strings.ReplaceAll(a.Text, "\r\n", "\n"))
	if a.Text == "" {
		return "The sheet is empty. Send the whole sheet as text, one calculation per line."
	}
	if len(a.Text) > maxSheetText {
		return "The sheet is too long. Keep it under 300 lines."
	}
	if a.Title = strings.TrimSpace(a.Title); a.Title == "" {
		a.Title = "Calculator"
	}
	s.sheetCalls++
	verb := "Checking the calculator"
	if s.sheetCalls > 1 {
		verb = "Checking the corrected calculator"
	}
	s.emit(Event{Type: "tool", Text: verb})
	report, problems, checked := s.checkSheet(ctx, a.Text)
	s.sheet = &SheetDraft{Title: a.Title, Text: a.Text + "\n", Problems: problems, Checked: checked}
	s.sheetProblems = problems
	s.emit(Event{Type: "sheet", Sheet: s.sheet})
	return report
}

// sheetStands reports whether a model that has just answered is only sending
// again the sheet the person already has, with nothing wrong in it. The answer
// then stands. Asked to write it a second time, a small model has been seen to
// insist that it already answered until it ran out of room.
func (s *session) sheetStands(reply string, calls []toolCall) bool {
	if strings.TrimSpace(reply) == "" || len(calls) == 0 || s.sheet == nil || s.sheetProblems+s.sheetDoubts > 0 {
		return false
	}
	for _, c := range calls {
		var a struct {
			Text string `json:"text"`
		}
		if c.Function.Name != "write_calculator" || json.Unmarshal([]byte(c.Function.Arguments), &a) != nil ||
			strings.TrimSpace(strings.ReplaceAll(a.Text, "\r\n", "\n"))+"\n" != s.sheet.Text {
			return false
		}
	}
	return true
}

func (s *session) checkSheet(ctx context.Context, text string) (string, int, bool) {
	checker, ok := s.lib.(SheetChecker)
	if !ok {
		return "The sheet is shown to the user. Ark couldn't check it here. " + s.afterSheet(), 0, false
	}
	lines, err := checker.CheckSheet(ctx, text)
	if err != nil {
		return "The sheet is shown to the user, but Ark couldn't check it (" + err.Error() + "). " + s.afterSheet(), 0, false
	}
	var bad, good, odd strings.Builder
	var bare []string  // inputs given as plain numbers
	var notes []string // the engine's doubts, each said once for all its lines
	noted := map[string][]string{}
	problems, values := 0, 0
	s.sheetDoubts = 0
	for _, l := range lines {
		src := strings.TrimSpace(l.Source)
		switch l.Kind {
		case "error":
			problems++
			fmt.Fprintf(&bad, "line %d: %s\n  error: %s\n", l.Line, src, l.Error)
		case "value", "assign", "unit":
			values++
			fmt.Fprintf(&good, "line %d: %s  =  %s\n", l.Line, src, l.Result)
			if l.Note != "" {
				s.sheetDoubts++
				if _, ok := noted[l.Note]; !ok {
					notes = append(notes, l.Note)
				}
				noted[l.Note] = append(noted[l.Note], fmt.Sprintf("line %d (%s)", l.Line, l.Result))
			}
			if before, _, _ := strings.Cut(l.Result, "/"); timeSquared.MatchString(before) {
				s.sheetDoubts++
				fmt.Fprintf(&odd, "line %d comes out as %s, time multiplied by time, which is no real amount: a conversion was done by hand. Leave out the × 60 or ÷ 24 and end the line with “to min” or the unit you want.\n", l.Line, l.Result)
			}
			if plainNumber.MatchString(l.Result) {
				if worksOut.MatchString(src) {
					fmt.Fprintf(&odd, "line %d gives a plain number, %s, with no unit.\n", l.Line, l.Result)
				} else if l.Kind == "assign" {
					bare = append(bare, src)
				}
			}
		}
	}
	for _, n := range notes {
		if at := noted[n]; len(at) == 1 {
			fmt.Fprintf(&odd, "%s comes out wrong. %s\n", at[0], n)
		} else {
			fmt.Fprintf(&odd, "%s come out wrong, each for the same reason. %s\n", strings.Join(at, ", "), n)
		}
	}
	if problems == 0 && values == 0 {
		return "The sheet has no calculations, only notes. Call write_calculator again with lines that work something out.", 1, true
	}
	check := ""
	if odd.Len() > 0 {
		check = "\nCheck these: " + strings.TrimSpace(odd.String())
		if strings.Contains(check, "plain number") {
			check += " If a result should be days, kg, L or another unit, an input is missing its unit."
		}
		check += "\n"
		if len(bare) > 0 {
			check += "These inputs have no unit: " + strings.Join(bare, "; ") + ". Give each its unit, such as " + unitHint(bare[0]) + ", and call write_calculator again.\n"
		}
	}
	if problems > 0 {
		return fmt.Sprintf("Ark couldn't work out %d line(s). The user sees them marked as errors:\n%s\nFix those lines and call write_calculator again with the whole sheet. Write nothing before that call: the person reads only what you write once the sheet works. Lines that worked:\n%s%s", problems, bad.String(), good.String(), check), problems, true
	}
	if s.sheetDoubts > 0 {
		return "Ark worked out every line, but some results are wrong. The user sees this sheet:\n" + good.String() + check +
			"\nFix those lines and call write_calculator again with the whole sheet. Write nothing before that call: the person reads only what you write once the sheet is right.", 0, true
	}
	drafts := ""
	if s.sheetCalls > 1 {
		drafts = "The person never saw your earlier drafts of it, so say nothing about correcting the sheet. "
	}
	if s.spoke {
		drafts += "They did not see what you wrote before this call either: your reply starts now, and has to be whole. "
	}
	return "Ark worked out every line. The user now sees this sheet:\n" + good.String() + check +
		"\nCheck that the results make sense. If one is wrong, fix the sheet with write_calculator before you reply. Take the numbers in your reply from these results, not from arithmetic of your own. " + drafts + s.afterSheet(), 0, true
}

// afterSheet tells the model what to write once its sheet is shown. In the
// calculator the sheet is the answer and a few words go with it. In a
// conversation the person asked a question: the sheet sits under the reply,
// and the reply still has to answer them.
func (s *session) afterSheet() string {
	if s.fromCalc {
		return "Reply in one to three short sentences: start with the main answer and its number (like “The water lasts about 2.8 days”), then say which values to change. Don't repeat the sheet."
	}
	return "Now write your reply. The sheet appears under it, so don't copy it out line by line, but the reply must be complete without it: start with the main answer and its number (like “The water lasts about 2.8 days”), then what the person should do and what they should check, with the reasons that matter, and last which values in the sheet they can change."
}

var (
	plainNumber = regexp.MustCompile(`^-?[\d.,]+(e-?\d+)?$`)
	timeSquared = regexp.MustCompile(`(?:^|[ ·])(?:s|min|h|days?|weeks?|months?|years?)[²³]`)
	worksOut    = regexp.MustCompile(`[=:].*[\p{L}_].*[*/]|[=:].*[*/].*[\p{L}_]`) // a formula using names, not just an input
)

// unitHint suggests how to write an input that was given as a plain number.
func unitHint(line string) string {
	name, num, _ := strings.Cut(line, "=")
	name, num = strings.TrimSpace(name), strings.TrimSpace(num)
	if i := strings.IndexAny(num, " #"); i >= 0 {
		num = num[:i]
	}
	if m := perName.FindStringSubmatch(name); m != nil {
		return name + " = " + num + " per " + m[1]
	}
	for word, per := range map[string]string{"daily": "day", "weekly": "week", "hourly": "hour", "monthly": "month"} {
		if strings.Contains(strings.ToLower(name), word) {
			return name + " = " + num + " per " + per
		}
	}
	return name + " = " + num + " per day, " + name + " = " + num + " people or " + name + " = " + num + " kg"
}

var perName = regexp.MustCompile(`(?i)per_?(day|week|hour|month|year|person|meal)s?$`)

var fenced = regexp.MustCompile("(?s)```[a-zA-Z]*\\n(.*?)```")

// sheetFromReply rescues a sheet a model wrote into its reply instead of
// calling write_calculator, which small models sometimes do.
func (s *session) sheetFromReply(ctx context.Context, reply string) {
	best := ""
	for _, m := range fenced.FindAllStringSubmatch(reply, -1) {
		if len(m[1]) > len(best) && strings.Count(m[1], "\n") >= 1 {
			best = m[1]
		}
	}
	if best == "" {
		return
	}
	title := "Calculator"
	for _, l := range strings.Split(best, "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(l), "#"); ok && strings.TrimSpace(t) != "" {
			title = strings.TrimSpace(strings.TrimLeft(t, "#"))
			break
		}
	}
	args, _ := json.Marshal(map[string]string{"title": title, "text": best})
	s.writeSheet(ctx, string(args))
}
