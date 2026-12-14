// Package sunucu: uygulamanın kendi içindeki HTTP API'si (yalnız 127.0.0.1, rastgele anahtarlı yol).
// SwiftUI ekranları ve VLC oynatıcı buna bağlanır.
package sunucu

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev-hasanolgun/seyir/cekirdek/akis"
	"github.com/dev-hasanolgun/seyir/cekirdek/stremio"
)

type Server struct {
	Base   string // http://127.0.0.1:PORT/ANAHTAR
	dir    string
	st     *stremio.Client
	engine *akis.Engine
	srv    *http.Server

	mu     sync.Mutex
	addons map[string]cached // authKey -> eklentiler (kısa süre önbellek)
}

type cached struct {
	at     time.Time
	addons []stremio.Addon
}

// Start: dataDir altında torrent önbelleği ve ayarlar tutulur.
func Start(dataDir string) (*Server, error) {
	s := &Server{dir: dataDir, st: stremio.NewClient(), addons: map[string]cached{}}
	eng, err := akis.New(dataDir, s.loadSettings())
	if err != nil {
		return nil, err
	}
	s.engine = eng
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	key := make([]byte, 16)
	rand.Read(key)
	prefix := "/" + hex.EncodeToString(key)
	s.Base = fmt.Sprintf("http://%s%s", ln.Addr(), prefix)
	mux := http.NewServeMux()
	s.routes(mux)
	s.srv = &http.Server{Handler: http.StripPrefix(prefix, mux), ReadHeaderTimeout: 10 * time.Second}
	go s.srv.Serve(ln)
	return s, nil
}

func (s *Server) Close() {
	s.srv.Close()
	s.engine.Close()
}

func (s *Server) routes(m *http.ServeMux) {
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	m.HandleFunc("POST /api/login", s.login)
	m.HandleFunc("POST /api/logout", s.logout)
	m.HandleFunc("GET /api/addons", s.withAddons(s.listAddons))
	m.HandleFunc("GET /api/home", s.withAddons(s.home))
	m.HandleFunc("GET /api/catalog", s.withAddons(s.catalog))
	m.HandleFunc("GET /api/search", s.withAddons(s.search))
	m.HandleFunc("GET /api/meta", s.withAddons(s.meta))
	m.HandleFunc("GET /api/streams", s.withAddons(s.streams))
	m.HandleFunc("GET /api/subtitles", s.withAddons(s.subtitles))
	m.HandleFunc("GET /api/library", s.library)
	m.HandleFunc("POST /api/progress", s.progress)
	m.HandleFunc("POST /api/library", s.setLibrary)
	m.HandleFunc("GET /api/stats", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.engine.Stats()) })
	m.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.engine.Settings()) })
	m.HandleFunc("PUT /api/settings", s.putSettings)
	m.HandleFunc("GET /api/debug", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"text": s.engine.Status()})
	})
	m.HandleFunc("POST /api/debug/probe", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.engine.Probe(r.Context()))
	})
	m.HandleFunc("GET /stream/{hash}/{idx}", s.stream)
}

// ---------- yardımcılar ----------

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("content-type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func authKey(r *http.Request) string { return r.Header.Get("x-auth-key") }

// withAddons: isteğin hesabındaki eklentileri getirir (2 dk önbellek; "?yenile=1" ile tazelenir).
func (s *Server) withAddons(h func(http.ResponseWriter, *http.Request, []stremio.Addon)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		k := authKey(r)
		if k == "" {
			fail(w, 401, "Stremio hesabına giriş yapılmamış")
			return
		}
		s.mu.Lock()
		c, ok := s.addons[k]
		s.mu.Unlock()
		if !ok || time.Since(c.at) > 2*time.Minute || r.URL.Query().Get("refresh") == "1" {
			list, err := s.st.Addons(r.Context(), k)
			if err != nil {
				var ae *stremio.APIError
				if errors.As(err, &ae) {
					fail(w, 401, "Stremio oturumu geçersiz: "+ae.Message)
				} else {
					fail(w, 502, "Stremio'ya ulaşılamadı: "+err.Error())
				}
				return
			}
			c = cached{time.Now(), list}
			s.mu.Lock()
			s.addons[k] = c
			s.mu.Unlock()
		}
		h(w, r, c.addons)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var b struct{ Email, Password string }
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Email == "" || b.Password == "" {
		fail(w, 400, "E-posta ve parola gerekli")
		return
	}
	ses, err := s.st.Login(r.Context(), b.Email, b.Password)
	if err != nil {
		var ae *stremio.APIError
		if errors.As(err, &ae) {
			fail(w, 401, ae.Message)
		} else {
			fail(w, 502, "Stremio'ya ulaşılamadı: "+err.Error())
		}
		return
	}
	writeJSON(w, ses)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.st.Logout(r.Context(), authKey(r))
	s.mu.Lock()
	delete(s.addons, authKey(r))
	s.mu.Unlock()
	writeJSON(w, map[string]bool{"ok": true})
}

type addonInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Logo        string `json:"logo,omitempty"`
	URL         string `json:"url"`
}

func (s *Server) listAddons(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	out := make([]addonInfo, 0, len(addons))
	for _, a := range addons {
		out = append(out, addonInfo{a.Manifest.ID, a.Manifest.Name, a.Manifest.Description, a.Manifest.Logo, a.TransportURL})
	}
	writeJSON(w, out)
}

// Row: ana sayfada ya da aramada bir katalog satırı.
type Row struct {
	Addon   string                `json:"addon"`
	AddonID string                `json:"addonId"`
	Type    string                `json:"type"`
	ID      string                `json:"id"`
	Name    string                `json:"name"`
	Genres  []string              `json:"genres,omitempty"`
	Items   []stremio.MetaPreview `json:"items"`
}

type catRef struct {
	a stremio.Addon
	c stremio.Catalog
}

func (s *Server) rows(ctx context.Context, refs []catRef, extra func(stremio.Catalog) [][2]string) []Row {
	out := make([]Row, len(refs))
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			items, err := s.st.Catalog(c, ref.a, ref.c.Type, ref.c.ID, extra(ref.c))
			if err != nil || len(items) == 0 {
				return
			}
			name := ref.c.Name
			if name == "" {
				name = ref.c.ID
			}
			var genres []string
			for _, e := range ref.c.Extra {
				if e.Name == "genre" {
					genres = e.Options
				}
			}
			out[i] = Row{ref.a.Manifest.Name, ref.a.Manifest.ID, ref.c.Type, ref.c.ID, name, genres, items}
		}()
	}
	wg.Wait()
	res := []Row{}
	for _, r := range out {
		if r.Items != nil {
			res = append(res, r)
		}
	}
	return res
}

func (s *Server) home(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	var refs []catRef
	for _, a := range addons {
		for _, c := range a.Manifest.Catalogs {
			if len(c.Required()) == 0 {
				refs = append(refs, catRef{a, c})
			}
		}
	}
	writeJSON(w, s.rows(r.Context(), refs, func(stremio.Catalog) [][2]string { return nil }))
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, []Row{})
		return
	}
	var refs []catRef
	for _, a := range addons {
		for _, c := range a.Manifest.Catalogs {
			if c.HasExtra("search") {
				only := true
				for _, req := range c.Required() {
					if req != "search" {
						only = false
					}
				}
				if only {
					refs = append(refs, catRef{a, c})
				}
			}
		}
	}
	writeJSON(w, s.rows(r.Context(), refs, func(stremio.Catalog) [][2]string { return [][2]string{{"search", q}} }))
}

// catalog: tek katalog, sayfa (skip) ve tür (genre) ile.
func (s *Server) catalog(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	q := r.URL.Query()
	for _, a := range addons {
		if a.Manifest.ID != q.Get("addon") {
			continue
		}
		var extra [][2]string
		if g := q.Get("genre"); g != "" {
			extra = append(extra, [2]string{"genre", g})
		}
		if sk := q.Get("skip"); sk != "" && sk != "0" {
			extra = append(extra, [2]string{"skip", sk})
		}
		items, err := s.st.Catalog(r.Context(), a, q.Get("type"), q.Get("id"), extra)
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, items)
		return
	}
	fail(w, 404, "Eklenti bulunamadı")
}

// meta: ayrıntıyı veren ilk eklentiden alır (genelde Cinemeta).
func (s *Server) meta(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	typ, id := r.URL.Query().Get("type"), r.URL.Query().Get("id")
	var last error = errors.New("bu içerik için ayrıntı veren eklenti yok")
	for _, a := range addons {
		if !a.Manifest.Supports("meta", typ, id) {
			continue
		}
		c, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		m, err := s.st.Meta(c, a, typ, id)
		cancel()
		if err == nil {
			sort.SliceStable(m.Videos, func(i, j int) bool {
				vi, vj := m.Videos[i], m.Videos[j]
				if vi.Season != vj.Season {
					return vi.Season < vj.Season
				}
				return vi.Episode < vj.Episode
			})
			writeJSON(w, m)
			return
		}
		last = err
	}
	fail(w, 404, last.Error())
}

// PlayStream: eklentinin kaynağı + oynatıcının açacağı adres.
type PlayStream struct {
	stremio.Stream
	Addon   string `json:"addon"`
	PlayURL string `json:"playUrl,omitempty"`
}

type StreamGroup struct {
	Addon   string       `json:"addon"`
	Error   string       `json:"error,omitempty"`
	Streams []PlayStream `json:"streams"`
}

func (s *Server) streams(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	typ, id := r.URL.Query().Get("type"), r.URL.Query().Get("id")
	var use []stremio.Addon
	for _, a := range addons {
		if a.Manifest.Supports("stream", typ, id) {
			use = append(use, a)
		}
	}
	res := stremio.Each(r.Context(), use, 25*time.Second, func(c context.Context, a stremio.Addon) ([]stremio.Stream, error) {
		return s.st.Streams(c, a, typ, id)
	})
	out := []StreamGroup{}
	for _, x := range res {
		g := StreamGroup{Addon: x.Addon.Manifest.Name, Streams: []PlayStream{}}
		if x.Err != nil {
			g.Error = x.Err.Error()
		}
		for _, st := range x.Value {
			if p := s.playURL(st); p != "" {
				g.Streams = append(g.Streams, PlayStream{st, x.Addon.Manifest.Name, p})
			}
		}
		out = append(out, g)
	}
	writeJSON(w, out)
}

func (s *Server) playURL(st stremio.Stream) string {
	switch {
	case st.InfoHash != "":
		idx := -1
		if st.FileIdx != nil {
			idx = *st.FileIdx
		}
		q := url.Values{}
		for _, t := range st.Trackers() {
			q.Add("tr", t)
		}
		if f := st.Filename(); f != "" {
			q.Set("f", f)
		}
		u := fmt.Sprintf("%s/stream/%s/%d", s.Base, strings.ToLower(st.InfoHash), idx)
		if len(q) > 0 {
			u += "?" + q.Encode()
		}
		return u
	case st.URL != "" && (strings.HasPrefix(st.URL, "http://") || strings.HasPrefix(st.URL, "https://")):
		return st.URL
	}
	return "" // YouTube ve dış bağlantılar oynatılmaz
}

func (s *Server) subtitles(w http.ResponseWriter, r *http.Request, addons []stremio.Addon) {
	q := r.URL.Query()
	typ, id := q.Get("type"), q.Get("id")
	var extra [][2]string
	for _, k := range []string{"videoHash", "videoSize", "filename"} {
		if v := q.Get(k); v != "" {
			extra = append(extra, [2]string{k, v})
		}
	}
	var use []stremio.Addon
	for _, a := range addons {
		if a.Manifest.Supports("subtitles", typ, id) {
			use = append(use, a)
		}
	}
	res := stremio.Each(r.Context(), use, 15*time.Second, func(c context.Context, a stremio.Addon) ([]stremio.Subtitle, error) {
		return s.st.Subtitles(c, a, typ, id, extra)
	})
	out := []stremio.Subtitle{}
	for _, x := range res {
		out = append(out, x.Value...)
	}
	writeJSON(w, out)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	idx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil {
		idx = -1
	}
	c, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	t, err := s.engine.Add(c, hash, r.URL.Query()["tr"])
	if err != nil {
		fail(w, 504, err.Error())
		return
	}
	f, err := akis.PickFile(t, idx, r.URL.Query().Get("f"))
	if err != nil {
		fail(w, 404, err.Error())
		return
	}
	s.engine.ServeFile(w, r, strings.ToLower(hash), f)
}

// ---------- ayarlar ----------

func (s *Server) settingsPath() string { return filepath.Join(s.dir, "ayarlar.json") }

func (s *Server) loadSettings() akis.Settings {
	st := akis.DefaultSettings
	if b, err := os.ReadFile(s.settingsPath()); err == nil {
		json.Unmarshal(b, &st)
	}
	return st
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var st akis.Settings
	if json.NewDecoder(r.Body).Decode(&st) != nil || st.UploadKbps < 0 || st.CacheMB < 0 {
		fail(w, 400, "Ayarlar geçersiz")
		return
	}
	b, _ := json.Marshal(st)
	if err := os.WriteFile(s.settingsPath(), b, 0o600); err != nil {
		fail(w, 500, err.Error())
		return
	}
	s.engine.Apply(st)
	writeJSON(w, st)
}
