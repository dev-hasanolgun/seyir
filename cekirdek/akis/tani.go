package akis

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strings"
	"sync"
	"time"
)

// Tanılama: iPad'de eş bulunamadığında nedenini görmek için.

// Status: torrent istemcisinin ayrıntılı durumu (DHT düğümleri, tracker cevapları, eşler ve nereden geldikleri).
func (e *Engine) Status() string {
	var b bytes.Buffer
	e.mu.Lock()
	log := append([]string{}, e.reqLog...)
	e.mu.Unlock()
	fmt.Fprintf(&b, "Oynatıcının istekleri (eskiden yeniye):\n")
	for _, l := range log {
		fmt.Fprintf(&b, "  %s\n", l)
	}
	for _, st := range e.Stats() {
		fmt.Fprintf(&b, "Torrent %s: eş %d (seed %d, bilinen adres %d), ↓ %.1f Mbit/s, inen %.1f MB / %.1f MB\n", st.Hash[:8], st.Peers, st.Seeders, st.Known, st.DownBps/1e6, float64(st.Completed)/1e6, float64(st.Length)/1e6)
	}
	fmt.Fprintf(&b, "\nAğ arayüzleri:\n")
	if ifs, err := net.Interfaces(); err == nil {
		for _, i := range ifs {
			if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := i.Addrs()
			var s []string
			for _, a := range addrs {
				s = append(s, a.String())
			}
			if len(s) > 0 {
				fmt.Fprintf(&b, "  %s: %s\n", i.Name, strings.Join(s, ", "))
			}
		}
	}
	fmt.Fprintln(&b)
	e.client.WriteStatus(&b)
	return b.String()
}

// ProbeResult: bilinen, yasal bir torrentle (Sintel, Blender) yapılan deneme.
type ProbeResult struct {
	Steps []string `json:"steps"`
	OK    bool     `json:"ok"`
}

const sintel = "08ada5a7a6183aae1e09d831df6748d566095a10"

// Probe: önce UDP ve DNS'i, sonra Sintel torrentinin ortasından 4 MB okumayı dener.
func (e *Engine) Probe(ctx context.Context) ProbeResult {
	var r ProbeResult
	step := func(f string, a ...any) { r.Steps = append(r.Steps, fmt.Sprintf(f, a...)) }

	trs := []string{"tracker.opentrackr.org:1337", "open.stealth.si:80", "tracker.torrent.eu.org:451"}
	pings := make([]string, len(trs))
	var wg sync.WaitGroup
	for i, tr := range trs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d, err := udpTrackerPing(ctx, tr); err != nil {
				pings[i] = fmt.Sprintf("UDP tracker %s: HATA %v", tr, err)
			} else {
				pings[i] = fmt.Sprintf("UDP tracker %s: cevap %d ms", tr, d.Milliseconds())
			}
		}()
	}
	wg.Wait()
	r.Steps = append(r.Steps, pings...)
	for _, s := range e.client.DhtServers() {
		step("DHT %s %s: %+v", s.Addr().Network(), s.Addr(), s.Stats())
	}

	start := time.Now()
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	t, err := e.Add(c, sintel, []string{"wss://tracker.webtorrent.dev", "udp://tracker.leechers-paradise.org:6969", "udp://explodie.org:6969"})
	if err != nil {
		st := e.statOf(sintel)
		step("Sintel bilgisi 30 sn'de gelmedi: %v (eş %d)", err, st.Peers)
		return r
	}
	step("Sintel bilgisi %.1f sn'de geldi", time.Since(start).Seconds())
	f, err := PickFile(t, -1, "")
	if err != nil {
		step("dosya: %v", err)
		return r
	}
	rd := f.NewReader()
	defer rd.Close()
	rd.SetContext(c)
	rd.SetResponsive()
	rd.SetReadahead(8 << 20)
	rd.Seek(f.Length()/2, io.SeekStart)
	t0 := time.Now()
	n, err := io.CopyN(io.Discard, rd, 4<<20)
	st := e.statOf(sintel)
	if err != nil {
		step("4 MB okuma: %d bayt sonra durdu (%v), eş %d", n, err, st.Peers)
		return r
	}
	sec := time.Since(t0).Seconds()
	step("4 MB okuma %.1f sn (%.1f Mbit/s), eş %d", sec, 32/sec, st.Peers)
	r.OK = true
	return r
}

func (e *Engine) statOf(hash string) Stat {
	for _, s := range e.Stats() {
		if s.Hash == hash {
			return s
		}
	}
	return Stat{}
}

// udpTrackerPing: BEP 15 "connect" isteği; cevap gelirse cihazdan dışarıya UDP çalışıyor demektir.
func udpTrackerPing(ctx context.Context, hostport string) (time.Duration, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", hostport)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	req := make([]byte, 16)
	binary.BigEndian.PutUint64(req[0:], 0x41727101980)
	binary.BigEndian.PutUint32(req[8:], 0)
	tx := rand.Uint32()
	binary.BigEndian.PutUint32(req[12:], tx)
	start := time.Now()
	buf := make([]byte, 64)
	for try := 0; try < 3; try++ {
		if _, err := c.Write(req); err != nil {
			return 0, err
		}
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, err := c.Read(buf)
		if err != nil {
			continue
		}
		if n >= 16 && binary.BigEndian.Uint32(buf[4:]) == tx {
			return time.Since(start), nil
		}
	}
	return 0, fmt.Errorf("9 sn'de cevap yok")
}
