package rag

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

type fakeModel struct {
	fakeEmbedder
	file string
}

func (m *fakeModel) Available() bool { return m.file != "" }
func (m *fakeModel) Model() string   { return m.file }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestManagerIndexesDocumentsAndFindsPassages(t *testing.T) {
	dir := t.TempDir()
	// Standalone documents whose text is already in the reader's cache, as
	// if the pdftext helper had read them.
	pdf := &PDFReader{Cache: filepath.Join(dir, "text")}
	pdf.keep("/files/docs/first-aid.pdf", "\f[page 1]\nBleeding: press firmly on the wound with a clean cloth and keep pressing until it stops.\n"+
		"\f[page 2]\nBurns: cool the burn under running water for twenty minutes and cover it loosely.\n")
	pdf.keep("/files/docs/canning.pdf", "\f[page 1]\nProcess pint jars of green beans in a pressure canner for twenty minutes at ten pounds.\n")
	pdf.Helper = os.Args[0] // any file that exists: everything needed is cached
	files := []File{{Link: "/files/docs/first-aid.pdf", Path: "first-aid.pdf", Title: "First Aid"}, {Link: "/files/docs/canning.pdf", Path: "canning.pdf", Title: "Canning"}}

	// This Mac's speed is already known, so the model is not run just to time it.
	saved{Rate: 50, Copies: 1, Estimates: map[string]Estimate{}}.store(filepath.Join(dir, "rag"))
	model := &fakeModel{file: "model.gguf"}
	var enabled atomic.Bool
	var sources atomic.Pointer[[]Source]
	sources.Store(&[]Source{{Book: "documents", Title: "Documents", Files: files, Size: 100}})
	m := &Manager{Dir: filepath.Join(dir, "rag"), Embed: model, PDF: pdf, Bits: 128,
		Sources: func() []Source { return *sources.Load() }, Enabled: enabled.Load}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	time.Sleep(50 * time.Millisecond)
	if st := m.Status(); st.Passages != 0 || m.Ready() {
		t.Fatalf("indexed while turned off: %+v", st)
	}
	enabled.Store(true)
	m.Kick()
	waitFor(t, "the index", func() bool { return m.Status().Complete == 1 })
	st := m.Status()
	if st.Passages != 3 || st.Bytes == 0 || len(st.Books) != 1 || st.Books[0].Title != "Documents" {
		t.Fatalf("status = %+v, want 3 passages in Documents", st)
	}
	// The fake model maps equal text to equal vectors, so asking with a
	// passage's own wording must find that passage.
	want := SplitPages("\f[page 2]\nBurns: cool the burn under running water for twenty minutes and cover it loosely.\n", DefaultSplit)[0]
	got := m.Near(ctx, m.Wording.Doc("First Aid", want.Section, want.Text), 2, nil)
	if len(got) == 0 || got[0].Link != "/files/docs/first-aid.pdf" || got[0].Position != 1 || got[0].Source != "Documents" {
		t.Fatalf("near = %+v, want passage 1 of first-aid.pdf", got)
	}
	if got[0].Hash != PassageHash(want.Section, want.Text) {
		t.Errorf("hit carries hash %x, want the passage's", got[0].Hash)
	}
	if got := m.Near(ctx, "anything", 2, map[string]bool{"other": true}); len(got) != 0 {
		t.Errorf("searched a book outside the requested set: %+v", got)
	}

	// When the documents change, the index is rebuilt; when they are
	// removed from the library, it is deleted.
	calls := model.count()
	sources.Store(&[]Source{{Book: "documents", Title: "Documents", Files: files[:1], Size: 60}})
	m.Kick()
	waitFor(t, "the rebuild", func() bool { st := m.Status(); return st.Complete == 1 && st.Passages == 2 })
	if model.count() != calls { // the remaining document did not change, so nothing goes to the model
		t.Errorf("made %d embedding calls for a rebuild in which no passage changed", model.count()-calls)
	}
	sources.Store(&[]Source{})
	m.Kick()
	waitFor(t, "the index to be deleted", func() bool {
		left, _ := filepath.Glob(filepath.Join(dir, "rag", "documents*"))
		return len(left) == 0 && !m.Ready()
	})
}

func TestManagerUsesAReadyMadeIndexInsteadOfBuilding(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "guide_en_all_2026-05.zim")
	var items []zim.Item
	for i := 0; i < 6; i++ {
		html := fmt.Sprintf("<html><head><title>Article %d</title></head><body><h1>Article %d</h1><p>Paragraph number %d, which is long enough to be kept as a passage in the index of this archive.</p></body></html>", i, i, i)
		items = append(items, zim.Item{Path: fmt.Sprintf("A%d", i), Title: fmt.Sprintf("Article %d", i), Mime: "text/html", Data: []byte(html), Front: true})
	}
	if err := zim.Write(archive, zim.Book{Main: "A0", Metadata: map[string]string{"Name": "guide_en_all", "Title": "Guide", "Language": "eng"}, Items: items}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(archive)
	src := Source{Book: "guide_en_all_2026-05", Title: "Guide", Archive: archive, Size: fi.Size()}

	// The publisher's side: build the index and write it as a Parquet file.
	meta := Meta{Model: "model.gguf", Bits: 768, Archive: filepath.Base(archive), ArchiveSize: fi.Size()}
	pub := filepath.Join(dir, "publisher")
	if err := Build(context.Background(), src.book(nil), &fakeEmbedder{}, BuildOptions{Dir: pub, Book: src.Book, Meta: meta, DocText: Wording{}.Doc}); err != nil {
		t.Fatal(err)
	}
	built := OpenBook(pub, src.Book, meta)
	published := filepath.Join(dir, "guide.parquet")
	if err := Export(built, published); err != nil {
		t.Fatal(err)
	}
	built.Close()

	// The reader's side. Its speed is already known, so the model is not
	// run just to time it.
	saved{Rate: 50, Copies: 1, Estimates: map[string]Estimate{}}.store(filepath.Join(dir, "rag"))
	model := &fakeModel{file: "model.gguf"}
	var offered atomic.Bool
	var asked atomic.Int32
	m := &Manager{Dir: filepath.Join(dir, "rag"), Embed: model, Bits: 768,
		Sources:      func() []Source { return []Source{src} },
		BuildLocally: func(Source) bool { return false },
		Prebuilt: func(_ context.Context, s Source, meta Meta, started func()) (string, error) {
			asked.Add(1)
			if !offered.Load() || meta.Archive != "guide_en_all_2026-05.zim" || meta.ArchiveSize != fi.Size() {
				return "", nil
			}
			started()
			copyTo := filepath.Join(dir, "download.parquet")
			b, _ := os.ReadFile(published)
			return copyTo, os.WriteFile(copyTo, b, 0o644)
		}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	waitFor(t, "the manager to look for an index", func() bool { return asked.Load() > 0 })
	time.Sleep(30 * time.Millisecond)
	if st := m.Status(); st.Passages != 0 || model.count() != 0 {
		t.Fatalf("with no ready-made index and local building off, indexed %d passages with %d model calls", st.Passages, model.count())
	}
	offered.Store(true)
	m.Kick()
	waitFor(t, "the ready-made index", func() bool { return m.Status().Complete == 1 })
	if st := m.Status(); st.Passages != 6 || model.count() != 0 || st.Speed != 50 || st.Books[0].Estimate != 6 || st.Books[0].Size != fi.Size() {
		t.Fatalf("after the download: %d passages, %d model calls; want 6 and none", st.Passages, model.count())
	}
	if _, err := os.Stat(filepath.Join(dir, "download.parquet")); err == nil {
		t.Error("the downloaded file was kept")
	}
	want := Split("# Article 4\n\nParagraph number 4, which is long enough to be kept as a passage in the index of this archive.", DefaultSplit)[0]
	got := m.Near(ctx, Wording{}.Doc("Article 4", want.Section, want.Text), 1, nil)
	if len(got) != 1 || got[0].Link != ArchiveLink(src.Book, "A4") {
		t.Errorf("near = %+v, want article A4", got)
	}
}

func TestEstimateArchiveAndMeasureRate(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "big_en_all_2026-05.zim")
	var items []zim.Item
	for i := 0; i < 1000; i++ {
		html := fmt.Sprintf("<html><head><title>Article %d</title></head><body><h1>Article %d</h1><p>First paragraph of article %d, which is long enough to be kept as a passage in an index.</p><h2>More</h2><p>Second paragraph of article %d, also long enough to be kept as a passage of its own.</p></body></html>", i, i, i, i)
		items = append(items, zim.Item{Path: fmt.Sprintf("A%d", i), Title: fmt.Sprintf("Article %d", i), Mime: "text/html", Data: []byte(html), Front: true})
	}
	if err := zim.Write(archive, zim.Book{Main: "A0", Metadata: map[string]string{"Name": "big_en_all", "Title": "Big", "Language": "eng"}, Items: items}); err != nil {
		t.Fatal(err)
	}
	est, err := EstimateArchive(context.Background(), archive)
	if err != nil {
		t.Fatal(err)
	}
	if est.Docs != 1000 || est.Passages < 1800 || est.Passages > 2200 {
		t.Errorf("estimate = %+v, want 1000 articles and about 2000 passages", est)
	}
	model := &fakeEmbedder{}
	rate, err := MeasureRate(context.Background(), model, 4)
	if err != nil || rate <= 0 || model.count() != 20 {
		t.Errorf("MeasureRate = %v, %v after %d calls", rate, err, model.count())
	}
}

func TestManagerDoesNotIndexWhatWillNotFit(t *testing.T) {
	dir := t.TempDir()
	pdf := &PDFReader{Cache: filepath.Join(dir, "text"), Helper: os.Args[0]}
	pdf.keep("/files/docs/first-aid.pdf", "\f[page 1]\nBleeding: press firmly on the wound with a clean cloth and keep pressing until it stops.\n")
	src := Source{Book: "documents", Item: "documents", Title: "Documents", Size: 100,
		Files: []File{{Link: "/files/docs/first-aid.pdf", Path: filepath.Join(dir, "first-aid.pdf"), Title: "First Aid"}}}
	os.WriteFile(src.Files[0].Path, []byte("%PDF"), 0o644)
	saved{Rate: 50, Copies: 1, Estimates: map[string]Estimate{}}.store(filepath.Join(dir, "rag"))
	model := &fakeModel{file: "model.gguf"}
	var free atomic.Int64
	free.Store(10 << 20) // less than an index is allowed to start with
	m := &Manager{Dir: filepath.Join(dir, "rag"), Embed: model, PDF: pdf, Bits: 128, Sources: func() []Source { return []Source{src} }, Space: free.Load}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	waitFor(t, "the space check", func() bool { st := m.Status(); return len(st.Books) == 1 && st.Books[0].NoSpace })
	if st := m.Status(); st.Passages != 0 || model.count() != 0 || st.Books[0].Needs < spaceMargin {
		t.Fatalf("with a full drive: %d passages, %d model calls, needs %d", st.Passages, model.count(), st.Books[0].Needs)
	}
	free.Store(10 << 30)
	m.Kick()
	waitFor(t, "the index once there is room", func() bool { return m.Status().Complete == 1 })
	if st := m.Status(); st.Books[0].NoSpace || st.Passages != 1 {
		t.Errorf("after space was freed: %+v", st.Books[0])
	}
	if got := Needs(1000, 400); got != 600*BytesPerPassage+spaceMargin {
		t.Errorf("Needs(1000, 400) = %d", got)
	}
}
