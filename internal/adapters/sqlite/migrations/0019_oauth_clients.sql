-- Clients that registered themselves for OAuth. redirect_uris is a JSON
-- array; created is in Unix nanoseconds.
CREATE TABLE oauth_clients (
  id            TEXT PRIMARY KEY,
  name          TEXT NOT NULL,
  redirect_uris TEXT NOT NULL,
  created       INTEGER NOT NULL
) WITHOUT ROWID;

CREATE INDEX oauth_tokens_client ON oauth_tokens (client);
