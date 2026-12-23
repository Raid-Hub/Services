package processing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	RetryChainHeader = "x-chain-id"
	// retryChainTTL must exceed the longest retry delay (30m) so a waiting chain keeps its claim.
	retryChainTTL = time.Hour
)

// ChainStore holds the single claim per dedupe key that identifies the live retry chain.
type ChainStore interface {
	// Claim takes the key for chainID, or confirms chainID already holds it. force takes it over from any holder.
	Claim(ctx context.Context, key, chainID string, ttl time.Duration, force bool) (bool, error)
	// Release frees the key only if chainID still holds it.
	Release(ctx context.Context, key, chainID string) error
}

// RetryChains keeps at most one message per dedupe key retrying at a time. Duplicates that arrive
// while a chain is live are dropped; the live chain already retries the same work.
type RetryChains struct {
	store ChainStore
}

func NewRetryChains(store ChainStore) *RetryChains {
	return &RetryChains{store: store}
}

// Admit reports whether the delivery may be processed. The returned chain id must be stamped on
// the retry republish so the next attempt is recognised as the same chain. A store error admits
// the message so a Redis outage never stalls crawling.
func (c *RetryChains) Admit(ctx context.Context, queue, dedupeKey string, headers map[string]any, redelivered bool) (chainID string, admitted bool, err error) {
	chainID, _ = headers[RetryChainHeader].(string)
	if chainID == "" {
		chainID = uuid.NewString()
	}
	admitted, err = c.store.Claim(ctx, c.redisKey(queue, dedupeKey), chainID, retryChainTTL, redelivered)
	if err != nil {
		return chainID, true, err
	}
	return chainID, admitted, nil
}

func (c *RetryChains) Release(ctx context.Context, queue, dedupeKey, chainID string) error {
	return c.store.Release(ctx, c.redisKey(queue, dedupeKey), chainID)
}

func (c *RetryChains) redisKey(queue, dedupeKey string) string {
	return "hermes:chain:" + queue + ":" + dedupeKey
}

var claimScript = redis.NewScript(`
local holder = redis.call('GET', KEYS[1])
if holder == false or holder == ARGV[1] or ARGV[3] == '1' then
  redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
  return 1
end
return 0`)

var releaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`)

type RedisChainStore struct {
	client *redis.Client
}

func NewRedisChainStore(client *redis.Client) *RedisChainStore {
	return &RedisChainStore{client: client}
}

func (s *RedisChainStore) Claim(ctx context.Context, key, chainID string, ttl time.Duration, force bool) (bool, error) {
	forceArg := "0"
	if force {
		forceArg = "1"
	}
	n, err := claimScript.Run(ctx, s.client, []string{key}, chainID, ttl.Milliseconds(), forceArg).Int()
	return n == 1, err
}

func (s *RedisChainStore) Release(ctx context.Context, key, chainID string) error {
	return releaseScript.Run(ctx, s.client, []string{key}, chainID).Err()
}
