package server

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/userdata"
)

func (s *Server) apiManuals(w http.ResponseWriter, r *http.Request) (any, error) {
	return person(r).saved.Manuals()
}

func (s *Server) apiSaveManuals(w http.ResponseWriter, r *http.Request) (any, error) {
	var m userdata.Manuals
	if err := decode(r, &m); err != nil {
		return nil, err
	}
	version, err := person(r).saved.SaveManuals(m)
	return map[string]int64{"version": version}, err
}

// Like doctext, use the system PDFKit without requiring cgo or a compiler
// on the reader's Mac. Only a private, content-addressed file is opened.
const manualPDF = `ObjC.import("PDFKit")
ObjC.import("AppKit")
function run(args){
 const d=$.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(args[0]))
 if(d.isNil() || d.isLocked || !d.pageCount) throw new Error("unreadable PDF")
 if(!+args[1]) return String(d.pageCount)
 const p=d.pageAtIndex(+args[1]-1)
 if(p.isNil()) throw new Error("missing page")
 const img=p.thumbnailOfSizeForBox($.NSMakeSize(2200,2200),1)
 const data=$.NSBitmapImageRep.imageRepWithData(img.TIFFRepresentation).representationUsingTypeProperties(3,$({NSImageCompressionFactor:0.92}))
 return data.base64EncodedStringWithOptions(0).js
}`

// Limit simultaneous PDFKit processes when a long manual opens.
var pdfSlots = make(chan struct{}, 2)

func pdfOutput(ctx context.Context, path string, page int) ([]byte, error) {
	select {
	case pdfSlots <- struct{}{}:
		defer func() { <-pdfSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", manualPDF, path, strconv.Itoa(page)).Output()
	if err != nil {
		return nil, errors.New("PDFKit could not read this PDF or page. Check for a password or paste the text instead.")
	}
	return out, nil
}

func (s *Server) apiManualUpload(w http.ResponseWriter, r *http.Request) (any, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<20))
	if err != nil {
		return nil, errors.New("could not read attachment (128 MB maximum)")
	}
	store := person(r).saved
	name, err := store.SaveAsset(data)
	if err != nil {
		return nil, err
	}
	pages := 0
	if strings.HasSuffix(name, ".pdf") {
		out, err := pdfOutput(r.Context(), store.AssetPath(name), 0)
		if err != nil {
			return nil, err
		}
		pages, err = strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"asset": name, "pages": pages}, nil
}

func (s *Server) manualAsset(w http.ResponseWriter, r *http.Request) {
	path := person(r).saved.AssetPath(r.PathValue("name"))
	if path == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if q := r.URL.Query().Get("page"); q != "" {
		page, err := strconv.Atoi(q)
		if err != nil || page <= 0 || !strings.HasSuffix(path, ".pdf") {
			http.NotFound(w, r)
			return
		}
		out, err := pdfOutput(r.Context(), path, page)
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
	if strings.HasSuffix(path, ".bin") || strings.HasSuffix(path, ".pdf") {
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	http.ServeFile(w, r, path)
}
