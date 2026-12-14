package akis

import (
	"context"
	"net"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/tracker"
)

// Eş besleme. Kütüphane bağlanamadığı eşi listeden siler ve tekrar denemez; tracker'lara da ancak
// 30-60 dakikada bir sorar. Korsan sürülerde eşlerin çoğu evden bağlanır ve ilk denemede cevap
// vermeyebilir: iPad'de 350 adresin 339'u silinip 2 eş kalmıştı. Burada:
//   - görülen her eş hatırlanır ve torrent okunurken aralıklarla yeniden denenir,
//   - eş azsa tracker'lara dakikada bir yeniden sorulur.

var (
	feedEvery     = 10 * time.Second
	retryAfter    = 30 * time.Second
	announceEvery = 60 * time.Second
)

const (
	enoughPeers = 30
	maxSwarm    = 3000
)

type swarmPeer struct {
	info      torrent.PeerInfo
	lastAdded time.Time
}

func mergeTrackers(have, add []string) []string {
	seen := map[string]bool{}
	for _, t := range have {
		seen[t] = true
	}
	for _, t := range add {
		if !seen[t] {
			seen[t] = true
			have = append(have, t)
		}
	}
	return have
}

func (e *Engine) feed(it *item) {
	tick := time.NewTicker(feedEvery)
	defer tick.Stop()
	var lastAnnounce time.Time
	for {
		select {
		case <-it.t.Closed():
			return
		case <-tick.C:
		}
		now := time.Now()
		known := it.t.KnownSwarm()
		e.mu.Lock()
		for _, p := range known {
			k := p.Addr.String()
			if _, ok := it.swarm[k]; !ok && len(it.swarm) < maxSwarm {
				it.swarm[k] = &swarmPeer{info: p, lastAdded: now}
			}
		}
		active := it.readers > 0 || now.Sub(it.lastUsed) < 2*time.Minute
		trackers := append([]string{}, it.trackers...)
		e.mu.Unlock()
		if !active {
			continue
		}
		st := it.t.Stats()
		if st.ActivePeers >= enoughPeers {
			continue
		}
		// bekleyen listede olmayan, bir süredir denenmemiş eşleri geri koy
		pending := map[string]bool{}
		for _, p := range known {
			pending[p.Addr.String()] = true
		}
		var again []torrent.PeerInfo
		e.mu.Lock()
		for k, sp := range it.swarm {
			if !pending[k] && now.Sub(sp.lastAdded) >= retryAfter {
				sp.lastAdded = now
				again = append(again, sp.info)
			}
		}
		e.mu.Unlock()
		if len(again) > 0 {
			it.t.AddPeers(again)
		}
		if now.Sub(lastAnnounce) >= announceEvery {
			lastAnnounce = now
			go e.announce(it, trackers)
		}
	}
}

// announce: bütün tracker'lara aynı anda sorar, gelen eşleri ekler.
func (e *Engine) announce(it *item, trackers []string) {
	ih := it.t.InfoHash()
	left := int64(-1)
	if it.t.Info() != nil {
		left = it.t.Length() - it.t.BytesCompleted()
	}
	for _, u := range trackers {
		if len(u) < 6 || u[:6] == "wss://" || u[:5] == "ws://" {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			res, err := tracker.Announce{
				TrackerUrl: u,
				Request: tracker.AnnounceRequest{
					InfoHash: ih,
					PeerId:   e.client.PeerID(),
					Left:     left,
					NumWant:  200,
					Port:     uint16(e.client.LocalPort()),
				},
				Context:   ctx,
				UserAgent: "Seyir/0.1",
			}.Do()
			if err != nil || len(res.Peers) == 0 {
				return
			}
			ps := make([]torrent.PeerInfo, 0, len(res.Peers))
			for _, p := range res.Peers {
				if p.Port == 0 || p.IP == nil {
					continue
				}
				ps = append(ps, torrent.PeerInfo{Addr: &net.TCPAddr{IP: p.IP, Port: p.Port}, Source: torrent.PeerSourceTracker})
			}
			it.t.AddPeers(ps)
		}()
	}
}
