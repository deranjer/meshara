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
    notes text NOT NULL DEFAULT ''
);
CREATE INDEX print_runs_project_idx ON print_runs (project_id, printed_at DESC, id DESC);
