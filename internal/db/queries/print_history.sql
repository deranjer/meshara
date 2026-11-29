-- name: ListPrintRuns :many
SELECT sqlc.embed(print_runs), COALESCE((
    SELECT t.token FROM file_trash t WHERE t.version_file_id = print_runs.file_id
    AND t.modified_at = print_runs.file_modified_at AND t.size_bytes = print_runs.file_size_bytes
    ORDER BY t.trashed_at DESC, t.token LIMIT 1
), '')::text AS version_token
FROM print_runs JOIN projects ON print_runs.project_id = projects.id
WHERE print_runs.project_id = $1 AND NOT projects.deleted
ORDER BY printed_at DESC, print_runs.id DESC LIMIT 100 OFFSET sqlc.arg(page_offset)::integer;

-- name: AddPrintRun :one
INSERT INTO print_runs (project_id, file_id, file_path, file_modified_at, file_size_bytes, printed_at, outcome, printer, filament, notes, slicer_settings)
SELECT f.project_id, f.id, f.relative_path, f.modified_at, f.size_bytes, $3, $4, $5, $6, $7, sqlc.arg(slicer_settings)::jsonb
FROM files f JOIN projects p ON f.project_id = p.id
WHERE f.project_id = $1 AND f.id = $2 AND NOT f.missing AND NOT p.deleted
    AND f.modified_at = sqlc.arg(expected_modified)::timestamptz AND f.size_bytes = sqlc.arg(expected_size)::bigint
RETURNING *;

-- name: DeletePrintRun :execrows
DELETE FROM print_runs r USING projects p
WHERE r.project_id = $1 AND r.id = $2 AND p.id = r.project_id AND NOT p.deleted;
