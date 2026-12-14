// Package stremio: Stremio hesabı (api.strem.io) ve eklenti protokolü (HTTP/JSON) istemcisi.
package stremio

import (
	"encoding/json"
	"net/url"
	"strings"
)

// Addon: hesaptaki kurulu eklenti (AddonCollectionGet).
type Addon struct {
	TransportURL string   `json:"transportUrl"`
	Manifest     Manifest `json:"manifest"`
}

// Base: eklentinin kaynak adreslerinin kökü (".../manifest.json" kırpılır).
func (a Addon) Base() string {
	return strings.TrimSuffix(strings.TrimSuffix(a.TransportURL, "/manifest.json"), "/")
}

// Local: bilgisayardaki Stremio uygulamasının kendi sunucusundaki eklenti (127.0.0.1:11470, ör. "Local Files").
// Yalnız o bilgisayarda çalışır; iPad'de hep "connection refused" verir.
func (a Addon) Local() bool {
	u, err := url.Parse(a.TransportURL)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return u.Port() == "11470" && (h == "localhost" || strings.HasPrefix(h, "127.") || h == "::1")
}

type Manifest struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Version     string     `json:"version,omitempty"`
	Description string     `json:"description,omitempty"`
	Logo        string     `json:"logo,omitempty"`
	Types       []string   `json:"types,omitempty"`
	IDPrefixes  []string   `json:"idPrefixes,omitempty"`
	Resources   []Resource `json:"resources,omitempty"`
	Catalogs    []Catalog  `json:"catalogs,omitempty"`
}

// Resource: manifestte ya düz ad ("stream") ya da {name, types, idPrefixes} nesnesi.
type Resource struct {
	Name       string   `json:"name"`
	Types      []string `json:"types,omitempty"`
	IDPrefixes []string `json:"idPrefixes,omitempty"`
	short      bool
}

func (r *Resource) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		r.short = true
		return json.Unmarshal(b, &r.Name)
	}
	type ham Resource
	var h ham
	if err := json.Unmarshal(b, &h); err != nil {
		return err
	}
	*r = Resource(h)
	return nil
}

// Supports: eklenti bu kaynağı (catalog, meta, stream, subtitles) bu tür ve kimlik için veriyor mu?
func (m Manifest) Supports(resource, typ, id string) bool {
	for _, r := range m.Resources {
		if r.Name != resource {
			continue
		}
		types, prefixes := r.Types, r.IDPrefixes
		if r.short || len(types) == 0 {
			types = m.Types
		}
		if r.short {
			prefixes = m.IDPrefixes
		}
		if !contains(types, typ) {
			continue
		}
		if id != "" && len(prefixes) > 0 && !hasPrefix(id, prefixes) {
			continue
		}
		return true
	}
	return false
}

type Catalog struct {
	Type           string   `json:"type"`
	ID             string   `json:"id"`
	Name           string   `json:"name,omitempty"`
	Extra          []Extra  `json:"extra,omitempty"`
	ExtraSupported []string `json:"extraSupported,omitempty"`
	ExtraRequired  []string `json:"extraRequired,omitempty"`
}

type Extra struct {
	Name       string   `json:"name"`
	IsRequired bool     `json:"isRequired,omitempty"`
	Options    []string `json:"options,omitempty"`
}

// HasExtra: katalog bu ekstrayı (search, genre, skip) kabul ediyor mu?
func (c Catalog) HasExtra(name string) bool {
	for _, e := range c.Extra {
		if e.Name == name {
			return true
		}
	}
	return contains(c.ExtraSupported, name)
}

// Required: zorunlu ekstralar (varsa katalog ana sayfada ekstrasız açılamaz).
func (c Catalog) Required() []string {
	var r []string
	for _, e := range c.Extra {
		if e.IsRequired {
			r = append(r, e.Name)
		}
	}
	for _, n := range c.ExtraRequired {
		if !contains(r, n) {
			r = append(r, n)
		}
	}
	return r
}

// MetaPreview: katalog öğesi; Meta: ayrıntı (dizilerde bölümlerle).
type MetaPreview struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Poster      string   `json:"poster,omitempty"`
	PosterShape string   `json:"posterShape,omitempty"`
	Background  string   `json:"background,omitempty"`
	Logo        string   `json:"logo,omitempty"`
	Description string   `json:"description,omitempty"`
	ReleaseInfo string   `json:"releaseInfo,omitempty"`
	IMDBRating  string   `json:"imdbRating,omitempty"`
	Genres      []string `json:"genres,omitempty"`
}

type Meta struct {
	MetaPreview
	Runtime string  `json:"runtime,omitempty"`
	Videos  []Video `json:"videos,omitempty"`
}

type Video struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	Name      string `json:"name,omitempty"`
	Season    int    `json:"season,omitempty"`
	Episode   int    `json:"episode,omitempty"`
	Released  string `json:"released,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Overview  string `json:"overview,omitempty"`
}

// imdbRating bazı eklentilerde sayı, bazılarında metin gelir.
func (m *MetaPreview) UnmarshalJSON(b []byte) error {
	type ham MetaPreview
	var h struct {
		ham
		IMDBRating any `json:"imdbRating"`
	}
	if err := json.Unmarshal(b, &h); err != nil {
		return err
	}
	*m = MetaPreview(h.ham)
	m.IMDBRating = metin(h.IMDBRating)
	return nil
}

func (m *Meta) UnmarshalJSON(b []byte) error {
	if err := m.MetaPreview.UnmarshalJSON(b); err != nil {
		return err
	}
	var h struct {
		Runtime any     `json:"runtime"`
		Videos  []Video `json:"videos"`
	}
	if err := json.Unmarshal(b, &h); err != nil {
		return err
	}
	m.Runtime, m.Videos = metin(h.Runtime), h.Videos
	return nil
}

// Video: season/episode bazen metin gelir; adı title ya da name olabilir.
func (v *Video) UnmarshalJSON(b []byte) error {
	var h struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		Name      string `json:"name"`
		Season    any    `json:"season"`
		Episode   any    `json:"episode"`
		Number    any    `json:"number"`
		Released  string `json:"released"`
		Thumbnail string `json:"thumbnail"`
		Overview  string `json:"overview"`
		Desc      string `json:"description"`
	}
	if err := json.Unmarshal(b, &h); err != nil {
		return err
	}
	*v = Video{ID: h.ID, Title: h.Title, Name: h.Name, Season: sayi(h.Season), Episode: sayi(h.Episode), Released: h.Released, Thumbnail: h.Thumbnail, Overview: h.Overview}
	if v.Episode == 0 {
		v.Episode = sayi(h.Number)
	}
	if v.Title == "" {
		v.Title = v.Name
	}
	if v.Overview == "" {
		v.Overview = h.Desc
	}
	return nil
}

type Stream struct {
	Name          string         `json:"name,omitempty"`
	Title         string         `json:"title,omitempty"`
	Description   string         `json:"description,omitempty"`
	InfoHash      string         `json:"infoHash,omitempty"`
	FileIdx       *int           `json:"fileIdx,omitempty"`
	URL           string         `json:"url,omitempty"`
	YtID          string         `json:"ytId,omitempty"`
	ExternalURL   string         `json:"externalUrl,omitempty"`
	Sources       []string       `json:"sources,omitempty"`
	BehaviorHints map[string]any `json:"behaviorHints,omitempty"`
	Subtitles     []Subtitle     `json:"subtitles,omitempty"`
}

// Filename: eklentinin önerdiği dosya adı (torrentte doğru dosyayı seçmeye yarar).
func (s Stream) Filename() string {
	if f, ok := s.BehaviorHints["filename"].(string); ok {
		return f
	}
	return ""
}

// Trackers: "tracker:udp://..." kaynakları.
func (s Stream) Trackers() []string {
	var t []string
	for _, k := range s.Sources {
		if a, ok := strings.CutPrefix(k, "tracker:"); ok {
			t = append(t, a)
		}
	}
	return t
}

type Subtitle struct {
	ID   string `json:"id,omitempty"`
	URL  string `json:"url"`
	Lang string `json:"lang"`
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func hasPrefix(id string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

func metin(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return ""
}

func sayi(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n := 0
		for _, c := range x {
			if c < '0' || c > '9' {
				return n
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	return 0
}
