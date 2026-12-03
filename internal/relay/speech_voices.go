package relay

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Speech voice catalogue cache (design §2.3, decision D-6). The cache is keyed
// by upstream id and the upstream's execution revision, so a configuration or
// credential change invalidates every entry for that upstream without a
// separate invalidation path. Entries expire after five minutes; the published
// fetched_at is the cache's acquisition time, not proof that the account still
// authorizes the voice. Authentication failures invalidate immediately.

type speechVoiceEntry struct {
	voices    []speechVoice
	fetchedAt time.Time
	revision  int64
}

type speechVoiceCache struct {
	mu      sync.Mutex
	entries map[int64]speechVoiceEntry
}

func (cache *speechVoiceCache) get(upstreamID, revision int64, now time.Time) ([]speechVoice, time.Time, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry, ok := cache.entries[upstreamID]
	if !ok || entry.revision != revision || now.Sub(entry.fetchedAt) >= speechVoiceCacheTTL {
		return nil, time.Time{}, false
	}
	return append([]speechVoice(nil), entry.voices...), entry.fetchedAt, true
}

func (cache *speechVoiceCache) put(upstreamID, revision int64, voices []speechVoice, now time.Time) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil {
		cache.entries = map[int64]speechVoiceEntry{}
	}
	if len(cache.entries) >= speechVoiceCacheMaximum {
		cache.entries = map[int64]speechVoiceEntry{}
	}
	cache.entries[upstreamID] = speechVoiceEntry{voices: append([]speechVoice(nil), voices...), fetchedAt: now, revision: revision}
}

func (cache *speechVoiceCache) invalidate(upstreamID int64) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	delete(cache.entries, upstreamID)
}

// speechVoiceListing queries or serves the system voices for one candidate.
// Errors are the typed provider failures; the API maps their codes.
func (server *Server) speechVoiceListing(ctx context.Context, upstreamID int64, refresh bool) ([]speechVoice, time.Time, bool, error) {
	upstream, err := server.Store.upstreamByID(upstreamID)
	if err != nil {
		return nil, time.Time{}, false, errors.New("upstream configuration could not be read")
	}
	now := server.Store.now()
	if !refresh {
		if voices, fetched, ok := server.speech.voices.get(upstreamID, upstream.ExecutionRevision, now); ok {
			return voices, fetched, true, nil
		}
	}
	provider, err := server.speechProviderFor(upstreamID)
	if err != nil {
		return nil, time.Time{}, false, &speechProviderFailure{Code: "provider_unavailable", Message: "provider credential unavailable"}
	}
	voices, err := provider.Voices(ctx)
	if err != nil {
		var failure *speechProviderFailure
		if errors.As(err, &failure) && failure.Auth {
			server.speech.voices.invalidate(upstreamID)
		}
		return nil, time.Time{}, false, err
	}
	server.speech.voices.put(upstreamID, upstream.ExecutionRevision, voices, now)
	return voices, now, false, nil
}

// invalidateSpeechVoiceCache is used by the synthesis path when the provider
// reports an authentication failure: a cached listing must not outlive the
// credential's validity.
func (server *Server) invalidateSpeechVoiceCache(upstreamID int64) {
	server.speech.voices.invalidate(upstreamID)
}
