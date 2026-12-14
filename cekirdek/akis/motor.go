// Package akis: torrenti cihazda indirir ve oynatıcıya HTTP ile (aralık isteği destekli) verir.
package akis

import (
	"context"
	"errors"
	"io"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"
)

// Settings: kullanıcının ayarları. 0 = sınırsız.
type Settings struct {
	UploadKbps int `json:"uploadKbps"` // yükleme sınırı (kilobit/sn)
	CacheMB    int `json:"cacheMB"`    // önbellek tavanı; aşılınca en eski torrentler silinir
}

var DefaultSettings = Settings{UploadKbps: 2000, CacheMB: 20_000}

// Engine: tek torrent istemcisi; torrentler infohash ile tutulur.
type Engine struct {
	dir    string
	client *torrent.Client
	up     *rate.Limiter // indirme sınırlayıcısı verilmez: anacrolix'te eş aramasını durduruyor (ölçüldü)

	mu       sync.Mutex
	settings Settings
	items    map[string]*item
	reqLog   []string // oynatıcının son istekleri (tanılama)
}

type item struct {
	t        *torrent.Torrent
	lastUsed time.Time
	readers  int
	// hız ölçümü
	prevAt         time.Time
	prevDown, prevUp int64
	downBps, upBps float64
	// eş besleme (besle.go)
	trackers []string
	swarm    map[string]*swarmPeer
	feeding  bool
}

const workDir = "torrent"

// configHook: ölçüm testlerinde ayarları denemek için.
var configHook func(*torrent.ClientConfig)

func New(dataDir string, s Settings) (*Engine, error) {
	dir := filepath.Join(dataDir, workDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	e := &Engine{dir: dir, items: map[string]*item{}, up: rate.NewLimiter(rate.Inf, 0)}
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dir
	cfg.DefaultStorage = storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   dir,
		TorrentDirMaker: func(base string, _ *metainfo.Info, ih metainfo.Hash) string { return filepath.Join(base, ih.HexString()) },
		PieceCompletion: storage.NewMapPieceCompletion(),
		// mmap dosyanın tamamını belleğe eşler; iOS bir uygulamaya 19 GB'lık eşleme vermiyor,
		// okuma hata verip VLC'ye boş yanıt gidiyordu (4K filmlerde). Klasik okuma/yazma kullanılır.
		DisableMmap: true,
		Logger:      slog.New(e.logHandler()),
	})
	cfg.Slogger = slog.New(e.logHandler())
	cfg.ListenPort = 0
	cfg.Seed = false
	cfg.UploadRateLimiter = e.up
	cfg.EstablishedConnsPerTorrent = 80
	// Aynı anda daha çok eş denenir; ev kullanıcıları yavaş cevap verdiği için zaman aşımı kısa tutulmaz.
	// Bağlanamayan eşler kütüphanede silinir; besle.go onları aralıklarla yeniden dener.
	cfg.HalfOpenConnsPerTorrent = 80
	cfg.TotalHalfOpenConns = 160
	cfg.DialRateLimiter = rate.NewLimiter(30, 30)
	cfg.MinDialTimeout = 4 * time.Second
	// UPnP: CGNAT arkasında işe yaramaz; iOS'ta da "yerel ağ" izni sorduruyor.
	cfg.NoDefaultPortForwarding = true
	if configHook != nil {
		configHook(cfg)
	}
	cl, err := torrent.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	e.client = cl
	e.Apply(s)
	// önceki açılışlardan kalan yarım dosyalar: hangi parçaların tamam olduğu bilinmediği için silinir
	ents, _ := os.ReadDir(dir)
	for _, d := range ents {
		os.RemoveAll(filepath.Join(dir, d.Name()))
	}
	go e.housekeeping()
	return e, nil
}

func (e *Engine) Close() { e.client.Close() }

func (e *Engine) Apply(s Settings) {
	e.mu.Lock()
	e.settings = s
	e.mu.Unlock()
	setLimit(e.up, s.UploadKbps)
}

func (e *Engine) Settings() Settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settings
}

func setLimit(l *rate.Limiter, kbps int) {
	if kbps <= 0 {
		l.SetLimit(rate.Inf)
		return
	}
	bps := float64(kbps) * 1000 / 8
	l.SetLimit(rate.Limit(bps))
	l.SetBurst(int(math.Max(bps/4, 256<<10)))
}

// Add: torrenti açar (zaten açıksa aynısını verir) ve dosya listesi gelene kadar bekler.
func (e *Engine) Add(ctx context.Context, hash string, trackers []string) (*torrent.Torrent, error) {
	var h metainfo.Hash
	if err := h.FromHexString(strings.ToLower(hash)); err != nil {
		return nil, fmt.Errorf("geçersiz infohash: %w", err)
	}
	t, _ := e.client.AddTorrentInfoHash(h)
	trackers = append(append([]string{}, trackers...), defaultTrackers...)
	tiers := make([][]string, 0, len(trackers))
	for _, tr := range trackers {
		tiers = append(tiers, []string{tr})
	}
	t.AddTrackers(tiers)
	e.mu.Lock()
	it := e.items[h.HexString()]
	if it == nil {
		it = &item{t: t, swarm: map[string]*swarmPeer{}}
		e.items[h.HexString()] = it
	}
	it.trackers = mergeTrackers(it.trackers, trackers)
	it.lastUsed = time.Now()
	if !it.feeding {
		it.feeding = true
		go e.feed(it)
	}
	e.mu.Unlock()
	select {
	case <-t.GotInfo():
		return t, nil
	case <-ctx.Done():
		return nil, errors.New("torrent bilgisi gelmedi (eş bulunamadı)")
	}
}

var videoExt = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true, ".webm": true, ".ts": true, ".m2ts": true, ".wmv": true, ".flv": true, ".mpg": true, ".mpeg": true}

// PickFile: fileIdx verildiyse o; yoksa adı tutan; o da yoksa en büyük video dosyası.
func PickFile(t *torrent.Torrent, idx int, name string) (*torrent.File, error) {
	files := t.Files()
	if idx >= 0 && idx < len(files) {
		return files[idx], nil
	}
	if name != "" {
		for _, f := range files {
			if path.Base(f.DisplayPath()) == name {
				return f, nil
			}
		}
	}
	var best *torrent.File
	for _, f := range files {
		if videoExt[strings.ToLower(path.Ext(f.DisplayPath()))] && (best == nil || f.Length() > best.Length()) {
			best = f
		}
	}
	if best == nil {
		return nil, errors.New("torrentte video dosyası yok")
	}
	return best, nil
}

// ServeFile: dosyayı aralık istekleriyle verir. Okuma başı öne alınır, ileri sarınca oradan indirilir.
func (e *Engine) ServeFile(w http.ResponseWriter, r *http.Request, hash string, f *torrent.File) {
	e.use(hash, +1)
	defer e.use(hash, -1)
	cw := &countingWriter{ResponseWriter: w}
	w = cw
	start := time.Now()
	defer func() {
		e.logRequest(fmt.Sprintf("%s %s %s → %d, %.1f MB, %.1f sn, %v", start.Format("15:04:05"), hash[:8],
			cmpOr(r.Header.Get("Range"), "tamamı"), cw.code, float64(cw.n)/1e6, time.Since(start).Seconds(), context.Cause(r.Context())))
	}()
	tr := f.NewReader()
	defer tr.Close()
	rd := &errReader{Reader: tr}
	defer func() {
		if rd.err != nil {
			e.logRequest("  okuma hatası: " + rd.err.Error())
		}
	}()
	rd.SetContext(r.Context())
	rd.SetResponsive()
	ra := f.Length() / 200
	rd.SetReadahead(min(max(ra, 8<<20), 64<<20))
	w.Header().Set("content-type", mimeOf(f.DisplayPath()))
	http.ServeContent(w, r, path.Base(f.DisplayPath()), time.Time{}, rd)
}

// errReader: http.ServeContent okuma hatasını yutar; tanılama için saklanır.
type errReader struct {
	torrent.Reader
	err error
}

func (r *errReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// logHandler: torrent kütüphanesinin uyarı ve hatalarını tanılama günlüğüne yazar.
func (e *Engine) logHandler() slog.Handler { return &ringHandler{e: e} }

type ringHandler struct {
	e     *Engine
	attrs []slog.Attr
}

func (h *ringHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }
func (h *ringHandler) Handle(_ context.Context, r slog.Record) error {
	if strings.Contains(r.Message, "could not find offer") { // webtorrent gürültüsü
		return nil
	}
	var b strings.Builder
	b.WriteString(r.Time.Format("15:04:05 ") + r.Level.String() + " " + r.Message)
	for _, a := range h.attrs {
		b.WriteString(" " + a.String())
	}
	r.Attrs(func(a slog.Attr) bool { b.WriteString(" " + a.String()); return true })
	s := b.String()
	if len(s) > 300 {
		s = s[:300]
	}
	h.e.logRequest("  " + s)
	return nil
}
func (h *ringHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &ringHandler{e: h.e, attrs: append(append([]slog.Attr{}, h.attrs...), as...)}
}
func (h *ringHandler) WithGroup(string) slog.Handler { return h }

type countingWriter struct {
	http.ResponseWriter
	n    int64
	code int
}

func (c *countingWriter) WriteHeader(code int) { c.code = code; c.ResponseWriter.WriteHeader(code) }
func (c *countingWriter) Write(b []byte) (int, error) {
	if c.code == 0 {
		c.code = 200
	}
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (e *Engine) logRequest(s string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reqLog = append(e.reqLog, s)
	if len(e.reqLog) > 80 {
		e.reqLog = e.reqLog[len(e.reqLog)-80:]
	}
}

func mimeOf(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".avi":
		return "video/x-msvideo"
	}
	return "application/octet-stream"
}

func (e *Engine) use(hash string, d int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if it := e.items[strings.ToLower(hash)]; it != nil {
		it.readers += d
		it.lastUsed = time.Now()
	}
}

// Stat: oynatıcının üstünde gösterilen durum.
type Stat struct {
	Hash      string  `json:"hash"`
	Name      string  `json:"name"`
	Peers     int     `json:"peers"`
	Seeders   int     `json:"seeders"`
	Known     int     `json:"known"` // hatırlanan eş adresleri
	DownBps   float64 `json:"downBps"`
	UpBps     float64 `json:"upBps"`
	Completed int64   `json:"completed"`
	Length    int64   `json:"length"`
}

func (e *Engine) Stats() []Stat {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	out := []Stat{}
	for h, it := range e.items {
		s := it.t.Stats()
		down, up := s.BytesReadData.Int64(), s.BytesWrittenData.Int64()
		if !it.prevAt.IsZero() {
			dt := now.Sub(it.prevAt).Seconds()
			if dt > 0.5 {
				it.downBps, it.upBps = float64(down-it.prevDown)*8/dt, float64(up-it.prevUp)*8/dt
				it.prevAt, it.prevDown, it.prevUp = now, down, up
			}
		} else {
			it.prevAt, it.prevDown, it.prevUp = now, down, up
		}
		st := Stat{Hash: h, Peers: s.ActivePeers, Seeders: s.ConnectedSeeders, Known: len(it.swarm), DownBps: it.downBps, UpBps: it.upBps}
		if it.t.Info() != nil {
			st.Name, st.Completed, st.Length = it.t.Name(), it.t.BytesCompleted(), it.t.Length()
		}
		out = append(out, st)
	}
	return out
}

// housekeeping: 15 dk kullanılmayan torrenti kapatır (eş bağlantıları ve yükleme biter);
// önbellek tavanı aşılırsa en eski kapalı torrentin dosyalarını siler.
func (e *Engine) housekeeping() {
	for range time.Tick(time.Minute) {
		e.sweep(time.Now())
	}
}

func (e *Engine) sweep(now time.Time) {
	e.mu.Lock()
	for h, it := range e.items {
		if it.readers == 0 && now.Sub(it.lastUsed) > 15*time.Minute {
			it.t.Drop()
			delete(e.items, h)
		}
	}
	limit := int64(e.settings.CacheMB) << 20
	open := map[string]bool{}
	for h := range e.items {
		open[h] = true
	}
	e.mu.Unlock()
	if limit <= 0 {
		return
	}
	type dirInfo struct {
		name string
		size int64
		mod  time.Time
	}
	var dirs []dirInfo
	var total int64
	ents, _ := os.ReadDir(e.dir)
	for _, d := range ents {
		var size int64
		var mod time.Time
		filepath.WalkDir(filepath.Join(e.dir, d.Name()), func(_ string, x fs.DirEntry, err error) error {
			if err == nil && !x.IsDir() {
				if i, err := x.Info(); err == nil {
					size += i.Size()
					if i.ModTime().After(mod) {
						mod = i.ModTime()
					}
				}
			}
			return nil
		})
		total += size
		dirs = append(dirs, dirInfo{d.Name(), size, mod})
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].mod.Before(dirs[j].mod) })
	for _, d := range dirs {
		if total <= limit {
			break
		}
		if open[d.name] {
			continue
		}
		os.RemoveAll(filepath.Join(e.dir, d.name))
		total -= d.size
	}
}

// Eklenti tracker vermezse kullanılan herkese açık tracker'lar.
var defaultTrackers = []string{
	"udp://tracker.opentrackr.org:1337/announce",
	"udp://open.stealth.si:80/announce",
	"udp://tracker.torrent.eu.org:451/announce",
	"udp://exodus.desync.com:6969/announce",
	"udp://open.demonii.com:1337/announce",
	"udp://tracker.openbittorrent.com:6969/announce",
	"wss://tracker.openwebtorrent.com",
	"wss://tracker.btorrent.xyz",
}
