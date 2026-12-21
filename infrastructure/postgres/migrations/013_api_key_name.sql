-- A label the owner gives each key, so keys can be told apart in the self-serve list.
-- Nullable: keys created before this column existed have no name.
ALTER TABLE "api_access"."key" ADD COLUMN IF NOT EXISTS "name" TEXT;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'key_name_len_chk') THEN
        ALTER TABLE "api_access"."key"
            ADD CONSTRAINT "key_name_len_chk" CHECK ("name" IS NULL OR char_length("name") BETWEEN 1 AND 60);
    END IF;
END
$$;
