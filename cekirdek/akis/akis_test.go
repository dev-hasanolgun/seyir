package akis

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"golang.org/x/time/rate"
)

// Büyük parçalı (4 MB) bir torrent yavaş bir kaynaktan gelirken, oynatıcı daha parça bitmeden
// baştan okumaya başlar; veri gelen kısımlar hemen ve doğru verilmeli (iPad'deki 4K film durumu).
func TestBuyukParcaliAkis(t *testing.T) {
	src := t.TempDir()
	data := make([]byte, 24<<20)
	rand.Read(data)
	name := "film.mkv"
	if err := os.WriteFile(filepath.Join(src, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 4 << 20}
	if err := info.BuildFromFilePath(filepath.Join(src, name)); err != nil {
		t.Fatal(err)
	}
	ib, _ := bencode.Marshal(info)
	mi := metainfo.MetaInfo{InfoBytes: ib}

	// kaynak: ~3 MB/sn yükler, parça 4 MB → ilk parça bitmeden okuma başlar
	sc := torrent.NewDefaultClientConfig()
	sc.DataDir = src
	sc.Seed = true
	sc.NoDHT = true
	sc.DisableTrackers = true
	sc.DisableIPv6 = true
	sc.ListenHost = func(string) string { return "127.0.0.1" }
	sc.UploadRateLimiter = rate.NewLimiter(3<<20, 256<<10)
	seeder, err := torrent.NewClient(sc)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, _ := seeder.AddTorrent(&mi)
	st.VerifyData()

	e, err := New(t.TempDir(), DefaultSettings)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	h := mi.HashInfoBytes()
	lt, _ := e.client.AddTorrentInfoHash(h)
	lt.AddPeers([]torrent.PeerInfo{{Addr: seeder.ListenAddrs()[0]}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tt, err := e.Add(ctx, h.HexString(), nil)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := PickFile(tt, -1, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.ServeFile(w, r, h.HexString(), f) }))
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Range", "bytes=0-")
	start := time.Now()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	first := make([]byte, 64<<10)
	if _, err := io.ReadFull(res.Body, first); err != nil {
		t.Fatalf("ilk 64 KB gelmedi: %v; günlük: %v", err, e.reqLog)
	}
	t.Logf("ilk 64 KB %.2f sn (parça 4 MB, kaynak 3 MB/sn)", time.Since(start).Seconds())
	rest, err := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	if err != nil {
		t.Fatalf("okuma: %v; günlük: %v", err, e.reqLog)
	}
	got := append(first, rest...)
	if !bytes.Equal(got, data[:len(got)]) {
		t.Fatal("gelen veri dosyayla aynı değil")
	}
	t.Logf("%.1f MB doğru geldi, %.1f sn", float64(len(got))/1e6, time.Since(start).Seconds())
}
