-- RaidHub Services - website application data (vanity URLs, badges, PGCR reports, multis).
-- These tables replace the website's SQLite database. They describe raids and players, not sign-in,
-- so they live next to the other application data and are served by the API.
-- Additive: nothing existing is altered. The website's rows are imported by hand before any API
-- route reads them.
--
-- Membership ids are plain BIGINTs with no foreign key to core.player: a vanity or a report may
-- name a player RaidHub has not crawled yet, and the website's rows predate any such constraint.

CREATE SCHEMA IF NOT EXISTS "site";

-- One row per Destiny account the website knows about (the website's destiny_profile).
-- bungie_membership_id is the Bungie account the Destiny account was linked under, and is_primary
-- marks the account that stands for that person on their profile page. Rows created by an admin
-- setting a vanity for someone who never signed in have neither.
CREATE TABLE IF NOT EXISTS "site"."destiny_account" (
    "destiny_membership_id" BIGINT PRIMARY KEY,
    "destiny_membership_type" INTEGER NOT NULL,
    "bungie_membership_id" BIGINT,
    "is_primary" BOOLEAN NOT NULL DEFAULT false,
    "vanity" TEXT,
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    "updated_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    CONSTRAINT "destiny_account_vanity_key" UNIQUE ("vanity"),
    CONSTRAINT "destiny_account_vanity_chk" CHECK (
        "vanity" IS NULL OR ("vanity" = lower("vanity") AND char_length("vanity") BETWEEN 1 AND 64)
    ),
    CONSTRAINT "destiny_account_primary_needs_bungie_chk" CHECK (NOT "is_primary" OR "bungie_membership_id" IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS "idx_destiny_account_bungie_membership_id"
    ON "site"."destiny_account" ("bungie_membership_id")
    WHERE "bungie_membership_id" IS NOT NULL;

CREATE TABLE IF NOT EXISTS "site"."badge" (
    "id" TEXT PRIMARY KEY,
    "name" TEXT NOT NULL,
    "description" TEXT NOT NULL,
    "icon" TEXT NOT NULL,
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    CONSTRAINT "badge_id_len_chk" CHECK (char_length("id") BETWEEN 1 AND 64)
);

-- Badges belong to the person who signed in, so they are keyed by Bungie account and shown on
-- every Destiny account linked under it.
CREATE TABLE IF NOT EXISTS "site"."badge_award" (
    "badge_id" TEXT NOT NULL,
    "bungie_membership_id" BIGINT NOT NULL,
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    PRIMARY KEY ("badge_id", "bungie_membership_id"),
    CONSTRAINT "badge_award_badge_fkey" FOREIGN KEY ("badge_id") REFERENCES "site"."badge" ("id") ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS "idx_badge_award_bungie_membership_id"
    ON "site"."badge_award" ("bungie_membership_id");

-- A player's report that an activity was cheated. status moves once, from PENDING to a closed state.
CREATE TABLE IF NOT EXISTS "site"."pgcr_report" (
    "report_id" BIGSERIAL PRIMARY KEY,
    "instance_id" BIGINT NOT NULL,
    "categories" TEXT[] NOT NULL,
    "heuristics" TEXT[] NOT NULL DEFAULT '{}',
    "players" TEXT[] NOT NULL,
    "explanation" TEXT NOT NULL,
    "status" TEXT NOT NULL DEFAULT 'PENDING',
    "is_reporter_in_instance" BOOLEAN NOT NULL,
    "reporter_membership_id" BIGINT NOT NULL,
    "closed_by_membership_id" BIGINT,
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    "closed_at" TIMESTAMPTZ(3),
    CONSTRAINT "pgcr_report_status_chk" CHECK ("status" IN ('PENDING', 'ACCEPTED', 'REJECTED')),
    CONSTRAINT "pgcr_report_closed_chk" CHECK (("status" = 'PENDING') = ("closed_at" IS NULL))
);

CREATE INDEX IF NOT EXISTS "idx_pgcr_report_created_at" ON "site"."pgcr_report" ("created_at" DESC);
CREATE INDEX IF NOT EXISTS "idx_pgcr_report_instance_id" ON "site"."pgcr_report" ("instance_id");
CREATE INDEX IF NOT EXISTS "idx_pgcr_report_reporter" ON "site"."pgcr_report" ("reporter_membership_id", "created_at" DESC);

-- A named, owner-curated set of instances shared by link. ids are ULIDs, which the website already issues.
CREATE TABLE IF NOT EXISTS "site"."multi" (
    "id" TEXT PRIMARY KEY,
    "owner_membership_id" BIGINT NOT NULL,
    "name" TEXT NOT NULL,
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    "updated_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    CONSTRAINT "multi_id_chk" CHECK ("id" ~ '^[0-9A-HJKMNP-TV-Z]{26}$'),
    CONSTRAINT "multi_name_len_chk" CHECK (char_length("name") BETWEEN 2 AND 100)
);

CREATE INDEX IF NOT EXISTS "idx_multi_owner_membership_id" ON "site"."multi" ("owner_membership_id");

CREATE TABLE IF NOT EXISTS "site"."multi_instance" (
    "multi_id" TEXT NOT NULL,
    "instance_id" BIGINT NOT NULL,
    "created_at" TIMESTAMPTZ(3) NOT NULL DEFAULT NOW(),
    PRIMARY KEY ("multi_id", "instance_id"),
    CONSTRAINT "multi_instance_multi_fkey" FOREIGN KEY ("multi_id") REFERENCES "site"."multi" ("id") ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS "idx_multi_instance_instance_id" ON "site"."multi_instance" ("instance_id");

-- readonly backs the API's reader pool and raidhub_user its writer pool. Each is granted only when
-- the role exists, because a local database has no raidhub_user.
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'readonly') THEN
        GRANT USAGE ON SCHEMA "site" TO readonly;
        GRANT SELECT ON ALL TABLES IN SCHEMA "site" TO readonly;
        ALTER DEFAULT PRIVILEGES IN SCHEMA "site" GRANT SELECT ON TABLES TO readonly;
    END IF;

    IF EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'raidhub_user') THEN
        GRANT USAGE ON SCHEMA "site" TO raidhub_user;
        GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA "site" TO raidhub_user;
        GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA "site" TO raidhub_user;
        ALTER DEFAULT PRIVILEGES IN SCHEMA "site" GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO raidhub_user;
        ALTER DEFAULT PRIVILEGES IN SCHEMA "site" GRANT USAGE, SELECT ON SEQUENCES TO raidhub_user;
    END IF;
END
$$;
