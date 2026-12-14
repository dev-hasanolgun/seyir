package akis

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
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
	// kalanı da indir: hiçbir parça bozuk sayılmamalı (iPad'de 8 parçanın 3'ü "bozuk" çıktı, eşler engellendi)
	tt.DownloadAll()
	select {
	case <-tt.Complete().On():
	case <-time.After(30 * time.Second):
		t.Fatal("tamamlanmadı")
	}
	ts := tt.Stats()
	if bad := ts.PiecesHashedBad.Int64(); bad != 0 {
		t.Fatalf("%d parça bozuk sayıldı (iyi %d)", bad, ts.PiecesHashedGood.Int64())
	}
	t.Logf("tamamı indi, %d parça iyi, 0 bozuk", ts.PiecesHashedGood.Int64())
}

// İlk denemede ulaşılamayan eş (iPad'de 350 adresin 339'u böyleydi) silinip unutulmamalı:
// sonradan ulaşılır olunca yeniden denenip bağlanılmalı.
func TestUlasilamayanEsYenidenDenenir(t *testing.T) {
	feedEvery, retryAfter = 500*time.Millisecond, 2*time.Second
	defer func() { feedEvery, retryAfter = 10*time.Second, 30*time.Second }()

	src := t.TempDir()
	data := make([]byte, 2<<20)
	rand.Read(data)
	os.WriteFile(filepath.Join(src, "film.mkv"), data, 0o644)
	info := metainfo.Info{PieceLength: 256 << 10}
	info.BuildFromFilePath(filepath.Join(src, "film.mkv"))
	ib, _ := bencode.Marshal(info)
	mi := metainfo.MetaInfo{InfoBytes: ib}

	// önce boş bir port bul: eş orada olacak ama henüz dinlemiyor
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	e, _ := New(t.TempDir(), DefaultSettings)
	defer e.Close()
	h := mi.HashInfoBytes()
	lt, _ := e.client.AddTorrentInfoHash(h)
	lt.AddPeers([]torrent.PeerInfo{{Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}}})
	got := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		_, err := e.Add(ctx, h.HexString(), nil)
		got <- err
	}()
	time.Sleep(6 * time.Second) // ilk deneme başarısız olur, eş listeden düşer
	if n := len(lt.KnownSwarm()); n != 0 {
		t.Logf("not: kütüphane eşi hâlâ tutuyor (%d)", n)
	}

	sc := torrent.NewDefaultClientConfig()
	sc.DataDir = src
	sc.Seed = true
	sc.NoDHT = true
	sc.DisableTrackers = true
	sc.DisableIPv6 = true
	sc.DisableUTP = true
	sc.ListenHost = func(string) string { return "127.0.0.1" }
	sc.ListenPort = port
	seeder, err := torrent.NewClient(sc)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, _ := seeder.AddTorrent(&mi)
	st.VerifyData()
	start := time.Now()
	if err := <-got; err != nil {
		t.Fatalf("eş yeniden denenmedi: %v", err)
	}
	t.Logf("eş sonradan açıldı, %.1f sn içinde yeniden denenip bağlanıldı", time.Since(start).Seconds())
}
