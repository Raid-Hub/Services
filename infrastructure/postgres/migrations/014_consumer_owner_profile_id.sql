-- Self-serve consumers are owned by a RaidHub profile instead of a Bungie account.
-- Additive: owner_membership_id and its index stay until every legacy token is gone.
--
-- Backfill: none here. The API adopts a legacy consumer the first time its owner calls with a
-- profile token (it sets owner_profile_id on the consumer that already carries one of that
-- profile's Bungie membership ids), so no mapping table is needed in this database. A person
-- who linked two Bungie accounts that each had a consumer keeps the older one adopted; the other
-- stays keyed by its Bungie id and can be retired by hand.
ALTER TABLE "api_access"."consumer" ADD COLUMN IF NOT EXISTS "owner_profile_id" TEXT;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'consumer_owner_profile_id_chk') THEN
        ALTER TABLE "api_access"."consumer"
            ADD CONSTRAINT "consumer_owner_profile_id_chk"
            CHECK ("owner_profile_id" IS NULL OR "owner_profile_id" LIKE 'prf\_%');
    END IF;
END
$$;

-- One self-serve consumer per profile, mirroring idx_consumer_self_serve_owner.
CREATE UNIQUE INDEX IF NOT EXISTS "idx_consumer_self_serve_profile_owner"
    ON "api_access"."consumer" ("owner_profile_id")
    WHERE "kind" = 'third_party' AND "owner_profile_id" IS NOT NULL;
