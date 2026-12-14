-- +goose Up
-- Private, stable token for a chat's calendar feed link. The calendar function
-- looks the chat up by (bot_id, calendar_token) on every fetch, so /settime and
-- language changes reach subscribed calendars without a new link. Nullable and
-- unused by older revisions, so the change is backward-compatible.
ALTER TABLE chats ADD COLUMN IF NOT EXISTS calendar_token TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS chats_bot_calendar_token_key
    ON chats (bot_id, calendar_token)
    WHERE calendar_token IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS chats_bot_calendar_token_key;
ALTER TABLE chats DROP COLUMN IF EXISTS calendar_token;
