CREATE TABLE libraries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (btrim(name) <> ''),
    root_path text NOT NULL UNIQUE CHECK (btrim(root_path) <> ''),
    read_only boolean NOT NULL DEFAULT true
);
