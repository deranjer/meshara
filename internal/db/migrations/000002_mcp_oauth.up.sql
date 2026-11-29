CREATE TABLE mcp_clients (
    id text PRIMARY KEY,
    name text NOT NULL,
    redirect_uris text[] NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE mcp_codes (
    hash bytea PRIMARY KEY,
    client_id text NOT NULL REFERENCES mcp_clients ON DELETE CASCADE,
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    redirect_uri text NOT NULL,
    challenge text NOT NULL,
    writable boolean NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE TABLE mcp_connections (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    client_id text NOT NULL REFERENCES mcp_clients ON DELETE CASCADE,
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    writable boolean NOT NULL,
    access_hash bytea NOT NULL UNIQUE,
    access_expires timestamptz NOT NULL,
    refresh_hash bytea NOT NULL UNIQUE,
    refresh_expires timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mcp_connections_user_idx ON mcp_connections (user_id, id);
