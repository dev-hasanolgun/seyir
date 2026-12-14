package sunucu

import (
	"encoding/json"
	"net/http"
	"sort"
	"time"
)

// LibItem: kütüphane öğesinin ekranda gereken kısmı. Süreler milisaniye.
type LibItem struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Poster      string `json:"poster,omitempty"`
	VideoID     string `json:"videoId,omitempty"`
	TimeOffset  int64  `json:"timeOffset"`
	Duration    int64  `json:"duration"`
	LastWatched string `json:"lastWatched,omitempty"`
	InLibrary   bool   `json:"inLibrary"`
}

func num(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	}
	return 0
}

func str(v any) string { s, _ := v.(string); return s }

func toLib(m map[string]any) LibItem {
	st, _ := m["state"].(map[string]any)
	removed, _ := m["removed"].(bool)
	temp, _ := m["temp"].(bool)
	return LibItem{
		ID: str(m["_id"]), Type: str(m["type"]), Name: str(m["name"]), Poster: str(m["poster"]),
		VideoID: str(st["video_id"]), TimeOffset: num(st["timeOffset"]), Duration: num(st["duration"]),
		LastWatched: str(st["lastWatched"]), InLibrary: !removed && !temp,
	}
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// library: "İzlemeye devam et" ve kütüphane.
func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	k := authKey(r)
	if k == "" {
		fail(w, 401, "Stremio hesabına giriş yapılmamış")
		return
	}
	raw, err := s.st.Library(r.Context(), k, nil)
	if err != nil {
		fail(w, 502, "Kütüphane alınamadı: "+err.Error())
		return
	}
	type out struct {
		Continue []LibItem `json:"continue"`
		Library  []LibItem `json:"library"`
	}
	o := out{Continue: []LibItem{}, Library: []LibItem{}}
	mtime := map[string]string{}
	for _, m := range raw {
		it := toLib(m)
		removed, _ := m["removed"].(bool)
		temp, _ := m["temp"].(bool)
		if (!removed || temp) && it.TimeOffset > 0 && it.Type != "other" {
			o.Continue = append(o.Continue, it)
		}
		if it.InLibrary {
			o.Library = append(o.Library, it)
			mtime[it.ID] = str(m["_mtime"])
		}
	}
	sort.SliceStable(o.Continue, func(i, j int) bool { return o.Continue[i].LastWatched > o.Continue[j].LastWatched })
	sort.SliceStable(o.Library, func(i, j int) bool { return mtime[o.Library[i].ID] > mtime[o.Library[j].ID] })
	writeJSON(w, o)
}

// libItem: hesaptaki öğeyi getirir; yoksa Stremio'nun yaptığı gibi geçici (kütüphanede olmayan) bir öğe kurar.
func (s *Server) libItem(r *http.Request, id, typ, name, poster string) (map[string]any, error) {
	list, err := s.st.Library(r.Context(), authKey(r), []string{id})
	if err != nil {
		return nil, err
	}
	for _, m := range list {
		if str(m["_id"]) == id {
			if m["state"] == nil {
				m["state"] = map[string]any{}
			}
			return m, nil
		}
	}
	return map[string]any{
		"_id": id, "type": typ, "name": name, "poster": poster, "posterShape": "poster",
		"removed": true, "temp": true, "_ctime": nowISO(), "_mtime": nowISO(),
		"state": map[string]any{"lastWatched": nowISO(), "timeWatched": 0, "timeOffset": 0, "overallTimeWatched": 0,
			"timesWatched": 0, "flaggedWatched": 0, "duration": 0, "video_id": nil, "watched": nil, "noNotif": false},
		"behaviorHints": map[string]any{"defaultVideoId": nil, "featuredVideoId": nil, "hasScheduledVideos": false},
	}, nil
}

type itemRef struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Name   string `json:"name"`
	Poster string `json:"poster"`
}

// progress: oynatıcı belirli aralıklarla ve kapanırken nerede kaldığını yazar.
func (s *Server) progress(w http.ResponseWriter, r *http.Request) {
	var b struct {
		itemRef
		VideoID    string `json:"videoId"`
		TimeOffset int64  `json:"timeOffset"`
		Duration   int64  `json:"duration"`
		Watched    int64  `json:"watched"` // son kayıttan bu yana izlenen süre
	}
	if authKey(r) == "" || json.NewDecoder(r.Body).Decode(&b) != nil || b.ID == "" {
		fail(w, 400, "Eksik bilgi")
		return
	}
	m, err := s.libItem(r, b.ID, b.Type, b.Name, b.Poster)
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	st := m["state"].(map[string]any)
	if str(st["video_id"]) != b.VideoID {
		st["timeWatched"] = 0
	}
	st["video_id"], st["lastWatched"] = b.VideoID, nowISO()
	st["timeWatched"] = num(st["timeWatched"]) + max(b.Watched, 0)
	st["overallTimeWatched"] = num(st["overallTimeWatched"]) + max(b.Watched, 0)
	st["duration"] = b.Duration
	st["timeOffset"] = b.TimeOffset
	if b.Duration > 0 && float64(b.TimeOffset) > 0.9*float64(b.Duration) {
		// bitti sayılır: Stremio gibi devam noktası sıfırlanır
		st["timeOffset"], st["flaggedWatched"] = 0, 1
		st["timesWatched"] = num(st["timesWatched"]) + 1
	}
	m["_mtime"] = nowISO()
	if err := s.st.PutLibrary(r.Context(), authKey(r), []map[string]any{m}); err != nil {
		fail(w, 502, err.Error())
		return
	}
	writeJSON(w, toLib(m))
}

// setLibrary: kütüphaneye ekle / çıkar.
func (s *Server) setLibrary(w http.ResponseWriter, r *http.Request) {
	var b struct {
		itemRef
		Add bool `json:"add"`
	}
	if authKey(r) == "" || json.NewDecoder(r.Body).Decode(&b) != nil || b.ID == "" {
		fail(w, 400, "Eksik bilgi")
		return
	}
	m, err := s.libItem(r, b.ID, b.Type, b.Name, b.Poster)
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	m["removed"], m["temp"], m["_mtime"] = !b.Add, false, nowISO()
	if err := s.st.PutLibrary(r.Context(), authKey(r), []map[string]any{m}); err != nil {
		fail(w, 502, err.Error())
		return
	}
	writeJSON(w, toLib(m))
}
