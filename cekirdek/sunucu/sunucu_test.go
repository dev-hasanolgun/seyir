package sunucu

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dev-hasanolgun/seyir/cekirdek/stremio"
)

// sahte Stremio hesabı + iki eklenti (biri eski biçim manifest, biri yeni).
func sahte(t *testing.T) (api *httptest.Server, kayitlar *[]map[string]any) {
	t.Helper()
	esk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/catalog/movie/top.json":
			io.WriteString(w, `{"metas":[{"id":"tt1","type":"movie","name":"Bir","imdbRating":7.5},{"id":"tt2","type":"movie","name":"İki","imdbRating":"6.1"}]}`)
		case r.URL.Path == "/catalog/movie/top/search=yüzük efendisi.json" && strings.Contains(r.URL.RawPath+r.RequestURI, "y%C3%BCz%C3%BCk%20efendisi"):
			io.WriteString(w, `{"metas":[{"id":"tt3","type":"movie","name":"Yüzük"}]}`)
		case r.URL.Path == "/catalog/movie/top/genre=Dram&skip=100.json":
			io.WriteString(w, `{"metas":[{"id":"tt9","type":"movie","name":"Dram"}]}`)
		case r.URL.Path == "/meta/series/tt5.json":
			io.WriteString(w, `{"meta":{"id":"tt5","type":"series","name":"Dizi","videos":[{"id":"tt5:2:1","season":2,"episode":1},{"id":"tt5:1:2","season":"1","number":2,"name":"İkinci"},{"id":"tt5:1:1","season":1,"episode":1}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(esk.Close)
	tor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// gerçek Torrentio gibi: Go'nun varsayılan kimliğine 403
		if strings.HasPrefix(r.UserAgent(), "Go-http-client") {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/stream/series/tt5:1:1.json":
			io.WriteString(w, `{"streams":[{"name":"Torrentio\n1080p","title":"Dizi S01E01","infoHash":"08ADA5A7A6183AAE1E09D831DF6748D566095A10","fileIdx":3,"sources":["tracker:udp://t.example:1337/announce","dht:08ada5a7"],"behaviorHints":{"filename":"dizi.mkv"}},{"name":"YT","ytId":"abc"},{"name":"Doğrudan","url":"https://cdn.example/x.mp4"}]}`)
		case "/subtitles/series/tt5:1:1/videoSize=100.json":
			io.WriteString(w, `{"subtitles":[{"id":"1","url":"https://s.example/tr.srt","lang":"tur"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(tor.Close)
	var db []map[string]any
	api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		yaz := func(v any) { json.NewEncoder(w).Encode(map[string]any{"result": v}) }
		if r.URL.Path != "/api/login" && b["authKey"] != "anahtar" {
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "Session does not exist", "code": 1}})
			return
		}
		switch r.URL.Path {
		case "/api/login":
			if b["email"] != "a@b.c" {
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "User not found", "code": 2, "wrongEmail": true}})
				return
			}
			if b["password"] != "dogru" {
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "Wrong passphrase", "code": 2, "wrongPass": true}})
				return
			}
			yaz(map[string]any{"authKey": "anahtar", "user": map[string]any{"_id": "u1", "email": b["email"]}})
		case "/api/addonCollectionGet":
			yaz(map[string]any{"addons": []any{
				map[string]any{"transportUrl": esk.URL + "/manifest.json", "manifest": map[string]any{"id": "cinemeta", "name": "Cinemeta", "types": []string{"movie", "series"}, "idPrefixes": []string{"tt"},
					"resources": []any{"catalog", "meta"}, "catalogs": []any{
						map[string]any{"type": "movie", "id": "top", "name": "Popüler", "extra": []any{map[string]any{"name": "search"}, map[string]any{"name": "genre", "options": []string{"Dram"}}, map[string]any{"name": "skip"}}},
						map[string]any{"type": "movie", "id": "yalniz-arama", "extraRequired": []string{"search"}, "extraSupported": []string{"search"}},
					}}},
				map[string]any{"transportUrl": tor.URL + "/manifest.json", "manifest": map[string]any{"id": "torrentio", "name": "Torrentio", "types": []string{"movie", "series"},
					"resources": []any{map[string]any{"name": "stream", "types": []string{"movie", "series"}, "idPrefixes": []string{"tt"}}, map[string]any{"name": "subtitles", "types": []string{"series"}}}}},
				// bilgisayardaki Stremio'nun yerel eklentisi: iPad'de atlanmalı
				map[string]any{"transportUrl": "http://127.0.0.1:11470/local-addon/manifest.json", "manifest": map[string]any{"id": "local", "name": "Local Files", "types": []string{"movie", "series"},
					"resources": []any{"stream"}}},
			}})
		case "/api/datastoreGet":
			ids, _ := b["ids"].([]any)
			out := []map[string]any{}
			for _, m := range db {
				if len(ids) == 0 || m["_id"] == ids[0] {
					out = append(out, m)
				}
			}
			yaz(out)
		case "/api/datastorePut":
			for _, c := range b["changes"].([]any) {
				m := c.(map[string]any)
				yeni := true
				for i := range db {
					if db[i]["_id"] == m["_id"] {
						db[i], yeni = m, false
					}
				}
				if yeni {
					db = append(db, m)
				}
			}
			yaz(map[string]any{"success": true})
		case "/api/logout":
			yaz(map[string]any{"success": true})
		}
	}))
	t.Cleanup(api.Close)
	stremio.APIURL = api.URL + "/api/"
	return api, &db
}

func baslat(t *testing.T) *Server {
	s, err := Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func iste(t *testing.T, s *Server, yontem, yol, govde string, auth bool, out any) int {
	t.Helper()
	req, _ := http.NewRequest(yontem, s.Base+yol, strings.NewReader(govde))
	if auth {
		req.Header.Set("x-auth-key", "anahtar")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: %v", yontem, yol, err)
		}
	}
	return res.StatusCode
}

func TestGirisVeEklentiler(t *testing.T) {
	sahte(t)
	s := baslat(t)
	var hata map[string]string
	if k := iste(t, s, "POST", "/api/login", `{"email":"a@b.c","password":"yanlis"}`, false, &hata); k != 401 || hata["error"] != "Parola yanlış." {
		t.Fatal(k, hata)
	}
	if k := iste(t, s, "POST", "/api/login", `{"email":"x@b.c","password":"dogru"}`, false, &hata); k != 401 || hata["error"] != "Bu e-postayla bir Stremio hesabı bulunamadı: x@b.c" {
		t.Fatal(k, hata)
	}
	var ses stremio.Session
	// iPad klavyesinin büyüttüğü baş harf ve sondaki boşluk: küçük harfle yeniden denenir
	if k := iste(t, s, "POST", "/api/login", `{"email":" A@b.c ","password":"dogru"}`, false, &ses); k != 200 || ses.AuthKey != "anahtar" {
		t.Fatal(k, ses)
	}
	if k := iste(t, s, "GET", "/api/addons", "", false, nil); k != 401 {
		t.Fatal("girişsiz eklenti listesi verildi", k)
	}
	var ek []addonInfo
	iste(t, s, "GET", "/api/addons", "", true, &ek)
	if len(ek) != 2 || ek[0].Name != "Cinemeta" {
		t.Fatal(ek)
	}
	// anahtar dışarıdan bilinmeden API'ye girilemez
	res, _ := http.Get(strings.Replace(s.Base, s.Base[strings.LastIndex(s.Base, "/"):], "/yanlis", 1) + "/health")
	if res.StatusCode != 404 {
		t.Fatal("anahtarsız yol açık", res.StatusCode)
	}
}

func TestAnasayfaAramaKatalogMeta(t *testing.T) {
	sahte(t)
	s := baslat(t)
	var satir []Row
	iste(t, s, "GET", "/api/home", "", true, &satir)
	if len(satir) != 1 || satir[0].Name != "Popüler" || len(satir[0].Items) != 2 || satir[0].Items[0].IMDBRating != "7.5" || satir[0].Genres[0] != "Dram" {
		t.Fatalf("%+v", satir)
	}
	iste(t, s, "GET", "/api/search?q=y%C3%BCz%C3%BCk+efendisi", "", true, &satir)
	if len(satir) != 1 || satir[0].Items[0].ID != "tt3" { // yalnız-arama kataloğu sahte eklentide 404: satır çıkmaz
		t.Fatalf("%+v", satir)
	}
	var liste []stremio.MetaPreview
	iste(t, s, "GET", "/api/catalog?addon=cinemeta&type=movie&id=top&genre=Dram&skip=100", "", true, &liste)
	if len(liste) != 1 || liste[0].Name != "Dram" {
		t.Fatal(liste)
	}
	var m stremio.Meta
	iste(t, s, "GET", "/api/meta?type=series&id=tt5", "", true, &m)
	if m.Name != "Dizi" || len(m.Videos) != 3 || m.Videos[0].ID != "tt5:1:1" || m.Videos[1].Title != "İkinci" || m.Videos[1].Episode != 2 {
		t.Fatalf("%+v", m)
	}
	if k := iste(t, s, "GET", "/api/meta?type=series&id=kitsu:1", "", true, nil); k != 404 {
		t.Fatal("idPrefix dışı kimlik için meta istendi", k)
	}
}

func TestKaynaklarVeAltyazi(t *testing.T) {
	sahte(t)
	s := baslat(t)
	var g []StreamGroup
	iste(t, s, "GET", "/api/streams?type=series&id=tt5:1:1", "", true, &g)
	if len(g) != 1 || g[0].Addon != "Torrentio" || len(g[0].Streams) != 2 {
		t.Fatalf("%+v", g)
	}
	p := g[0].Streams[0].PlayURL
	if !strings.HasPrefix(p, s.Base+"/stream/08ada5a7a6183aae1e09d831df6748d566095a10/3?") || !strings.Contains(p, "tr=udp%3A%2F%2Ft.example%3A1337%2Fannounce") || !strings.Contains(p, "f=dizi.mkv") {
		t.Fatal(p)
	}
	if g[0].Streams[1].PlayURL != "https://cdn.example/x.mp4" {
		t.Fatal(g[0].Streams[1])
	}
	var alt []stremio.Subtitle
	iste(t, s, "GET", "/api/subtitles?type=series&id=tt5:1:1&videoSize=100", "", true, &alt)
	if len(alt) != 1 || alt[0].Lang != "tur" {
		t.Fatal(alt)
	}
}

func TestIlerlemeVeKutuphane(t *testing.T) {
	_, db := sahte(t)
	s := baslat(t)
	var it LibItem
	iste(t, s, "POST", "/api/progress", `{"id":"tt5","type":"series","name":"Dizi","videoId":"tt5:1:1","timeOffset":60000,"duration":1000000,"watched":5000}`, true, &it)
	if it.TimeOffset != 60000 || it.InLibrary {
		t.Fatalf("%+v", it)
	}
	if (*db)[0]["temp"] != true || (*db)[0]["state"].(map[string]any)["video_id"] != "tt5:1:1" {
		t.Fatalf("%+v", (*db)[0])
	}
	var kut struct{ Continue, Library []LibItem }
	iste(t, s, "GET", "/api/library", "", true, &kut)
	if len(kut.Continue) != 1 || len(kut.Library) != 0 {
		t.Fatalf("%+v", kut)
	}
	iste(t, s, "POST", "/api/library", `{"id":"tt5","type":"series","name":"Dizi","add":true}`, true, &it)
	iste(t, s, "POST", "/api/progress", `{"id":"tt5","type":"series","videoId":"tt5:1:1","timeOffset":950000,"duration":1000000}`, true, &it)
	if it.TimeOffset != 0 || !it.InLibrary {
		t.Fatalf("bitince devam noktası sıfırlanmadı: %+v", it)
	}
	iste(t, s, "GET", "/api/library", "", true, &kut)
	if len(kut.Continue) != 0 || len(kut.Library) != 1 {
		t.Fatalf("%+v", kut)
	}
}

func TestAyarlar(t *testing.T) {
	s := baslat(t)
	var a map[string]int
	if k := iste(t, s, "PUT", "/api/settings", `{"uploadKbps":-1}`, false, nil); k != 400 {
		t.Fatal(k)
	}
	iste(t, s, "PUT", "/api/settings", `{"uploadKbps":500,"cacheMB":1000}`, false, &a)
	iste(t, s, "GET", "/api/settings", "", false, &a)
	if a["uploadKbps"] != 500 || a["cacheMB"] != 1000 {
		t.Fatal(a)
	}
}

// Gerçek ağda: herkese açık Sintel torrentinden video akışı (SEYIR_AG=1 ile çalışır).
func TestGercekAkis(t *testing.T) {
	if os.Getenv("SEYIR_AG") == "" {
		t.Skip("SEYIR_AG=1 ile çalışır")
	}
	s := baslat(t)
	req, _ := http.NewRequest("GET", s.Base+"/stream/08ada5a7a6183aae1e09d831df6748d566095a10/-1", nil)
	req.Header.Set("range", "bytes=50000000-52097151")
	t0 := time.Now()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	n, _ := io.Copy(io.Discard, res.Body)
	sure := time.Since(t0)
	if res.StatusCode != 206 || n != 2097152 {
		t.Fatal(res.StatusCode, n)
	}
	var st []map[string]any
	r2, _ := http.Get(s.Base + "/api/stats")
	json.NewDecoder(r2.Body).Decode(&st)
	t.Logf("2 MB ortadan (ileri sarma) %v; %v", sure, st)
}
