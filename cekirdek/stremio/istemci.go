package stremio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// APIURL: Stremio hesap sunucusu. Testte değiştirilir.
var APIURL = "https://api.strem.io/api/"

type Client struct {
	HTTP *http.Client
}

// UserAgent: bazı eklentiler (Torrentio, Cloudflare arkasında) Go'nun varsayılan kimliğini 403 ile reddediyor.
const UserAgent = "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"

type uaTransport struct{ next http.RoundTripper }

func (t uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", UserAgent)
	}
	return t.next.RoundTrip(r)
}

func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second, Transport: uaTransport{http.DefaultTransport}}}
}

// ---------- hesap ----------

type User struct {
	ID    string `json:"_id"`
	Email string `json:"email"`
}

type Session struct {
	AuthKey string `json:"authKey"`
	User    User   `json:"user"`
}

// APIError: hesap sunucusunun döndürdüğü hata (ör. yanlış parola).
type APIError struct {
	Message    string `json:"message"`
	Code       int    `json:"code"`
	WrongEmail bool   `json:"wrongEmail"`
	WrongPass  bool   `json:"wrongPass"`
}

func (e *APIError) Error() string { return e.Message }

func (c *Client) call(ctx context.Context, method string, body, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, APIURL+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var cevap struct {
		Result json.RawMessage `json:"result"`
		Error  *APIError       `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&cevap); err != nil {
		return fmt.Errorf("stremio %s: %d, %w", method, res.StatusCode, err)
	}
	if cevap.Error != nil {
		return cevap.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(cevap.Result, out)
}

// Login: e-posta yazıldığı gibi denenir; hesap bulunamazsa küçük harfle bir kez daha (iPad klavyesi baş harfi büyütebiliyor).
func (c *Client) Login(ctx context.Context, email, password string) (Session, error) {
	email = strings.TrimSpace(email)
	s, err := c.login(ctx, email, password)
	var ae *APIError
	if errors.As(err, &ae) && ae.WrongEmail && strings.ToLower(email) != email {
		s, err = c.login(ctx, strings.ToLower(email), password)
	}
	if errors.As(err, &ae) {
		switch {
		case ae.WrongEmail:
			ae.Message = "Bu e-postayla bir Stremio hesabı bulunamadı: " + email
		case ae.WrongPass:
			ae.Message = "Parola yanlış."
		}
	}
	return s, err
}

func (c *Client) login(ctx context.Context, email, password string) (Session, error) {
	var s Session
	err := c.call(ctx, "login", map[string]any{"type": "Login", "email": email, "password": password, "facebook": false}, &s)
	if err == nil && s.AuthKey == "" {
		err = errors.New("stremio girişte anahtar vermedi")
	}
	return s, err
}

func (c *Client) Logout(ctx context.Context, authKey string) error {
	return c.call(ctx, "logout", map[string]any{"type": "Logout", "authKey": authKey}, nil)
}

func (c *Client) Addons(ctx context.Context, authKey string) ([]Addon, error) {
	var r struct {
		Addons []Addon `json:"addons"`
	}
	err := c.call(ctx, "addonCollectionGet", map[string]any{"type": "AddonCollectionGet", "authKey": authKey, "update": true}, &r)
	// Bilgisayardaki Stremio'nun kendi yerel eklentileri (127.0.0.1:11470 vb.) iPad'de yok; atlanır.
	out := r.Addons[:0]
	for _, a := range r.Addons {
		if !a.Local() {
			out = append(out, a)
		}
	}
	return out, err
}

// Library: ham kütüphane öğeleri. Ham tutulur: geri yazarken Stremio'nun bilmediğimiz alanları kaybolmasın.
func (c *Client) Library(ctx context.Context, authKey string, ids []string) ([]map[string]any, error) {
	if ids == nil {
		ids = []string{}
	}
	var r []map[string]any
	err := c.call(ctx, "datastoreGet", map[string]any{"authKey": authKey, "collection": "libraryItem", "ids": ids, "all": len(ids) == 0}, &r)
	return r, err
}

func (c *Client) PutLibrary(ctx context.Context, authKey string, items []map[string]any) error {
	return c.call(ctx, "datastorePut", map[string]any{"authKey": authKey, "collection": "libraryItem", "changes": items}, nil)
}

// ---------- eklentiler ----------

// fetch: {base}/{resource}/{type}/{id}[/{extra}].json
func (c *Client) fetch(ctx context.Context, a Addon, resource, typ, id string, extra [][2]string, out any) error {
	u := a.Base() + "/" + resource + "/" + url.PathEscape(typ) + "/" + url.PathEscape(id)
	if len(extra) > 0 {
		parca := make([]string, len(extra))
		for i, e := range extra {
			parca[i] = e[0] + "=" + strings.ReplaceAll(url.QueryEscape(e[1]), "+", "%20")
		}
		u += "/" + strings.Join(parca, "&")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u+".json", nil)
	if err != nil {
		return err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("%s: %d", a.Manifest.Name, res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

func (c *Client) Catalog(ctx context.Context, a Addon, typ, id string, extra [][2]string) ([]MetaPreview, error) {
	var r struct {
		Metas []MetaPreview `json:"metas"`
	}
	err := c.fetch(ctx, a, "catalog", typ, id, extra, &r)
	return r.Metas, err
}

func (c *Client) Meta(ctx context.Context, a Addon, typ, id string) (*Meta, error) {
	var r struct {
		Meta *Meta `json:"meta"`
	}
	if err := c.fetch(ctx, a, "meta", typ, id, nil, &r); err != nil {
		return nil, err
	}
	if r.Meta == nil {
		return nil, errors.New("eklenti ayrıntı vermedi")
	}
	return r.Meta, nil
}

func (c *Client) Streams(ctx context.Context, a Addon, typ, id string) ([]Stream, error) {
	var r struct {
		Streams []Stream `json:"streams"`
	}
	err := c.fetch(ctx, a, "stream", typ, id, nil, &r)
	return r.Streams, err
}

func (c *Client) Subtitles(ctx context.Context, a Addon, typ, id string, extra [][2]string) ([]Subtitle, error) {
	var r struct {
		Subtitles []Subtitle `json:"subtitles"`
	}
	err := c.fetch(ctx, a, "subtitles", typ, id, extra, &r)
	return r.Subtitles, err
}

// Each: işi bütün eklentiler için aynı anda yapar; sonuçlar eklenti sırasıyla döner.
func Each[T any](ctx context.Context, addons []Addon, timeout time.Duration, f func(context.Context, Addon) (T, error)) []Result[T] {
	out := make([]Result[T], len(addons))
	var wg sync.WaitGroup
	for i, a := range addons {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			v, err := f(c, a)
			out[i] = Result[T]{Addon: a, Value: v, Err: err}
		}()
	}
	wg.Wait()
	return out
}

type Result[T any] struct {
	Addon Addon
	Value T
	Err   error
}
