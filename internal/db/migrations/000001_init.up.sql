CREATE TABLE libraries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (btrim(name) <> ''),
    root_path text NOT NULL UNIQUE CHECK (btrim(root_path) <> ''),
    read_only boolean NOT NULL DEFAULT true
);

CREATE TABLE projects (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    library_id bigint NOT NULL REFERENCES libraries ON DELETE CASCADE,
    grouping_key text NOT NULL,
    title text NOT NULL,
    creator text NOT NULL DEFAULT '',
    source_url text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    tags text[] NOT NULL DEFAULT '{}',
    collections text[] NOT NULL DEFAULT '{}',
    print_status text NOT NULL DEFAULT '',
    print_notes text NOT NULL DEFAULT '',
    cover_file_id bigint,
    cover_icon text NOT NULL DEFAULT '' CHECK (cover_icon IN ('', '3mf', 'stl', 'obj', 'step', 'iges', 'cad', 'mesh', 'gcode')),
    deleted boolean NOT NULL DEFAULT false,
    UNIQUE (library_id, grouping_key),
    UNIQUE (library_id, id)
);

CREATE TABLE files (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    library_id bigint NOT NULL REFERENCES libraries ON DELETE CASCADE,
    project_id bigint NOT NULL,
    relative_path text NOT NULL,
    kind text NOT NULL,
    size_bytes bigint NOT NULL,
    modified_at timestamptz NOT NULL,
    missing boolean NOT NULL DEFAULT false,
    label text NOT NULL DEFAULT '',
    track_versions boolean NOT NULL DEFAULT false,
    version_note text NOT NULL DEFAULT '',
    UNIQUE (library_id, relative_path),
    FOREIGN KEY (library_id, project_id) REFERENCES projects (library_id, id)
);
CREATE INDEX files_project_idx ON files (project_id);
ALTER TABLE projects ADD FOREIGN KEY (cover_file_id) REFERENCES files ON DELETE SET NULL;

CREATE TABLE scan_jobs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    library_id bigint NOT NULL REFERENCES libraries ON DELETE CASCADE,
    status text NOT NULL CHECK (status IN ('running', 'finished', 'failed')),
    checked integer NOT NULL DEFAULT 0,
    detail text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
CREATE UNIQUE INDEX scan_jobs_running_idx ON scan_jobs (library_id) WHERE status = 'running';

CREATE TABLE users (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    role text NOT NULL CHECK (role IN ('admin', 'viewer')),
    disabled boolean NOT NULL DEFAULT false
);

CREATE TABLE user_sessions (
    token_hash bytea PRIMARY KEY,
    user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX user_sessions_user_id_idx ON user_sessions (user_id);

CREATE TABLE print_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES projects ON DELETE CASCADE,
    file_id bigint REFERENCES files ON DELETE SET NULL,
    file_path text NOT NULL,
    file_modified_at timestamptz NOT NULL,
    file_size_bytes bigint NOT NULL,
    printed_at timestamptz NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('success', 'failed', 'partial')),
    printer text NOT NULL DEFAULT '',
    filament text NOT NULL DEFAULT '',
    notes text NOT NULL DEFAULT '',
    slicer_settings jsonb
);
CREATE INDEX print_runs_project_idx ON print_runs (project_id, printed_at DESC, id DESC);

CREATE TABLE file_trash (
    token text PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES projects ON DELETE CASCADE,
    file_path text NOT NULL,
    kind text NOT NULL,
    label text NOT NULL,
    size_bytes bigint NOT NULL,
    modified_at timestamptz NOT NULL,
    replaced boolean NOT NULL,
    trashed_at timestamptz NOT NULL DEFAULT now(),
    version_file_id bigint REFERENCES files(id) ON DELETE SET NULL,
    version_note text NOT NULL DEFAULT ''
);
CREATE INDEX file_trash_project_idx ON file_trash(project_id, trashed_at DESC, token);

CREATE INDEX file_trash_version_idx ON file_trash(version_file_id, trashed_at DESC, token)
    WHERE version_file_id IS NOT NULL;

CREATE FUNCTION move_file_versions() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE file_trash SET project_id = NEW.project_id WHERE version_file_id = NEW.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER file_versions_follow_file
AFTER UPDATE OF project_id ON files
FOR EACH ROW WHEN (OLD.project_id IS DISTINCT FROM NEW.project_id)
EXECUTE FUNCTION move_file_versions();
