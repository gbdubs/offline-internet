package rag

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Estimate is a guess at how much there is to index in a collection, made
// by reading a sample of it.
type Estimate struct {
	Size     int64 `json:"size"` // of the collection when it was sampled
	Docs     int   `json:"docs"`
	Passages int   `json:"passages"`
}

// pdfBytesPerPassage is how much PDF file there is, typically, for each
// passage of text in it. Scanned and illustrated documents have far more.
const pdfBytesPerPassage = 20000

// sampleDocs is how many articles of an archive are read to estimate it.
const sampleDocs = 240

// EstimateArchive counts an archive's articles and reads an even sample of
// them to guess how many passages they hold in all. It takes a few seconds
// whatever the archive's size.
func EstimateArchive(ctx context.Context, path string) (Estimate, error) {
	a, err := zim.Open(path)
	if err != nil {
		return Estimate{}, err
	}
	defer a.Close()
	var est Estimate
	var pdfBytes, pdfs int64
	// First pass: how many articles there are. Reading every one's text
	// would take minutes for a large archive, so only every nth is read.
	total := 0
	if err := walk(ctx, a, 0, 0, func(Page) bool { total++; return true }); err != nil {
		return est, err
	}
	step := max(1, total/sampleDocs)
	sampled, passages := 0, 0
	seen := map[uint64]struct{}{} // text repeated from page to page is indexed once, so counted once
	err = walk(ctx, a, 0, step, func(p Page) bool {
		if p.PDF != nil {
			pdfs++
			pdfBytes += int64(len(p.PDF))
			return true
		}
		_, text := kiwix.HTMLToText(p.HTML)
		sampled++
		for _, ps := range Split(text, DefaultSplit) {
			h := PassageHash("", ps.Text)
			if _, dup := seen[h]; !dup {
				seen[h] = struct{}{}
				passages++
			}
		}
		return true
	})
	if err != nil {
		return est, err
	}
	est.Docs = total
	if sampled > 0 {
		est.Passages = int(float64(passages) / float64(sampled) * float64(total-int(pdfs)*step))
	}
	est.Passages += int(pdfBytes * int64(step) / pdfBytesPerPassage)
	return est, nil
}

// EstimateFiles counts the passages in standalone documents by reading
// them, which is quick and is kept for when they are indexed. Without a
// reader it guesses from their sizes.
func EstimateFiles(ctx context.Context, files []File, pdf *PDFReader) Estimate {
	est := Estimate{Docs: len(files)}
	for _, f := range files {
		if ctx.Err() != nil || !strings.EqualFold(filepath.Ext(f.Path), ".pdf") {
			continue
		}
		if pdf.Available() {
			if text, err := pdf.File(ctx, f.Link, f.Path); err == nil {
				est.Passages += len(SplitPages(text, DefaultSplit))
				continue
			}
		}
		if fi, err := os.Stat(f.Path); err == nil {
			est.Passages += int(fi.Size() / pdfBytesPerPassage)
		}
	}
	return est
}

// saved is what the manager remembers between runs: its estimates, and how
// fast this computer indexes.
type saved struct {
	Estimates map[string]Estimate `json:"estimates"`
	// Copies is how many copies of the model index fastest here; 0 until
	// that has been tried.
	Copies int       `json:"copies,omitempty"`
	Rate   float64   `json:"rate"` // passages a second
	RateAt time.Time `json:"rateAt"`
}

func loadSaved(dir string) saved {
	var s saved
	if b, err := os.ReadFile(filepath.Join(dir, "estimates.state")); err == nil {
		json.Unmarshal(b, &s)
	}
	if s.Estimates == nil {
		s.Estimates = map[string]Estimate{}
	}
	return s
}

func (s saved) store(dir string) {
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	b, _ := json.Marshal(s)
	tmp := filepath.Join(dir, "estimates.state.part")
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, filepath.Join(dir, "estimates.state"))
	}
}

// sampleText is a passage of ordinary length and wording, for timing the model.
const sampleText = "Oral rehydration therapy is a type of fluid replacement used to prevent and treat dehydration, especially due to diarrhea. " +
	"It involves drinking water with modest amounts of sugar and salts, specifically sodium and potassium. Oral rehydration therapy can also be given by a nasogastric tube. " +
	"Therapy can include the use of zinc supplements to reduce the duration of diarrhea in infants and children under the age of five. " +
	"Use of oral rehydration therapy has been estimated to decrease the risk of death from diarrhea by up to ninety-three percent. " +
	"Side effects may include vomiting, high blood sodium, or high blood potassium. If vomiting occurs, it is recommended that use be paused for ten minutes and then gradually restarted."

// MeasureRate times the embedding model on this computer and returns how
// many passages a second it manages when used as Build uses it, with
// parallel requests at once.
func MeasureRate(ctx context.Context, emb Embedder, parallel int) (float64, error) {
	const batch, rounds = 16, 4
	run := func(n int) error {
		errs := make(chan error, parallel)
		for p := 0; p < parallel; p++ {
			go func(p int) {
				var err error
				texts := make([]string, batch)
				for r := 0; r < n && err == nil; r++ {
					for i := range texts {
						texts[i] = GemmaWording.Doc("Sample", "", sampleText[(p*7+r*13+i*5)%60:]) // vary the text a little
					}
					_, err = emb.Embed(ctx, texts)
				}
				errs <- err
			}(p)
		}
		var first error
		for p := 0; p < parallel; p++ {
			if err := <-errs; err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	if err := run(1); err != nil { // loads the model
		return 0, err
	}
	start := time.Now()
	if err := run(rounds); err != nil {
		return 0, err
	}
	return float64(batch*parallel*rounds) / time.Since(start).Seconds(), nil
}
