package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/doctext"
)

func documentRequest(t *testing.T, h http.Handler, profile, path string, body []byte, want int) []byte {
	t.Helper()
	method := "POST"
	if body == nil {
		method = "GET"
	}
	r := httptest.NewRequest(method, "/api/saved/"+path, bytes.NewReader(body))
	r.RemoteAddr, r.Host = "127.0.0.1:1234", "localhost"
	r.Header.Set("X-Ark", "1")
	r.Header.Set("X-Ark-Profile", profile)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s got %d: %s", path, w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}

func TestDocumentRoutes(t *testing.T) {
	h := newTestServer(t)
	var p profile
	json.Unmarshal(documentRequest(t, h, "", "profiles", []byte(`{"name":"Sam"}`), 200), &p)
	var file struct{ ID string }
	req := []byte(`{"action":"text","name":"Reading.md","text":"Hello"}`)
	json.Unmarshal(documentRequest(t, h, p.ID, "documents", req, 200), &file)
	if file.ID == "" {
		t.Fatal("missing document ID")
	}
	documentRequest(t, h, p.ID, "documents", req, 400)
	copy := []byte(fmt.Sprintf(`{"action":"copy","id":%q,"name":"Copy.md"}`, file.ID))
	documentRequest(t, h, "", "documents", copy, 400)
	documentRequest(t, h, p.ID, "documents", copy, 200)
	if bytes.Contains(documentRequest(t, h, "", "documents", nil, 200), []byte("Reading.md")) {
		t.Fatal("profile leak")
	}
	if !bytes.Contains(documentRequest(t, h, p.ID, "documents", nil, 200), []byte("Copy.md")) {
		t.Fatal("missing copy")
	}
	for _, method := range []string{"GET", "POST"} {
		if do(h, method, "/api/saved/documents", "10.0.0.2:3210", "10.0.0.1", true) != 403 {
			t.Fatal("remote documents access")
		}
	}
}

func twoPagePDF() []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [4 0 R 6 0 R] /Count 2 >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}
	for _, word := range []string{"First", "Second"} {
		stream := "BT /F1 12 Tf 20 150 Td (" + word + ") Tj ET"
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> >> >>", len(objs)+2), fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, o := range objs {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

func TestSavePDFPages(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("PDFKit")
	}
	h := newTestServer(t)
	data := twoPagePDF()
	var list struct{ Root string }
	json.Unmarshal(documentRequest(t, h, "", "documents", nil, 200), &list)
	count := documentRequest(t, h, "", "documents/pdf", data, 200)
	if !strings.Contains(string(count), `"pages":2`) {
		t.Fatal(string(count))
	}
	documentRequest(t, h, "", "documents/pdf?name=bad.pdf&pages=[3]", data, 400)
	documentRequest(t, h, "", "documents/pdf?name=selected.pdf&pages=[2,1,2]&credit=Example", data, 200)
	out, err := os.ReadFile(filepath.Join(list.Root, "selected.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	text, _, err := doctext.Extract(t.Context(), "selected.pdf", out)
	if err != nil || text != "[Page 1]\nSecond\n\n[Page 2]\nFirst\n\n[Page 3]\nSecond" {
		t.Fatalf("pages %q: %v", text, err)
	}
	hits := documentRequest(t, h, "", "documents/search?q=type:pdf+%3Dsecond", nil, 200)
	if !bytes.Contains(hits, []byte("selected.pdf")) || !bytes.Contains(hits, []byte("First")) {
		t.Fatalf("PDF text search: %s", hits)
	}
	if _, err := os.Stat(filepath.Join(list.Root, "..", "assets")); !os.IsNotExist(err) {
		t.Fatal("saved the source as an attachment")
	}
}

func TestAddDocumentSelection(t *testing.T) {
	h := newTestServer(t)
	var list struct{ Root string }
	json.Unmarshal(documentRequest(t, h, "", "documents", nil, 200), &list)
	var folder struct{ ID string }
	json.Unmarshal(documentRequest(t, h, "", "documents", []byte(`{"action":"folder","name":"Hike"}`), 200), &folder)
	add := func(paths []string, want int) {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		for _, path := range paths {
			part, err := form.CreateFormFile("items", url.PathEscape(path))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(path, "/") {
				io.WriteString(part, "\x00\xff"+path)
			}
		}
		form.Close()
		r := httptest.NewRequest("POST", "/api/saved/documents/add?folder="+folder.ID, &body)
		r.RemoteAddr, r.Host = "127.0.0.1:1234", "localhost"
		r.Header.Set("X-Ark", "1")
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d: %s", w.Code, w.Body.String())
		}
	}
	paths := []string{"Camp & trail/empty/", "Camp & trail/Maps/Café + lake.gpx", "Camp & trail/notes.txt", "Water.calc.txt"}
	add(paths, 200)
	add(paths, 200)
	add([]string{"bad.txt", "../outside"}, 400)
	add(nil, 400)
	for _, dir := range []string{"Camp & trail", "Camp & trail 2"} {
		if info, err := os.Stat(filepath.Join(list.Root, "Hike", dir, "empty")); err != nil || !info.IsDir() {
			t.Fatal("missing empty directory")
		}
		data, err := os.ReadFile(filepath.Join(list.Root, "Hike", dir, "Maps", "Café + lake.gpx"))
		if err != nil || string(data) != "\x00\xff"+paths[1] {
			t.Fatal(data, err)
		}
	}
	if _, err := os.Stat(filepath.Join(list.Root, "Hike", "Water 2.calc.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(list.Root, "Hike", "bad.txt")); !os.IsNotExist(err) {
		t.Fatal("copied invalid selection")
	}
	if do(h, "POST", "/api/saved/documents/add", "10.0.0.2:3210", "10.0.0.1", true) != 403 {
		t.Fatal("remote upload")
	}
}

func TestSpreadsheetRoutes(t *testing.T) {
	h := newTestServer(t)
	var list struct{ Root string }
	json.Unmarshal(documentRequest(t, h, "", "documents", nil, 200), &list)
	for _, ext := range []string{".csv", ".tsv", ".xlsx"} {
		var file struct{ ID string }
		req := fmt.Sprintf(`{"name":"Water%s","tables":[{"name":"Sheet1","cells":[["Pump","2"],["Hose","=B1*2"]]}]}`, ext)
		json.Unmarshal(documentRequest(t, h, "", "documents/table", []byte(req), 200), &file)
		if file.ID == "" {
			t.Fatal("missing spreadsheet")
		}
		path := "documents/table?id=" + file.ID
		original := documentRequest(t, h, "", path, nil, 200)
		update := bytes.Replace(original, []byte("Pump"), []byte("Windlass"), 1)
		documentRequest(t, h, "", "documents/table", update, 200)
		documentRequest(t, h, "", "documents/table", update, 400)
		if !bytes.Contains(documentRequest(t, h, "", path, nil, 200), []byte("Windlass")) {
			t.Fatal("missing edit")
		}
		data, err := os.ReadFile(filepath.Join(list.Root, "Water"+ext))
		if err != nil {
			t.Fatal(err)
		}
		text, _, err := doctext.Extract(t.Context(), "Water"+ext, data)
		if err != nil || !strings.Contains(text, "Windlass") {
			t.Fatal(text, err)
		}
	}
	if do(h, "GET", "/api/saved/documents/table", "10.0.0.2:3210", "10.0.0.1", true) != 403 {
		t.Fatal("remote spreadsheet access")
	}
}
