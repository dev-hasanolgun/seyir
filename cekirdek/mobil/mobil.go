// Package mobil: iOS'a (gomobile bind) açılan küçük yüzey. Swift yalnız Baslat'ı çağırır,
// gerisini dönen yerel adresteki HTTP API ile yapar.
package mobil

import (
	"sync"

	"github.com/dev-hasanolgun/seyir/cekirdek/sunucu"
)

var (
	mu  sync.Mutex
	srv *sunucu.Server
)

// Baslat: çekirdeği açar (açıksa aynısını verir) ve API'nin kök adresini döndürür.
// klasor: uygulamanın Caches klasörü (torrent önbelleği ve ayarlar).
func Baslat(klasor string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if srv != nil {
		return srv.Base, nil
	}
	s, err := sunucu.Start(klasor)
	if err != nil {
		return "", err
	}
	srv = s
	return s.Base, nil
}

// Durdur: uygulama kapanırken.
func Durdur() {
	mu.Lock()
	defer mu.Unlock()
	if srv != nil {
		srv.Close()
		srv = nil
	}
}
