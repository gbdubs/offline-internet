package llm

import (
	"fmt"

	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

// ModelChoice applies to one request. Never store the override in a profile.
type ModelChoice struct {
	Model      string `json:"model"`
	LoadAnyway bool   `json:"loadAnyway"`
}

// MemoryWarning stops a cold load before llama-server starts.
type MemoryWarning struct {
	Model        string `json:"model"`
	Message      string `json:"message"`
	Smaller      string `json:"smaller,omitempty"`
	SmallerTitle string `json:"smallerTitle,omitempty"`
}

func (w *MemoryWarning) Error() string { return w.Message }

// Estimate weights (including vision and split files), working buffers and
// the attention cache. Cache size varies by architecture and context length.
func modelBytes(m Model, ctxSize int) int64 {
	return m.Size + (512 << 20) + int64(ctxSize)*(64<<10)
}

// CheckMemory also covers Workshop, which runs its own llama-server.
func CheckMemory(m Model, models []Model, ctxSize int) *MemoryWarning {
	available, ok := sysinfo.AvailableMemory()
	return memoryWarning(m, models, ctxSize, sysinfo.MemoryBytes(), available, ok)
}

func memoryWarning(m Model, models []Model, ctxSize int, total, available int64, measured bool) *MemoryWarning {
	const gb = 1 << 30
	need := modelBytes(m, ctxSize)
	// Leave 1–2 GB for the desktop and other apps to keep working.
	reserve := min(max(total/10, gb), 2*gb)
	oversized := total > 0 && (int64(m.MinRAMGB)*gb > total || need+reserve > total)
	if !oversized && (!measured || available >= need+reserve) {
		return nil
	}
	w := &MemoryWarning{Model: m.ID}
	w.Message = fmt.Sprintf("Loading %s could slow down this Mac. ", m.Title)
	if measured {
		w.Message += fmt.Sprintf("It may use about %.1f GB, with %.1f GB available. ", float64(need)/gb, float64(available)/gb)
	}
	if int64(m.MinRAMGB)*gb > total && total > 0 {
		w.Message += fmt.Sprintf("This model calls for %d GB of memory, and this Mac has %.1f GB. ", m.MinRAMGB, float64(total)/gb)
	}
	w.Message += "Quit other apps and try again"
	smallest := m.Size
	for _, alt := range models {
		if alt.ID != m.ID && alt.Fits && alt.Weights != "" && alt.Size > 0 && alt.Size < smallest {
			w.Smaller, w.SmallerTitle, smallest = alt.ID, alt.Title, alt.Size
		}
	}
	if w.Smaller != "" {
		w.Message += ", or use a smaller installed model"
	}
	w.Message += "."
	return w
}
