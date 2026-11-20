// Command ragkit is a development helper for building and checking the
// retrieval evaluation set (eval/rag). It talks to a running Ark.
//
//	ragkit find  [-n 10] <words>            name search
//	ragkit text  [-n 10] [-in src] <words>  full-text search
//	ragkit read  <link> [from [to]]         an article as numbered text lines
//	                                        (200 lines; a PDF link's #page=N starts there)
//	ragkit grep  <link> <regexp>            matching lines of an article
//	ragkit docs  [words]                    PDF manuals (also those inside archives) by title
//	ragkit book  <gutenberg index link>     the link of the whole book's text
//	ragkit verify <scenario.json>...        check that every quote is in its source
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gbdubs/offline-internet/internal/kiwix"
)

var (
	base      = env("ARK_URL", "http://127.0.0.1:7878")
	pdfDir    = env("RAGKIT_PDF_TEXT", ".context/rag-eval/pdf-text")
	zimgitTSV = env("RAGKIT_ZIMGIT_INDEX", ".context/rag-eval/zimgit-index.tsv")
)

// pageOf returns N from a link ending in #page=N, or 0.
func pageOf(link string) int {
	i := strings.Index(link, "#page=")
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(link[i+6:])
	return n
}

// pageText returns the text of page n of an extracted PDF (between its
// "[page n]" marker and the next), or "" if there is no such page.
func pageText(t string, n int) string {
	i := strings.Index(t, fmt.Sprintf("[page %d]\n", n))
	if i < 0 {
		return ""
	}
	t = t[i:]
	if j := strings.Index(t, fmt.Sprintf("[page %d]\n", n+1)); j >= 0 {
		t = t[:j]
	}
	return t
}

// pageMarker matches the page markers in extracted PDF text.
var pageMarker = regexp.MustCompile(`(?m)^\f?\[page (\d+)\]$`)

// findPage returns the page of an extracted PDF whose text holds the
// normalized quote q, or 0.
func findPage(t, q string) int {
	locs := pageMarker.FindAllStringSubmatchIndex(t, -1)
	for k, l := range locs {
		end := len(t)
		if k+1 < len(locs) {
			end = locs[k+1][0]
		}
		if strings.Contains(norm(t[l[0]:end]), q) {
			n, _ := strconv.Atoi(t[l[2]:l[3]])
			return n
		}
	}
	return 0
}

type doc struct{ title, link, path string }

// docs lists the extracted PDFs with their library links and titles.
func docs() []doc {
	titles := map[string]string{}
	if f, err := os.Open(zimgitTSV); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			c := strings.Split(sc.Text(), "\t")
			if len(c) >= 5 && c[0] != "zim" {
				titles[c[0]+"/"+c[1]] = c[2]
			}
		}
		f.Close()
	}
	var out []doc
	filepath.WalkDir(pdfDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".pdf.txt") {
			return nil
		}
		rel, _ := filepath.Rel(pdfDir, p)
		rel = strings.TrimSuffix(filepath.ToSlash(rel), ".txt")
		var dc doc
		if r, ok := strings.CutPrefix(rel, "zim/"); ok { // a PDF inside an archive
			zim, file, _ := strings.Cut(r, "/")
			dc = doc{titles[zim+"/"+strings.TrimPrefix(file, "files/")], "/kiwix/content/" + r, p}
			if dc.title == "" {
				dc.title = zim + ": " + file
			}
		} else {
			dc = doc{strings.TrimSuffix(filepath.Base(rel), ".pdf"), "/files/docs/" + rel, p}
		}
		out = append(out, dc)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].link < out[j].link })
	return out
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func get(path string) ([]byte, error) {
	resp, err := http.Get(base + path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != 200 {
		err = fmt.Errorf("%s: %s", path, resp.Status)
	}
	return b, err
}

// Text returns the plain text of a library link: an archive page, or a
// document whose text was extracted beforehand (pages marked "[page N]").
func Text(link string) (string, error) {
	if i := strings.IndexByte(link, '#'); i >= 0 {
		link = link[:i]
	}
	if rest, ok := strings.CutPrefix(link, "/files/"); ok {
		rest, _ = url.PathUnescape(rest)
		b, err := os.ReadFile(filepath.Join(pdfDir, strings.TrimPrefix(rest, "docs/")+".txt"))
		return string(b), err
	}
	if !strings.HasPrefix(link, "/kiwix/content/") {
		return "", fmt.Errorf("not a library link: %s", link)
	}
	if strings.HasSuffix(strings.ToLower(link), ".pdf") { // a document inside an archive
		rest, _ := url.PathUnescape(strings.TrimPrefix(link, "/kiwix/content/"))
		b, err := os.ReadFile(filepath.Join(pdfDir, "zim", rest+".txt"))
		return string(b), err
	}
	b, err := get(link)
	if err != nil {
		return "", err
	}
	_, text := kiwix.HTMLToText(b)
	return text, nil
}

// norm folds text for quote matching: lower case, letters and digits only.
func norm(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func search(kind string, n int, in, q string) error {
	v := url.Values{"q": {q}, "limit": {strconv.Itoa(n)}}
	if in != "" {
		v.Set("q", q+" in:"+in)
	}
	b, err := get("/api/find" + kind + "?" + v.Encode())
	if err != nil {
		return err
	}
	var out struct {
		Response struct{ Results []map[string]any } `json:"response"`
		Results  []map[string]any                   `json:"results"`
		Total    int                                `json:"total"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	res := append(out.Response.Results, out.Results...)
	for _, r := range res {
		snip, _ := r["snippet"].(string)
		if len(snip) > 220 {
			snip = snip[:220]
		}
		fmt.Printf("%v\n    %v  [%v]\n", r["title"], r["link"], r["source"])
		if snip != "" {
			fmt.Printf("    %s\n", snip)
		}
	}
	fmt.Printf("(%d shown)\n", len(res))
	return nil
}

type scenario struct {
	ID    string `json:"id"`
	Needs []struct {
		ID       string `json:"id"`
		Question string `json:"question"`
		Weight   int    `json:"weight"`
	} `json:"needs"`
	Relevant []struct {
		Link  string   `json:"link"`
		Quote string   `json:"quote"`
		Grade int      `json:"grade"`
		Needs []string `json:"needs"`
	} `json:"relevant"`
	Gaps []struct {
		Need string `json:"need"`
		Note string `json:"note"`
	} `json:"gaps"`
}

func verify(files []string) int {
	bad := 0
	cache := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		var s scenario
		if err == nil {
			err = json.Unmarshal(b, &s)
		}
		if err != nil {
			fmt.Printf("%s: %v\n", f, err)
			bad++
			continue
		}
		needs := map[string]bool{}
		for _, n := range s.Needs {
			needs[n.ID] = true
		}
		if s.ID == "" || len(s.Needs) == 0 {
			fmt.Printf("%s: missing id or needs\n", f)
			bad++
		}
		for _, n := range s.Needs {
			if n.Weight < 1 || n.Weight > 3 {
				fmt.Printf("%s: need %s: weight must be 1, 2 or 3\n", f, n.ID)
				bad++
			}
		}
		served, gapped, seen := map[string]bool{}, map[string]bool{}, map[string]int{}
		for _, g := range s.Gaps {
			if !needs[g.Need] {
				fmt.Printf("%s: gap: unknown need %q\n", f, g.Need)
				bad++
			}
			gapped[g.Need] = true
		}
		for i, r := range s.Relevant {
			link := r.Link
			if j := strings.IndexByte(link, '#'); j >= 0 {
				link = link[:j]
			}
			raw, ok := cache[link]
			if !ok {
				var err error
				if raw, err = Text(link); err != nil {
					fmt.Printf("%s: relevant[%d]: %v\n", f, i, err)
					bad++
					continue
				}
				cache[link] = raw
			}
			q := norm(r.Quote)
			if j, dup := seen[r.Link+"\x00"+q]; dup {
				fmt.Printf("%s: relevant[%d]: same quote as relevant[%d]\n", f, i, j)
				bad++
			}
			seen[r.Link+"\x00"+q] = i
			isPDF := strings.HasSuffix(link, ".pdf") || strings.Contains(link, ".pdf")
			switch {
			case len(q) < 40:
				fmt.Printf("%s: relevant[%d]: quote too short\n", f, i)
				bad++
			case len([]rune(r.Quote)) > 450:
				fmt.Printf("%s: relevant[%d]: quote longer than 400 characters\n", f, i)
				bad++
			case !strings.Contains(norm(raw), q):
				fmt.Printf("%s: relevant[%d]: quote not found in %s: %.70q\n", f, i, link, r.Quote)
				bad++
			case isPDF && pageOf(r.Link) == 0:
				fmt.Printf("%s: relevant[%d]: PDF link needs #page=N (quote is on page %d)\n", f, i, findPage(raw, q))
				bad++
			case isPDF:
				p := pageOf(r.Link)
				if !strings.Contains(norm(pageText(raw, p)+pageText(raw, p+1)), q) {
					fmt.Printf("%s: relevant[%d]: quote is not on page %d (found on page %d)\n", f, i, p, findPage(raw, q))
					bad++
				}
			}
			if r.Grade >= 2 {
				for _, n := range r.Needs {
					served[n] = true
				}
			}
			if r.Grade < 1 || r.Grade > 3 {
				fmt.Printf("%s: relevant[%d]: grade must be 1, 2 or 3\n", f, i)
				bad++
			}
			for _, n := range r.Needs {
				if !needs[n] {
					fmt.Printf("%s: relevant[%d]: unknown need %q\n", f, i, n)
					bad++
				}
			}
			if len(r.Needs) == 0 {
				fmt.Printf("%s: relevant[%d]: no needs listed\n", f, i)
				bad++
			}
		}
		for _, n := range s.Needs {
			if !served[n.ID] && !gapped[n.ID] {
				fmt.Printf("%s: need %s has no grade 2 or 3 passage and no gap entry\n", f, n.ID)
				bad++
			}
		}
	}
	fmt.Printf("%d file(s), %d problem(s)\n", len(files), bad)
	return bad
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ragkit find|text|read|grep|docs|verify ...")
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	n := fs.Int("n", 10, "results")
	in := fs.String("in", "", "limit to a source or topic")
	fs.Parse(os.Args[2:])
	args := fs.Args()
	var err error
	switch cmd {
	case "find":
		err = search("", *n, *in, strings.Join(args, " "))
	case "text":
		err = search("/text", *n, *in, strings.Join(args, " "))
	case "read", "grep":
		if len(args) < 1 || cmd == "grep" && len(args) < 2 {
			err = fmt.Errorf("usage: ragkit %s <link> ...", cmd)
			break
		}
		var t string
		if t, err = Text(args[0]); err != nil {
			break
		}
		lines := strings.Split(t, "\n")
		// page[i] is the PDF page line i is on (0 for archive pages).
		page, cur := make([]int, len(lines)), 0
		for i, l := range lines {
			if m := pageMarker.FindStringSubmatch(l); m != nil {
				cur, _ = strconv.Atoi(m[1])
			}
			page[i] = cur
		}
		if cmd == "grep" {
			var re *regexp.Regexp
			if re, err = regexp.Compile("(?i)" + args[1]); err != nil {
				break
			}
			for i, l := range lines {
				if re.MatchString(l) {
					if page[i] > 0 {
						fmt.Printf("%d [page %d]: %s\n", i+1, page[i], l)
					} else {
						fmt.Printf("%d: %s\n", i+1, l)
					}
				}
			}
			break
		}
		from := 1
		if p := pageOf(args[0]); p > 0 {
			for i := range lines {
				if page[i] == p {
					from = i + 1
					break
				}
			}
		}
		to := from + 199
		if len(args) > 1 {
			from, _ = strconv.Atoi(args[1])
			to = from + 199
		}
		if len(args) > 2 {
			to, _ = strconv.Atoi(args[2])
		}
		from, to = max(from, 1), min(to, len(lines))
		for i := from; i <= to; i++ {
			fmt.Printf("%d: %s\n", i, lines[i-1])
		}
		fmt.Printf("(lines %d-%d of %d)\n", from, to, len(lines))
	case "docs":
		q := strings.ToLower(strings.Join(args, " "))
		k := 0
		for _, d := range docs() {
			if q == "" || strings.Contains(strings.ToLower(d.title+" "+d.link), q) {
				fmt.Printf("%s\n    %s\n    text: %s\n", d.title, d.link, d.path)
				k++
			}
		}
		fmt.Printf("(%d documents)\n", k)
	case "book":
		// A Gutenberg search hit is a summary page (…/index/book_N); the
		// whole book is one HTML page whose name is in books/N.json.
		for _, a := range args {
			m := regexp.MustCompile(`^/kiwix/content/([^/]+)/index/book_(\d+)`).FindStringSubmatch(a)
			if m == nil {
				fmt.Fprintf(os.Stderr, "%s: not a Gutenberg book link (…/index/book_N)\n", a)
				continue
			}
			b, e := get("/kiwix/content/" + m[1] + "/books/" + m[2] + ".json")
			var bk struct {
				Title   string
				Formats []struct{ Format, Path string }
			}
			if e == nil {
				e = json.Unmarshal(b, &bk)
			}
			if e != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", a, e)
				continue
			}
			for _, f := range bk.Formats {
				if f.Format == "html" && f.Path != "" {
					fmt.Printf("%s\n    /kiwix/content/%s/%s\n", bk.Title, m[1], (&url.URL{Path: f.Path}).EscapedPath())
				}
			}
		}
	case "verify":
		if verify(args) > 0 {
			os.Exit(1)
		}
	default:
		err = fmt.Errorf("unknown command %s", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
