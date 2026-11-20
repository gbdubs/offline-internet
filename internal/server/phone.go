package server

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

// tetherLoop opens Ark only on the private link to a phone connected by cable.
// Ark never listens on Wi-Fi or other networks.
func (s *Server) tetherLoop() {
	for {
		s.syncTether()
		time.Sleep(3 * time.Second)
	}
}

func (s *Server) syncTether() {
	want := map[string]bool{}
	st := s.Lib.Settings()
	if st.Tether {
		for _, d := range sysinfo.TetherLinks() {
			want[d.IP] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ip, srv := range s.tether {
		if !want[ip] {
			srv.Close()
			delete(s.tether, ip)
		}
	}
	for ip := range want {
		if s.tether[ip] != nil {
			continue
		}
		l, err := net.Listen("tcp", net.JoinHostPort(ip, fmt.Sprint(phonePort)))
		if err != nil {
			log.Printf("phone link %s: %v", ip, err)
			continue
		}
		srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 30 * time.Second}
		s.tether[ip] = srv
		go srv.Serve(l)
	}
}

func (s *Server) stopTether() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ip, srv := range s.tether {
		srv.Close()
		delete(s.tether, ip)
	}
}

func androidAPK() (string, int64) {
	p := library.BundledFile("android", "Kiwix-Android.apk")
	if p == "" {
		return "", 0
	}
	fi, err := os.Stat(p)
	if err != nil {
		return "", 0
	}
	return p, fi.Size()
}

func (s *Server) phoneInfo() map[string]any {
	links := []map[string]string{}
	for _, d := range sysinfo.TetherLinks() {
		links = append(links, map[string]string{"name": d.Name, "ip": d.IP, "url": fmt.Sprintf("http://%s:%d/", d.IP, phonePort)})
	}
	_, size := androidAPK()
	files := []map[string]any{}
	for _, b := range s.Kiwix.Books() {
		if strings.HasPrefix(b.Name, "maps_") { // Kiwix for Android can't show these maps well
			continue
		}
		if fi, err := os.Stat(s.Lib.Path("content", "zim", b.File)); err == nil {
			files = append(files, map[string]any{"title": b.Title, "file": b.File, "size": fi.Size(), "category": b.Category, "link": "/phone/file/" + url.PathEscape(b.File)})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i]["title"].(string) < files[j]["title"].(string) })
	return map[string]any{"enabled": s.Lib.Settings().Tether, "links": links, "apkSize": size, "files": files}
}

// servePhoneFile lets a phone connected by cable save a whole collection.
func (s *Server) servePhoneFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	for _, b := range s.Kiwix.Books() {
		if b.File == name {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
			http.ServeFile(w, r, s.Lib.Path("content", "zim", name))
			return
		}
	}
	http.NotFound(w, r)
}

func (s *Server) apiPhone(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.phoneInfo(), nil
}

func (s *Server) apiPhoneSet(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ Enabled bool }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := s.Lib.UpdateSettings(func(st *library.Settings) { st.Tether = req.Enabled }); err != nil {
		return nil, err
	}
	s.syncTether()
	return s.phoneInfo(), nil
}

func (s *Server) serveAPK(w http.ResponseWriter, r *http.Request) {
	p, _ := androidAPK()
	if p == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="Kiwix-Android.apk"`)
	http.ServeFile(w, r, p)
}
