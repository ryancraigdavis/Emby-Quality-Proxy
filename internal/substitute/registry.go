package substitute

import (
	"sync"
	"time"
)

const maxSwaps = 256

// swap records one file request that was answered with a transcode: the session id Emby gave
// the transcode, and the id the player uses for the same play in its own reports.
type swap struct {
	transcodeSession string
	playerSession    string
	deviceID         string
	item             string
	player           string
	inUse            bool
	expires          time.Time
}

type registry struct {
	mu    sync.Mutex
	swaps []*swap
}

func (g *registry) add(s swap, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.swaps = append(live(g.swaps, now, s), &s)
	if len(g.swaps) > maxSwaps {
		g.swaps = g.swaps[len(g.swaps)-maxSwaps:]
	}
}

// live drops expired swaps and any earlier swap for the same device and item as replacement.
func live(swaps []*swap, now time.Time, replacement swap) []*swap {
	kept := swaps[:0]
	for _, s := range swaps {
		replaced := s.deviceID == replacement.deviceID && s.item == replacement.item
		if now.Before(s.expires) && !replaced {
			kept = append(kept, s)
		}
	}
	return kept
}

// markInUse notes that the player fetched part of the transcode. first is true once per swap.
func (g *registry) markInUse(transcodeSession string) (s swap, first bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, candidate := range g.swaps {
		if transcodeSession != "" && candidate.transcodeSession == transcodeSession {
			first = !candidate.inUse
			candidate.inUse = true
			return *candidate, first
		}
	}
	return swap{}, false
}

// forReport finds the swap a play report belongs to: by the player's own session id, or
// failing that by device and item. Only swaps the player is really fetching are returned.
func (g *registry) forReport(playerSession, deviceID, item string) (swap, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := len(g.swaps) - 1; i >= 0; i-- {
		if s := g.swaps[i]; s.inUse && s.reportedBy(playerSession, deviceID, item) {
			return *s, true
		}
	}
	return swap{}, false
}

func (s *swap) reportedBy(playerSession, deviceID, item string) bool {
	if playerSession != "" && (playerSession == s.playerSession || playerSession == s.transcodeSession) {
		return true
	}
	return deviceID != "" && deviceID == s.deviceID && item == s.item
}
