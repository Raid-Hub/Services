package processing

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeChainStore struct {
	holders map[string]string
	err     error
}

func newFakeChainStore() *fakeChainStore {
	return &fakeChainStore{holders: map[string]string{}}
}

func (f *fakeChainStore) Claim(_ context.Context, key, chainID string, _ time.Duration, force bool) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	if holder, held := f.holders[key]; held && holder != chainID && !force {
		return false, nil
	}
	f.holders[key] = chainID
	return true, nil
}

func (f *fakeChainStore) Release(_ context.Context, key, chainID string) error {
	if f.holders[key] == chainID {
		delete(f.holders, key)
	}
	return nil
}

func TestRetryChains(t *testing.T) {
	ctx := context.Background()

	t.Run("duplicate for a player with a live chain is dropped instead of retrying in parallel", func(t *testing.T) {
		chains := NewRetryChains(newFakeChainStore())
		_, first, _ := chains.Admit(ctx, "player_crawl", "42", nil, false)
		_, second, _ := chains.Admit(ctx, "player_crawl", "42", nil, false)
		if !first || second {
			t.Fatalf("first admitted=%v second admitted=%v, want true/false", first, second)
		}
	})

	t.Run("the live chain keeps being admitted on each retry", func(t *testing.T) {
		chains := NewRetryChains(newFakeChainStore())
		id, _, _ := chains.Admit(ctx, "player_crawl", "42", nil, false)
		_, admitted, _ := chains.Admit(ctx, "player_crawl", "42", map[string]any{RetryChainHeader: id}, false)
		if !admitted {
			t.Fatal("retry of the live chain was dropped, so the player would never be crawled")
		}
	})

	t.Run("different players do not block each other", func(t *testing.T) {
		chains := NewRetryChains(newFakeChainStore())
		chains.Admit(ctx, "player_crawl", "42", nil, false)
		_, admitted, _ := chains.Admit(ctx, "player_crawl", "43", nil, false)
		if !admitted {
			t.Fatal("unrelated player was deduped")
		}
	})

	t.Run("a new crawl is admitted after the chain finishes", func(t *testing.T) {
		chains := NewRetryChains(newFakeChainStore())
		id, _, _ := chains.Admit(ctx, "player_crawl", "42", nil, false)
		chains.Release(ctx, "player_crawl", "42", id)
		_, admitted, _ := chains.Admit(ctx, "player_crawl", "42", nil, false)
		if !admitted {
			t.Fatal("finished player could never be re-queued")
		}
	})

	t.Run("a stale chain cannot release a newer chain's claim", func(t *testing.T) {
		chains := NewRetryChains(newFakeChainStore())
		chains.Admit(ctx, "player_crawl", "42", nil, false)
		chains.Release(ctx, "player_crawl", "42", "someone-else")
		_, admitted, _ := chains.Admit(ctx, "player_crawl", "42", nil, false)
		if admitted {
			t.Fatal("release by a non-holder freed the claim")
		}
	})

	t.Run("a redelivered message after a worker crash is not dropped by its own stale claim", func(t *testing.T) {
		chains := NewRetryChains(newFakeChainStore())
		chains.Admit(ctx, "player_crawl", "42", nil, false)
		_, admitted, _ := chains.Admit(ctx, "player_crawl", "42", nil, true)
		if !admitted {
			t.Fatal("crashed worker's message was lost")
		}
	})

	t.Run("a redis outage admits the message so crawling continues", func(t *testing.T) {
		store := newFakeChainStore()
		store.err = errors.New("redis down")
		_, admitted, err := NewRetryChains(store).Admit(ctx, "player_crawl", "42", nil, false)
		if !admitted || err == nil {
			t.Fatalf("admitted=%v err=%v, want admitted with the error surfaced", admitted, err)
		}
	})
}
