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
    UNIQUE (library_id, relative_path),
    FOREIGN KEY (library_id, project_id) REFERENCES projects (library_id, id)
);
CREATE INDEX files_project_idx ON files (project_id);
ALTER TABLE projects ADD COLUMN cover_file_id bigint REFERENCES files ON DELETE SET NULL;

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
