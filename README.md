# Seyir

iPad için kişisel Stremio istemcisi. Stremio hesabınla girersin; kurulu eklentilerin (Torrentio vb.), kütüphanen ve
"izlemeye devam et" listen hesaptan gelir. Torrent iPad'in içinde indirilir ve VLC'nin motoruyla oynatılır
(MKV, AC3/DTS, gömülü altyazılar dönüştürme olmadan). Ev sunucusu, tünel ya da port yönlendirme gerekmez.

## Yapı

| Parça | Ne yapar |
| --- | --- |
| `cekirdek/stremio` | Stremio hesabı (api.strem.io) ve eklenti protokolü (manifest, catalog, meta, stream, subtitles) |
| `cekirdek/akis` | Torrent motoru (anacrolix/torrent): dosyayı seçer, oynatıcıya aralık istekleriyle verir, yükleme sınırı, önbellek tavanı |
| `cekirdek/sunucu` | Uygulamanın içindeki HTTP API (yalnız 127.0.0.1, rastgele anahtarlı yol) |
| `cekirdek/mobil` | iOS'a açılan tek fonksiyon: `Baslat(klasor) -> adres` (gomobile) |
| `ios/` | SwiftUI ekranları ve VLCKit oynatıcı; proje `project.yml`'den (XcodeGen) üretilir |
| `.github/workflows/derle.yml` | GitHub'ın Mac makinesinde derler, imzasız `.ipa`'yı Releases'e koyar |

## Bilgisayarda deneme

```
cd cekirdek
go test ./...                    # sahte hesap ve eklentilerle
SEYIR_AG=1 go test ./sunucu/ -run Gercek -v   # gerçek bir torrentten akış
go run ./cmd/yerel               # çekirdeği açar, adresini yazar
```

## iPad'e yükleme

Releases'teki son `Seyir.ipa`'yı AltStore (ya da AltServer → "Sideload .ipa") ile yükle. Geliştirici hesabıyla imzalandığı için 1 yıl geçerli.
