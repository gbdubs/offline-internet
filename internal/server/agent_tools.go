package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gbdubs/offline-internet/internal/doctext"
	"github.com/gbdubs/offline-internet/internal/llm"
)

// Only the newest question can enable actions. Page context, attached files,
// previous turns and tool responses are never part of the selection.
const taskPrefix = `(^|[.!?\n]\s*|\b(please|(can|could|will|would) you|then|and|help me|i want to|i need to) )`

var (
	askHow     = regexp.MustCompile(`^(how (do i|can i|to|does|would i|did|do you)|can (ark|i)|what are the steps|what is an?|explain|teach me|show me how|tell me how|help me learn)\b`)
	askCreate  = regexp.MustCompile(taskPrefix + `(create|make|build|generate|draft|write|save|export|produce|prepare|draw|plot|put|convert|give me|turn .+ into|i (need|want))\b`)
	askNoWrite = regexp.MustCompile(`\b(do not|don't|don’t|never|without (saving|creating|making|writing)|no need to|not to|just explain|only explain|read.only)\b`)
	askSheet   = regexp.MustCompile(`\b(spreadsheets?|workbooks?|excel|xlsx|csv|tsv|chore charts?)\b`)
	askFile    = regexp.MustCompile(`\b(files?|documents?|markdown|txt|my notes|my chats|pdf|docx)\b|\.md\b`)
	askMap     = regexp.MustCompile(`\b(maps?|geojson|gpx|coordinates|waypoints?)\b`)
	askNearby  = regexp.MustCompile(`\b(near me|places near|nearby|near|around|within [0-9.]+ (miles?|km|meters?)|closest|nearest)\b`)
	askData    = regexp.MustCompile(`\b(map datasets?|map data|installed|available|downloaded|coverage)\b`)
	askRoute   = regexp.MustCompile(`\b(en ?route|routes? (from|between|to|through)|road trips? (from|between|to|through)|along (the|my|our|a) (way|drive|route)|drive from|driving from|directions from|on the way|between .+ for a road trip|(plan|map|plot|create|make|draw|find|show) (me )?(a |the |my |our )?(driving |walking |bike )?(route|road trip))\b`)
	askStops   = regexp.MustCompile(taskPrefix + `(find|locate|show|list|where|plot|mark|plan|search|look up|get|give me|directions from)\b`)
	askPlot    = regexp.MustCompile(taskPrefix + `(map|pin)\b|\b(pin .+ on (a|the) map|plot .*(locations|coordinates|waypoints))\b`)
	mapOutput  = regexp.MustCompile(`\b(maps?|geojson|pins?|waypoints?)\b`)
	askNamed   = regexp.MustCompile(`\b[\w-]+\.(xlsx|csv|tsv|md|txt|pdf|docx|geojson|gpx)\b`)
	askSaved   = regexp.MustCompile(`\b(my|our|saved|existing|read|open|load|search|list) (\w+ ){0,3}(files?|documents?|notes|chats|maps?|geojson|gpx|spreadsheets?|workbooks?|xlsx|csv|tsv|pdf|docx)\b|\bin ark documents\b`)
	inputFrom  = regexp.MustCompile(`\b(from|using|based on)\b`)
)

func stringParam(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// LocalTools is shared by streaming Ask and saved conversations.
func (a *agentLibrary) LocalTools(question string) []llm.LocalTool {
	if a.profile == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(readingNote.ReplaceAllString(question, "")))
	if askHow.MatchString(q) {
		return nil
	}
	// Match the requested output, excluding its topic and input files.
	// "Write a poem about a road trip" and "make a map from a spreadsheet"
	// should offer neither a route nor a spreadsheet writer.
	task, _, _ := strings.Cut(q, " about ")
	target := inputFrom.Split(task, 2)[0]
	write := !askNoWrite.MatchString(q)
	create := write && askCreate.MatchString(target)
	wantSheet, wantMap := askSheet.MatchString(target), mapOutput.MatchString(target)
	plot := write && askPlot.MatchString(task)
	lookup := askStops.MatchString(task)
	trip := askRoute.MatchString(task) && (lookup || plot || create)
	attached := strings.Contains(task, "attached")
	saved := !attached && (askSaved.MatchString(task) || !create && askNamed.MatchString(task))
	mapRef := askMap.MatchString(task)
	datasets := mapRef && askData.MatchString(task)
	maps := trip || plot || datasets || lookup && askNearby.MatchString(task) ||
		mapRef && (lookup || saved || create && wantMap)
	files := askSheet.MatchString(task) || askFile.MatchString(task)
	fromFile := create && inputFrom.MatchString(task) && files && !attached
	var out []llm.LocalTool
	if fromFile || saved && (files || mapRef && !datasets) {
		out = append(out, llm.LocalTool{Name: "list_files", Status: "Looking in Ark Documents",
			Description: "List saved maps and other personal files by partial filename. Call read_article with a result number to read it.",
			Properties:  map[string]any{"filter": stringParam("Part of a path, or blank for all"), "maps_only": map[string]any{"type": "boolean"}, "offset": map[string]any{"type": "integer"}}, Required: []string{}, Run: a.listFiles})
	}
	if create && wantSheet {
		out = append(out, llm.LocalTool{Name: "create_spreadsheet", Status: "Creating a spreadsheet", Creates: true,
			Description: "Create an editable spreadsheet. Include a header and all rows as plain text. For a schedule or chore chart, fill in sample assignments unless the user asks for a blank template.",
			Properties:  map[string]any{"name": stringParam("Filename ending in .xlsx (default), .csv or .tsv"), "rows": map[string]any{"type": "array", "description": "Header followed by completed rows. For a chore chart, assign actual chores to every person unless a blank template was requested.", "items": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}},
			Required:    []string{"name", "rows"}, Run: a.createSpreadsheet})
	}
	if create && askFile.MatchString(target) && !wantSheet && !wantMap {
		out = append(out, llm.LocalTool{Name: "create_document", Status: "Creating a document", Creates: true,
			Description: "Save a new Markdown or plain text file.", Properties: map[string]any{"name": stringParam("Filename ending in .md or .txt"), "text": stringParam("Entire document")}, Required: []string{"name", "text"}, Run: a.createDocument})
	}
	if maps {
		out = append(out, llm.LocalTool{Name: "search_map", Status: "Searching offline maps",
			Description: "Search installed maps for a name, address, or category near a town. Results are suggestions. Never substitute a partial match for a destination. Leave query empty to list available map datasets.",
			Properties:  map[string]any{"query": stringParam("For example, gas stations near Boulder, CO")}, Required: []string{}, Run: a.searchMap})
		locations := map[string]any{"type": "array", "items": stringParam("Town and state, address, or known decimal latitude,longitude")}
		if trip && write {
			out = append(out, llm.LocalTool{Name: "map_route", Status: "Planning a route and checking places along it", Creates: true,
				Description: "Save an editable route map. For places en route, include category to pin all matches within 2 km from installed Places datasets. Call directly with the requested endpoints and category. Never guess coordinates.",
				Properties:  map[string]any{"name": stringParam("Map title"), "stops": locations, "category": stringParam("Kind of stop, e.g. public restrooms or gas stations. Omit for route only."), "mode": map[string]any{"type": "string", "enum": []string{"drive", "walk", "bike"}}}, Required: []string{"name", "stops"}, Run: a.mapRoute})
		} else if plot || create && wantMap {
			out = append(out, llm.LocalTool{Name: "create_map", Status: "Creating a map", Creates: true,
				Description: "Save an editable map with a pin at each location. Use place names or supplied coordinates, never guessed coordinates.", Properties: map[string]any{"name": stringParam("Map title"), "locations": locations}, Required: []string{"name", "locations"}, Run: a.createMap})
		}
	}
	return out
}

func (a *agentLibrary) listFiles(ctx context.Context, args []byte) ([]llm.Hit, error) {
	var req struct {
		Filter   string
		MapsOnly bool `json:"maps_only"`
		Offset   int
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	files, err := a.profile.saved.Documents()
	if err != nil {
		return nil, err
	}
	skip, _ := ctx.Value(answeringChat{}).(string)
	var hits []llm.Hit
	filter := strings.ToLower(req.Filter)
	for _, f := range files {
		if f.ID == skip || f.Kind == "folder" || !strings.Contains(strings.ToLower(f.Path), filter) {
			continue
		}
		if req.MapsOnly && f.Kind != ".ark.geojson" && f.Kind != ".geojson" && f.Kind != ".gpx" {
			continue
		}
		if req.Offset > 0 {
			req.Offset--
			continue
		}
		if len(hits) == 20 {
			hits[19].Snippet += " (more files available, increase offset by 20)"
			break
		}
		hits = append(hits, documentHit(f.ID, f.Path, fmt.Sprintf("%d bytes", f.Size)))
	}
	return hits, ctx.Err()
}

func documentHit(id, name, summary string) llm.Hit {
	return llm.Hit{Title: name, Link: documentLink + url.QueryEscape(id), Source: "Ark Documents", Snippet: summary}
}

func (a *agentLibrary) saveFile(ctx context.Context, name string, data []byte) ([]llm.Hit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > 16<<20 || strings.TrimSpace(strings.TrimSuffix(name, filepath.Ext(name))) == "" {
		return nil, errors.New("provide a file name and content up to 16 MB")
	}
	f, err := a.profile.saved.NewDocument("", name, data)
	if err != nil {
		return nil, err
	}
	return []llm.Hit{documentHit(f.ID, f.Path, "")}, nil
}

func (a *agentLibrary) createDocument(ctx context.Context, args []byte) ([]llm.Hit, error) {
	var req struct{ Name, Text string }
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	if filepath.Ext(req.Name) == "" {
		req.Name += ".md"
	}
	ext := strings.ToLower(filepath.Ext(req.Name))
	if ext != ".md" && ext != ".txt" || strings.Contains(strings.ToLower(req.Name), ".calc") || strings.TrimSpace(req.Text) == "" {
		return nil, errors.New("provide a nonempty Markdown (.md) or plain text (.txt) document")
	}
	return a.saveFile(ctx, req.Name, []byte(req.Text))
}

func (a *agentLibrary) createSpreadsheet(ctx context.Context, args []byte) ([]llm.Hit, error) {
	var req struct {
		Name string
		Rows [][]string
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, err
	}
	if filepath.Ext(req.Name) == "" {
		req.Name += ".xlsx"
	}
	// Keep generated cells inert when the file is opened outside Ark too.
	ext := strings.ToLower(filepath.Ext(req.Name))
	for _, row := range req.Rows {
		for i, cell := range row {
			s := strings.TrimSpace(cell)
			if s == "" {
				continue
			}
			if strings.HasPrefix(s, "=") || ext != ".xlsx" && strings.ContainsAny(s[:1], "+-@") {
				if _, err := strconv.ParseFloat(s, 64); err != nil {
					row[i] = "'" + cell
				}
			}
		}
	}
	data, err := doctext.WriteTables(ext, nil, []doctext.Table{{Name: "Sheet1", Cells: req.Rows}})
	if err != nil {
		return nil, err
	}
	return a.saveFile(ctx, req.Name, data)
}
