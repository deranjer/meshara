ALTER TABLE print_runs ADD COLUMN slicer_settings jsonb;

CREATE TABLE file_trash (
    token text PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES projects ON DELETE CASCADE,
    file_path text NOT NULL,
    kind text NOT NULL,
    label text NOT NULL,
    size_bytes bigint NOT NULL,
    modified_at timestamptz NOT NULL,
    replaced boolean NOT NULL,
    trashed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX file_trash_project_idx ON file_trash(project_id, trashed_at DESC, token);
