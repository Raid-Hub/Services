-- RaidHub Services - API access model (consumers, keys, tiers).
-- A consumer is an owned identity. It holds one or more keys and belongs to a tier that defines scopes and quotas.
-- Only SHA-256 hashes of keys are stored. The API reads this schema and never returns key material.

CREATE SCHEMA IF NOT EXISTS "api_access";

-- Scopes say what a consumer may access. Per-minute budgets say how much; the heavy budget covers unbounded-history routes.
CREATE TABLE "api_access"."tier" (
    "id" TEXT PRIMARY KEY,
    "scopes" TEXT[] NOT NULL,
    "requests_per_minute" INTEGER NOT NULL,
    "heavy_requests_per_minute" INTEGER NOT NULL,
    CONSTRAINT "tier_limits_chk" CHECK ("requests_per_minute" > 0 AND "heavy_requests_per_minute" > 0)
);

INSERT INTO "api_access"."tier" ("id", "scopes", "requests_per_minute", "heavy_requests_per_minute") VALUES
    ('public',      ARRAY['public:read'],                       300,  30),
    ('first_party', ARRAY['public:read', 'player:private'],    6000, 600),
    ('bot',         ARRAY['public:read'],                      1200, 120),
    ('admin',       ARRAY['public:read', 'admin:*'],           1200, 120);

-- Who a key belongs to. owner_membership_id is the verified Bungie membership id for self-serve consumers.
CREATE TABLE "api_access"."consumer" (
    "id" BIGSERIAL PRIMARY KEY,
    "name" TEXT NOT NULL,
    "kind" TEXT NOT NULL,
    "tier_id" TEXT NOT NULL,
    "owner_membership_id" BIGINT,
    "contact" TEXT,
    "status" TEXT NOT NULL DEFAULT 'active',
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    "updated_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    CONSTRAINT "consumer_tier_fkey" FOREIGN KEY ("tier_id") REFERENCES "api_access"."tier" ("id"),
    CONSTRAINT "consumer_kind_chk" CHECK ("kind" IN ('first_party', 'third_party', 'bot', 'admin')),
    CONSTRAINT "consumer_status_chk" CHECK ("status" IN ('active', 'suspended', 'revoked'))
);

-- A self-serve owner has exactly one consumer, so all of their keys share one quota and a suspension covers every key.
CREATE UNIQUE INDEX "idx_consumer_self_serve_owner"
    ON "api_access"."consumer" ("owner_membership_id")
    WHERE "kind" = 'third_party' AND "owner_membership_id" IS NOT NULL;

-- key_hash is the SHA-256 of the key. key_prefix is the first characters of the key for display and support lookups.
-- origins NULL means any origin (server-side callers); otherwise the exact Origin values a browser caller may use.
-- Two live keys per consumer let a key be rotated without downtime.
CREATE TABLE "api_access"."key" (
    "id" BIGSERIAL PRIMARY KEY,
    "consumer_id" BIGINT NOT NULL,
    "key_hash" BYTEA NOT NULL,
    "key_prefix" TEXT NOT NULL,
    "origins" TEXT[],
    "expires_at" TIMESTAMPTZ(3),
    "revoked_at" TIMESTAMPTZ(3),
    "last_used_at" TIMESTAMPTZ(3),
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    CONSTRAINT "key_consumer_fkey" FOREIGN KEY ("consumer_id") REFERENCES "api_access"."consumer" ("id") ON DELETE CASCADE,
    CONSTRAINT "key_hash_len_chk" CHECK (octet_length("key_hash") = 32)
);

CREATE UNIQUE INDEX "idx_key_key_hash" ON "api_access"."key" ("key_hash");
CREATE INDEX "idx_key_consumer_id" ON "api_access"."key" ("consumer_id");
