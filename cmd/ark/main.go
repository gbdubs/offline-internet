// Command ark is the Ark offline library server.
//
//	ark [--root DIR] [--port N] [--no-browser]   run the app (default)
//	ark snapshot [--out FILE]                    refresh the bundled Kiwix listing
//	ark weather-radio [--out FILE]               refresh the bundled NOAA Weather Radio directory
//	ark install --root DIR ID...                 download items without the UI
//	ark articles [COLLECTION] SOURCE_DIR OUTPUT.zim  build a bundled collection
//	ark presets                                  print preset sizes
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/gbdubs/offline-internet/internal/articles"
	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/terrain"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/server"
	"github.com/gbdubs/offline-internet/internal/speech"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/update"
	"github.com/gbdubs/offline-internet/internal/weatherradio"
	"github.com/gbdubs/offline-internet/internal/workshop"
)

func main() {
	download.ConfigureCache()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "snapshot":
			snapshot(os.Args[2:])
			return
		case "weather-radio":
			f := flag.NewFlagSet("weather-radio", flag.ExitOnError)
			out := f.String("out", "internal/weatherradio/directory.json", "path to the bundled directory")
			f.Parse(os.Args[2:])
			if f.NArg() != 0 {
				log.Fatal("usage: ark weather-radio [--out FILE]")
			}
			if err := weatherradio.Refresh(context.Background(), *out); err != nil {
				log.Fatal(err)
			}
			log.Printf("weather radio directory refreshed: %s", *out)
			return
		case "passages": // cache locally or publish signed passage indexes
			passages(os.Args[2:])
			return
		case "install":
			installCmd(os.Args[2:])
			return
		case "update":
			updateCmd(os.Args[2:])
			return
		case "check":
			checkCmd(os.Args[2:])
			return
		case "keygen":
			keygenCmd(os.Args[2:])
			return
		case "release":
			releaseCmd(os.Args[2:])
			return
		case "presets":
			presets(os.Args[2:])
			return
		case "version":
			fmt.Println(server.Version)
			return
		case "pack": // used when building the app
			if len(os.Args) != 4 {
				log.Fatal("usage: ark pack DIR OUTPUT")
			}
			if err := workshop.Pack(os.Args[2], os.Args[3]); err != nil {
				log.Fatal(err)
			}
			return
		case "build-places":
			if len(os.Args) != 4 {
				log.Fatal("usage: ark build-places CACHE_ROOT DEST_DIR")
			}
			if err := buildPlaces(context.Background(), os.Args[2], os.Args[3]); err != nil {
				log.Fatal(err)
			}
			return
		case "places":
			if len(os.Args) < 4 {
				log.Fatal("usage: ark places OUTPUT_DIR CACHE_DIR [set ...]")
			}
			if err := places.Distill(context.Background(), os.Args[2], os.Args[3], os.Args[4:]); err != nil {
				log.Fatal(err)
			}
			return
		case "lands": // used when building the app: distill public land outlines
			if len(os.Args) != 4 {
				log.Fatal("usage: ark lands OUTPUT.lands CACHE_DIR")
			}
			if err := lands.Distill(context.Background(), os.Args[2], os.Args[3]); err != nil {
				log.Fatal(err)
			}
			return
		case "terrain": // for testing: download elevation for an area, as adding the source does
			if len(os.Args) != 4 && len(os.Args) != 9 {
				log.Fatal("usage: ark terrain OUTPUT.dem us|world  or  ark terrain OUTPUT.dem box WEST SOUTH EAST NORTH ZOOM")
			}
			regions, ok := terrain.Sets[os.Args[3]]
			if os.Args[3] == "box" && len(os.Args) == 9 {
				var r terrain.Region
				_, err := fmt.Sscan(strings.Join(os.Args[4:], " "), &r.West, &r.South, &r.East, &r.North, &r.Zoom)
				regions, ok = []terrain.Region{r}, err == nil
			}
			if !ok {
				log.Fatal("unknown area ", os.Args[3])
			}
			start := time.Now()
			err := terrain.Build(context.Background(), os.Args[2], regions, func(d, n int) {
				if d%500 == 0 || d == n {
					log.Printf("terrain: %d of %d tiles, %s", d, n, time.Since(start).Round(time.Second))
				}
			})
			if err != nil {
				log.Fatal(err)
			}
			return
		case "articles":
			args := os.Args[2:]
			name := "without-power" // original two-argument invocation
			if len(args) == 3 {
				name, args = args[0], args[1:]
			}
			if len(args) != 2 {
				log.Fatal("usage: ark articles [without-power|construction|pet-care] SOURCE_DIR OUTPUT.zim")
			}
			var collection articles.Collection
			switch name {
			case "construction":
				collection = articles.Construction
			case "pet-care":
				collection = articles.PetCare
			case "without-power":
				collection = articles.WithoutPower
			default:
				log.Fatal("unknown article collection ", name)
			}
			arts, err := articles.Load(args[0])
			if err == nil {
				err = articles.Build(arts, collection, args[1], time.Now())
			}
			if err != nil {
				log.Fatal(err)
			}
			log.Printf("articles: %d articles in %s", len(arts), args[1])
			return
		case "speech-samples": // refresh web/samples from a library that has every speech model
			if len(os.Args) != 4 {
				log.Fatal("usage: ark speech-samples LIBRARY_ROOT web/samples")
			}
			lib, err := library.Open(os.Args[2])
			if err == nil {
				err = speechSamples(lib, os.Args[3])
				lib.Close()
			}
			if err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	serve(os.Args[1:])
}

// defaultRoot is the folder containing Ark.app (normally the drive root). A
// drive with an existing library is used even if it can't be written to. The
// second result explains any fallback.
func defaultRoot() (root, notice string) {
	if r := os.Getenv("ARK_ROOT"); r != "" {
		return r, ""
	}
	if app := library.AppBundle(); app != "" {
		root := filepath.Dir(app)
		if isWritable(root) {
			return root, ""
		}
		if _, err := os.Stat(filepath.Join(root, library.DataDirName, "state.json")); err == nil || library.HasBundle(root) {
			return root, ""
		}
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Ark"), "Ark couldn't use the drive it was opened from, so it's using an Ark folder on this computer. If you clicked Don't Allow, turn on access under System Settings → Privacy & Security → Files and Folders, then reopen Ark."
	}
	wd, _ := os.Getwd()
	return wd, ""
}

func isWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".ark-write-test")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

func speechSamples(lib *library.Library, dir string) error {
	snap, err := catalog.LoadSnapshot(nil)
	if err != nil {
		return err
	}
	cat, err := catalog.Load("", snap)
	if err != nil {
		return err
	}
	return speech.NewEngine(lib).MakeSamples(context.Background(), cat.Items, dir)
}

func serve(args []string) {
	fs := flag.NewFlagSet("ark", flag.ExitOnError)
	root := fs.String("root", "", "library root (folder that holds ark/); default: next to Ark.app")
	port := fs.Int("port", 7878, "local port (0 = any)")
	noBrowser := fs.Bool("no-browser", false, "don't open a browser window")
	fs.Parse(args)
	rootNotice := ""
	if *root == "" {
		*root, rootNotice = defaultRoot()
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	// Two copies must never manage one library: join the one already running.
	if other, ok := library.InstanceAt(*root); ok && other > 0 {
		url := fmt.Sprintf("http://127.0.0.1:%d/", other)
		fmt.Printf("ARK_URL=%s\n", url)
		if !*noBrowser && runtime.GOOS == "darwin" {
			exec.Command("open", url).Start()
		}
		for {
			if _, running := library.InstanceAt(*root); !running {
				return
			}
			select {
			case <-sig:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
	lib, err := library.Open(*root)
	if err != nil {
		log.Fatal(err)
	}
	srv, err := server.New(lib)
	if err != nil {
		log.Fatal(err)
	}
	srv.RootNotice = rootNotice
	url, err := srv.Listen(*port)
	if err != nil {
		log.Fatal(err)
	}
	// The macOS wrapper app reads this line to find the UI.
	fmt.Printf("ARK_URL=%s\n", url)
	log.Printf("Ark %s serving %s at %s", server.Version, lib.Root, url)
	if !*noBrowser && runtime.GOOS == "darwin" {
		exec.Command("open", url).Start()
	}
	// Exit when the parent (wrapper app) goes away.
	go func() {
		ppid := os.Getppid()
		for range time.Tick(2 * time.Second) {
			if os.Getppid() != ppid {
				sig <- syscall.SIGTERM
				return
			}
		}
	}()
	select {
	case <-sig:
	case <-srv.Done():
	}
	srv.Shutdown()
	// The image helper sees EOF when this process exits, after the OS
	// releases any remaining search indexes and helper file handles.
}

func snapshot(args []string) {
	fs := flag.NewFlagSet("snapshot", flag.ExitOnError)
	out := fs.String("out", "catalog/kiwix-snapshot.json", "output file")
	fs.Parse(args)
	snap, err := catalog.FetchKiwixLibrary(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	snap.Entries = snap.SortedEntries()
	b, _ := snap.Marshal()
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %d entries to %s\n", len(snap.Entries), *out)
}

func presets(args []string) {
	fs := flag.NewFlagSet("presets", flag.ExitOnError)
	ram := fs.Int("ram-gb", int(sysinfo.MemoryBytes()>>30), "memory of the destination Mac in GB")
	fs.Parse(args)
	snap, _ := catalog.LoadSnapshot(nil)
	cat, err := catalog.Load("", snap)
	if err != nil {
		log.Fatal(err)
	}
	var tools int64
	for _, it := range cat.RequiredItems() {
		tools += it.Size
	}
	for _, base := range cat.Presets {
		p := cat.PresetForRAM(base, *ram, nil)
		total := cat.PresetSize(p.Items) + tools
		fmt.Printf("%-10s %7.1f GB of %6.1f GB budget (%d items, %.1f GB before trimming)\n", p.ID, float64(total)/1e9, float64(p.Budget)/1e9, len(p.Items), float64(cat.TotalSize(p.Items)+tools)/1e9)
	}
}

// installCmd downloads items from the command line (handy for building drives on a server).
func installCmd(args []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	root := fs.String("root", "", "library root")
	preset := fs.String("preset", "", "install a whole preset")
	ram := fs.Int("ram-gb", int(sysinfo.MemoryBytes()>>30), "memory of the destination Mac in GB")
	fs.Parse(args)
	if *root == "" {
		log.Fatal("--root is required")
	}
	lib, err := library.Open(*root)
	if err != nil {
		log.Fatal(err)
	}
	srv, err := server.New(lib)
	if err != nil {
		log.Fatal(err)
	}
	ids := fs.Args()
	snap, _ := catalog.LoadSnapshot(nil)
	cat, err := catalog.Load(lib.Path("catalog.json"), snap)
	if err != nil {
		log.Fatal(err)
	}
	if *preset != "" {
		p := cat.Preset(*preset)
		if p == nil {
			log.Fatalf("unknown preset %s", *preset)
		}
		chosen := append([]string(nil), ids...)
		for _, in := range lib.List() {
			chosen = append(chosen, in.ID)
		}
		p = cat.PresetForRAM(p, *ram, chosen)
		// Finish trimming first so the temporary source does not crowd out
		// the rest of a preset on a small drive.
		for _, id := range p.Items {
			it := cat.Item(id)
			if it.MajorOf == "" {
				ids = append(ids, id)
			} else if lib.Get(id) == nil {
				srv.SubmitInstall(it, it.Title, func(ctx context.Context, j *jobs.Job) error {
					return srv.Inst.Install(ctx, it, j)
				})
				waitForJobs(srv)
			}
		}
	}
	if !library.HasBundledRuntime() {
		for _, it := range cat.RequiredItems() {
			ids = append([]string{it.ID}, ids...)
		}
	}
	for _, id := range ids {
		if lib.Get(id) != nil {
			continue
		}
		it := cat.Item(id)
		if it == nil {
			log.Fatalf("unknown item %s", id)
		}
		srv.SubmitInstall(it, it.Title, func(ctx context.Context, j *jobs.Job) error {
			return srv.Inst.Install(ctx, it, j)
		})
	}
	waitForJobs(srv)
	if err := srv.Lib.Close(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("all done")
}

// waitForJobs prints progress until queued work ends, exiting non-zero on failure.
func waitForJobs(srv *server.Server) {
	all := func() []jobs.Info { return append(srv.Jobs.List(), srv.Land.List()...) }
	for {
		time.Sleep(2 * time.Second)
		active := false
		var line []string
		for _, j := range all() {
			switch j.State {
			case jobs.Running:
				active = true
				pct := 0.0
				if j.Total > 0 {
					pct = 100 * float64(j.Done) / float64(j.Total)
				}
				line = append(line, fmt.Sprintf("%s %.1f%% %.1f MB/s", j.Key, pct, j.Speed/1e6))
			case jobs.Queued:
				active = true
			}
		}
		if len(line) > 0 {
			fmt.Println(strings.Join(line, " | "))
		}
		if !active {
			break
		}
	}
	failed := 0
	for _, j := range all() {
		if j.State == jobs.Failed {
			failed++
			fmt.Printf("FAILED %s: %s\n", j.Key, j.Error)
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}

func openForCLI(root string) (*library.Library, *server.Server) {
	if root == "" {
		log.Fatal("--root is required")
	}
	lib, err := library.Open(root)
	if err != nil {
		log.Fatal(err)
	}
	if lib.RunningElsewhere() {
		log.Fatal("Ark is open on this library; close it first")
	}
	srv, err := server.New(lib)
	if err != nil {
		log.Fatal(err)
	}
	return lib, srv
}

// updateCmd checks for newer content and, with --yes, installs it.
func updateCmd(args []string) {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	root := fs.String("root", "", "library root")
	yes := fs.Bool("yes", false, "install every update found")
	fs.Parse(args)
	_, srv := openForCLI(*root)
	defer srv.Lib.Close()
	items, err := srv.CheckUpdates(context.Background())
	if err != nil {
		fmt.Println("warning:", err)
	}
	if len(items) == 0 {
		fmt.Println("everything is up to date")
		return
	}
	var ids []string
	for _, u := range items {
		fmt.Printf("%-40s %s -> %s  %.1f GB from %s\n", u.Title, u.From, u.To, float64(u.Size)/1e9, u.Source)
		ids = append(ids, u.ID)
	}
	if !*yes {
		fmt.Println("run again with --yes to install these")
		return
	}
	srv.ApplyUpdates(ids)
	waitForJobs(srv)
	fmt.Println("all done")
}

// checkCmd verifies a library.
func checkCmd(args []string) {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	root := fs.String("root", "", "library root")
	full := fs.Bool("full", false, "read every byte and compare checksums")
	fs.Parse(args)
	lib, _ := openForCLI(*root)
	rep := lib.QuickCheck()
	if *full {
		var err error
		if rep, err = lib.FullCheck(context.Background(), time.Now(), func(int64, int64, string) {}); err != nil {
			log.Fatal(err)
		}
	}
	lib.SaveHealth(rep)
	if err := lib.Close(); err != nil {
		log.Fatal(err)
	}
	for _, p := range rep.Problems {
		fmt.Printf("%-10s %s (%s)\n", p.Kind, p.Path, p.Title)
	}
	fmt.Printf("%d items, %.1f GB, %d problems\n", rep.Items, float64(rep.Bytes)/1e9, len(rep.Problems))
	if len(rep.Problems) > 0 {
		os.Exit(1)
	}
}

func keygenCmd(args []string) {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	out := fs.String("out", "", "where to write the private signing key (keep it secret and out of the repo)")
	fs.Parse(args)
	if *out == "" {
		log.Fatal("--out is required")
	}
	pub, err := update.Keygen(*out)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(pub)
}

func releaseCmd(args []string) {
	fs := flag.NewFlagSet("release", flag.ExitOnError)
	app := fs.String("app", "dist/Ark.app", "built app")
	key := fs.String("key", "", "private signing key")
	out := fs.String("out", "dist/release", "output folder")
	notes := fs.String("notes", "", "release notes")
	fs.Parse(args)
	if *key == "" {
		log.Fatal("--key is required")
	}
	if err := update.BuildRelease(*app, *key, *out, server.Version, *notes); err != nil {
		log.Fatal(err)
	}
	fmt.Println("wrote", *out)
}
