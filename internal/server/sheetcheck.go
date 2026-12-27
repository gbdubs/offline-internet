package server

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/web"
)

// The assistant's calculator sheets are worked out by the same engine the
// page uses, web/units.js, run by the Mac's own JavaScript (no browser or
// other runtime needed), so what it is told matches what the person sees.
const sheetRunner = `
function run(argv) {
  const r = arkUnits.evaluateSheet(argv[0], {});
  const src = argv[0].split("\n");
  return JSON.stringify(r.lines.map((l, i) => ({
    line: i + 1, source: src[i], kind: l.kind,
    result: l.kind === "unit" ? (l.unit.def ? "1 " + l.name + " = " + l.unit.def : "new unit") :
      l.values ? l.values.map(v => arkUnits.display(v)).join(", ") : "",
    error: l.error || "", note: l.note || "",
  })));
}`

var (
	sheetScriptOnce sync.Once
	sheetScript     string
	sheetSlots      = make(chan struct{}, 2)
)

func checkSheet(ctx context.Context, text string) ([]llm.SheetLine, error) {
	sheetScriptOnce.Do(func() {
		if b, err := web.Files.ReadFile("units.js"); err == nil {
			sheetScript = string(b) + sheetRunner
		}
	})
	if sheetScript == "" {
		return nil, errors.New("the calculator engine is missing")
	}
	select {
	case sheetSlots <- struct{}{}:
		defer func() { <-sheetSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", sheetScript, text).Output()
	if err != nil {
		return nil, errors.New("the Mac's JavaScript could not run the calculator")
	}
	var lines []llm.SheetLine
	if err := json.Unmarshal(out, &lines); err != nil {
		return nil, errors.New("the calculator gave an unreadable answer")
	}
	return lines, nil
}

func (a *agentLibrary) CheckSheet(ctx context.Context, text string) ([]llm.SheetLine, error) {
	return checkSheet(ctx, text)
}
