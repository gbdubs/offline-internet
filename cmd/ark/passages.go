package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/ragjob"
)

// passages runs the job that keeps the published passage indexes current
// (see internal/ragjob). It is run about once a month, by whoever publishes
// Ark's indexes, and can be stopped and run again at any time.
func passages(args []string) {
	if len(args) > 0 && args[0] == "cache" {
		if err := cachePassages(args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(args) == 0 || args[0] != "publish" {
		log.Fatal("usage: ark passages cache -root DIR [-also DIR] [-until RFC3339]\n       ark passages publish -out DIR -key FILE -model FILE.gguf -llama LLAMA_SERVER [-work DIR] [-pdftext FILE] [-library DIR,DIR] [-only REGEXP] [-instances N] [-keep N]")
	}
	fs := flag.NewFlagSet("passages publish", flag.ExitOnError)
	out := fs.String("out", "", "folder that mirrors what is published (kept between runs)")
	work := fs.String("work", "", "scratch folder for downloads and indexes being built (default: OUT/../passages-work)")
	key := fs.String("key", "", "release signing key")
	model := fs.String("model", "", "embedding model file")
	llama := fs.String("llama", "", "llama-server program")
	pdftext := fs.String("pdftext", "", "pdftext helper, to index PDFs inside archives")
	libs := fs.String("library", "", "folders that may already hold archives, comma-separated")
	only := fs.String("only", "", "only archives whose file names match this regular expression")
	instances := fs.Int("instances", 3, "copies of the model to run at once")
	keep := fs.Int("keep", 2, "versions of each archive to keep published")
	fs.Parse(args[1:])
	if *out == "" || *key == "" || *model == "" || *llama == "" {
		log.Fatal("-out, -key, -model and -llama are required")
	}
	if *work == "" {
		*work = filepath.Join(filepath.Dir(filepath.Clean(*out)), "passages-work")
	}
	opt := ragjob.Options{Out: *out, Work: *work, Key: *key, Model: *model, Wording: rag.GemmaWording, Keep: *keep,
		Log: func(format string, a ...any) { log.Printf(format, a...) }}
	if *only != "" {
		re, err := regexp.Compile(*only)
		if err != nil {
			log.Fatal(err)
		}
		opt.Only = re
	}
	if *libs != "" {
		opt.Libraries = strings.Split(*libs, ",")
	}
	if *pdftext != "" {
		opt.PDF = &rag.PDFReader{Helper: *pdftext, Cache: filepath.Join(*work, "text")}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Print("reading the Kiwix library")
	snap, err := catalog.FetchKiwixLibrary(ctx)
	if err != nil {
		log.Fatal(err)
	}
	if opt.Catalog, err = catalog.Load("", snap); err != nil {
		log.Fatal(err)
	}
	opt.Snapshot = snap
	os.MkdirAll(*work, 0o755)
	var helpers []*rag.Helper
	for i := 0; i < max(1, *instances); i++ {
		h := &rag.Helper{Name: fmt.Sprintf("embed-%d", i), Binary: func() string { return *llama }, Weights: func() string { return *model },
			Args: rag.EmbedArgs,
			Log: func() io.WriteCloser {
				f, _ := os.Create(filepath.Join(*work, fmt.Sprintf("llama-embed-%d.log", i)))
				return f
			}}
		helpers = append(helpers, h)
		opt.Embedders = append(opt.Embedders, h)
	}
	res, err := ragjob.Run(ctx, opt)
	for _, h := range helpers {
		h.Stop()
	}
	if res != nil {
		fmt.Print(res.Summary())
	}
	if err != nil {
		log.Fatal(err)
	}
	if len(res.Failed) > 0 {
		os.Exit(1)
	}
}
