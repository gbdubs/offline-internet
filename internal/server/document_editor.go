package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/doctext"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func (s *Server) apiRecord(w http.ResponseWriter, r *http.Request) (any, error) {
	return person(r).saved.Record(r.URL.Query().Get("id"))
}

func (s *Server) apiSaveRecord(w http.ResponseWriter, r *http.Request) (any, error) {
	var rec userdata.Record
	if err := decode(r, &rec); err != nil {
		return nil, err
	}
	return person(r).saved.SaveRecord(rec)
}

func (s *Server) apiPlanFile(w http.ResponseWriter, r *http.Request) (any, error) {
	store := person(r).saved
	if r.Method == "GET" {
		return store.Plan(r.URL.Query().Get("id"))
	}
	var plan userdata.Plan
	if err := decode(r, &plan); err != nil {
		return nil, err
	}
	return store.SavePlan(plan)
}

// Like doctext, use the system PDFKit without requiring cgo or a compiler
// on the reader's Mac. Open a private attachment or a temporary input file.
const documentPDF = `ObjC.import("PDFKit")
ObjC.import("AppKit")
function run(args){
 const d=$.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(args[0]))
 if(d.isNil() || d.isLocked || !d.pageCount) throw new Error("unreadable PDF")
 if(args[1]==="extract"){
  if(!d.allowsCopying) throw new Error("copying disabled")
  const out=$.PDFDocument.alloc.init
  for(const n of JSON.parse(args[3])){
   if(n<1 || n>d.pageCount) throw new Error("missing page")
   out.insertPageAtIndex(d.pageAtIndex(n-1).copy,out.pageCount)
  }
  if(args[4]) out.documentAttributes=$({"Subject":args[4]})
  if(!out.writeToURL($.NSURL.fileURLWithPath(args[2]))) throw new Error("cannot write PDF")
  return String(out.pageCount)
 }
 if(!+args[1]) return String(d.pageCount)
 const p=d.pageAtIndex(+args[1]-1)
 if(p.isNil()) throw new Error("missing page")
 const img=p.thumbnailOfSizeForBox($.NSMakeSize(2200,2200),1)
 const data=$.NSBitmapImageRep.imageRepWithData(img.TIFFRepresentation).representationUsingTypeProperties(3,$({NSImageCompressionFactor:0.92}))
 return data.base64EncodedStringWithOptions(0).js
}`

// Limit simultaneous PDFKit processes when a long document opens.
var pdfSlots = make(chan struct{}, 2)

func pdfOutput(ctx context.Context, path string, page int) ([]byte, error) {
	return runPDF(ctx, path, strconv.Itoa(page))
}

func runPDF(ctx context.Context, args ...string) ([]byte, error) {
	select {
	case pdfSlots <- struct{}{}:
		defer func() { <-pdfSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", append([]string{"-l", "JavaScript", "-e", documentPDF}, args...)...).Output()
	if err != nil {
		return nil, errors.New("PDFKit could not read this PDF or page. Check for a password or paste the text instead.")
	}
	return out, nil
}

func (s *Server) apiAttachmentUpload(w http.ResponseWriter, r *http.Request) (any, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<20))
	if err != nil {
		return nil, errors.New("could not read attachment (128 MB maximum)")
	}
	store := person(r).saved
	q := r.URL.Query()
	pages := 0
	mime := http.DetectContentType(data)
	if mime == "application/pdf" {
		out, err := renderData(r.Context(), data, 0)
		if err != nil {
			return nil, err
		}
		pages, err = strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			return nil, err
		}
	}
	name := q.Get("name")
	if name == "" {
		name = "Attachment"
	}
	file, err := store.AddAttachment(q.Get("folder"), name, data)
	if err != nil {
		return nil, err
	}
	return map[string]any{"asset": file.ID, "pages": pages, "mime": mime}, nil
}

func renderData(ctx context.Context, data []byte, page int) ([]byte, error) {
	dir, err := os.MkdirTemp("", "ark-print-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "file.pdf")
	if err = os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	return pdfOutput(ctx, path, page)
}

func (s *Server) documentAsset(w http.ResponseWriter, r *http.Request) {
	_, data, err := person(r).saved.DocumentFile(r.PathValue("name"), true)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	mime := http.DetectContentType(data)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if q := r.URL.Query().Get("page"); q != "" {
		page, err := strconv.Atoi(q)
		if err != nil || page <= 0 || mime != "application/pdf" {
			http.NotFound(w, r)
			return
		}
		out, err := renderData(r.Context(), data, page)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		data, err := base64.StdEncoding.DecodeString(string(out))
		if err != nil || len(data) == 0 {
			http.Error(w, "Could not render page", 400)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(data)
		return
	}
	if mime != "image/png" && mime != "image/jpeg" {
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	http.ServeContent(w, r, "attachment", time.Time{}, bytes.NewReader(data))
}

func (s *Server) apiTableFile(w http.ResponseWriter, r *http.Request) (any, error) {
	store := person(r).saved
	if r.Method == "GET" {
		return store.TableFile(r.URL.Query().Get("id"), "", nil)
	}
	var req struct {
		destination
		ID, Revision string
		Tables       []doctext.Table
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Tables) == 0 {
		return nil, errors.New("choose a worksheet")
	}
	if req.ID != "" {
		return store.TableFile(req.ID, req.Revision, req.Tables)
	}
	data, err := doctext.WriteTables(strings.ToLower(filepath.Ext(req.Name)), nil, req.Tables)
	if err != nil {
		return nil, err
	}
	if len(data) > 16<<20 {
		return nil, errors.New("spreadsheet exceeds 16 MB")
	}
	return saveDocument(r, req.destination, data)
}
