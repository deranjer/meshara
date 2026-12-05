-- name: CreateLibrary :one
INSERT INTO libraries (name, root_path, read_only) VALUES ($1, $2, $3) RETURNING *;

-- name: GetLibrary :one
SELECT * FROM libraries WHERE id = $1;

-- name: StartScan :one
INSERT INTO scan_jobs (library_id, status) VALUES ($1, 'running') RETURNING *;

-- name: ScanProgress :exec
UPDATE scan_jobs SET checked = $2 WHERE id = $1 AND status = 'running';

-- name: EndScan :exec
UPDATE scan_jobs SET status = $2, checked = $3, detail = $4, finished_at = now() WHERE id = $1;

-- name: LatestScan :one
SELECT * FROM scan_jobs WHERE library_id = $1 ORDER BY id DESC LIMIT 1;

-- name: ScanCatalogCounts :one
SELECT count(*) FILTER (WHERE NOT p.deleted) AS visible_projects,
       count(*) FILTER (WHERE p.deleted) AS deleted_projects
FROM projects p
WHERE p.library_id = $1
    AND (EXISTS (SELECT 1 FROM files f WHERE f.project_id = p.id AND NOT f.missing)
         OR EXISTS (SELECT 1 FROM file_trash WHERE project_id = p.id));

-- name: MarkMissing :exec
UPDATE files SET missing = true WHERE library_id = $1 AND NOT missing;

-- name: EnsureProject :one
INSERT INTO projects (library_id, grouping_key, title) VALUES ($1, $2, $3)
ON CONFLICT (library_id, grouping_key) DO UPDATE SET grouping_key = EXCLUDED.grouping_key
RETURNING id;

-- name: RefreshFile :exec
INSERT INTO files (library_id, project_id, relative_path, kind, size_bytes, modified_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (library_id, relative_path) DO UPDATE SET kind = EXCLUDED.kind,
    size_bytes = EXCLUDED.size_bytes, modified_at = EXCLUDED.modified_at, missing = false,
    version_note = CASE WHEN files.size_bytes = EXCLUDED.size_bytes AND files.modified_at = EXCLUDED.modified_at
        THEN files.version_note ELSE '' END;

-- name: GetProject :one
SELECT * FROM projects WHERE id = $1 AND NOT deleted;

-- name: SearchProjects :many
SELECT p.*, summary.file_count, summary.formats,
    COALESCE(summary.selected_cover, CASE WHEN p.cover_icon = '' THEN summary.auto_cover END, 0)::bigint AS preview_file_id,
    to_json(COALESCE((
    SELECT array_agg(f.relative_path ORDER BY f.relative_path)
    FROM files f
    WHERE f.project_id = p.id AND NOT f.missing AND sqlc.arg(term)::text <> ''
        AND strpos(regexp_replace(lower(f.relative_path), '([0-9])p(?=[0-9])', '\1.', 'g'),
            regexp_replace(lower(sqlc.arg(term)::text), '([0-9])p(?=[0-9])', '\1.', 'g')) > 0
), '{}'::text[]))::text AS matched_files
FROM projects p
CROSS JOIN LATERAL (
    SELECT count(*) AS file_count,
        COALESCE(array_agg(DISTINCT f.kind ORDER BY f.kind)
            FILTER (WHERE f.kind IN ('3mf', 'stl', 'obj', 'step', 'stp', 'igs', 'iges', 'ply', 'amf', 'off', 'fbx', 'blend',
                'gltf', 'glb', 'sc', 'scad', 'f3d', 'fcstd', 'sldprt', 'sldasm', 'ipt', 'x_t', '3ds', 'dae', 'wrl',
                'gcode', 'gco', 'bgcode', 'ctb', 'goo')), '{}'::text[])::text[] AS formats,
        min(f.id) FILTER (WHERE f.id = p.cover_file_id AND f.kind IN ('png', 'jpg', 'jpeg', 'webp', 'gif', '3mf', 'stl', 'sc')) AS selected_cover,
        (array_agg(f.id ORDER BY f.relative_path, f.id) FILTER (WHERE f.kind IN ('png', 'jpg', 'jpeg', 'webp', 'gif')))[1] AS auto_cover
    FROM files f WHERE f.project_id = p.id AND NOT f.missing
) summary
WHERE (sqlc.arg(library)::bigint = 0 OR p.library_id = sqlc.arg(library))
    AND NOT p.deleted
    AND (summary.file_count > 0 OR EXISTS (SELECT 1 FROM file_trash WHERE project_id = p.id))
    AND (sqlc.arg(tag)::text = '' OR sqlc.arg(tag)::text = ANY(p.tags))
    AND (sqlc.arg(collection)::text = '' OR sqlc.arg(collection)::text = ANY(p.collections))
    AND (sqlc.arg(print_status)::text = '' OR p.print_status = sqlc.arg(print_status)::text)
    AND (sqlc.arg(format)::text = '' OR sqlc.arg(format)::text = ANY(summary.formats))
    AND (strpos(lower(concat_ws(' ', p.title, p.notes, p.print_notes, array_to_string(p.tags, ' '))), lower(sqlc.arg(term)::text)) > 0
        OR sqlc.arg(term)::text = ''
        OR EXISTS (SELECT 1 FROM files f WHERE f.project_id = p.id AND NOT f.missing
            AND strpos(regexp_replace(lower(f.relative_path), '([0-9])p(?=[0-9])', '\1.', 'g'),
                regexp_replace(lower(sqlc.arg(term)::text), '([0-9])p(?=[0-9])', '\1.', 'g')) > 0))
ORDER BY CASE WHEN sqlc.arg(sort)::text = 'newest' THEN p.id END DESC,
    CASE WHEN sqlc.arg(sort)::text = 'files' THEN summary.file_count END DESC,
    CASE WHEN sqlc.arg(sort)::text = 'title-desc' THEN lower(p.title) END DESC,
    lower(p.title), p.id LIMIT 100 OFFSET sqlc.arg(page_offset)::integer;

-- name: ProjectFacets :one
WITH visible AS (
    SELECT p.id, p.tags, p.collections FROM projects p
    WHERE NOT p.deleted AND (sqlc.arg(library)::bigint = 0 OR p.library_id = sqlc.arg(library)::bigint)
        AND (EXISTS (SELECT 1 FROM files f WHERE f.project_id = p.id AND NOT f.missing)
             OR EXISTS (SELECT 1 FROM file_trash WHERE project_id = p.id))
)
SELECT ARRAY(SELECT DISTINCT value FROM visible, unnest(tags) AS value WHERE value <> '' ORDER BY value)::text[] AS tags,
       ARRAY(SELECT DISTINCT value FROM visible, unnest(collections) AS value WHERE value <> '' ORDER BY value)::text[] AS collections;

-- name: ProjectFiles :many
SELECT * FROM files WHERE project_id = $1 ORDER BY relative_path;

-- name: GetFile :one
SELECT f.* FROM files f JOIN projects p ON p.id = f.project_id WHERE f.id = $1 AND NOT p.deleted;

-- name: LockFile :one
SELECT f.* FROM files f JOIN projects p ON p.id = f.project_id WHERE f.id = $1 AND NOT p.deleted FOR UPDATE OF f;

-- name: EditProject :execrows
UPDATE projects SET title = $2, creator = $3, source_url = $4, notes = $5, tags = $6,
    collections = $7, print_status = $8, print_notes = $9, cover_file_id = $10, cover_icon = $11
WHERE projects.id = $1 AND NOT deleted AND ($10::bigint IS NULL OR EXISTS (SELECT 1 FROM files WHERE files.id = $10 AND project_id = projects.id AND NOT missing AND kind IN ('png', 'jpg', 'jpeg', 'webp', 'gif', '3mf', 'stl', 'sc')));

-- name: EditFile :execrows
UPDATE files SET label = $2, project_id = $3 WHERE files.id = $1
    AND EXISTS (SELECT 1 FROM projects WHERE projects.id = $3 AND projects.library_id = files.library_id AND NOT deleted);

-- name: ClearMovedCover :exec
UPDATE projects SET cover_file_id = NULL WHERE cover_file_id = $1 AND id <> $2;
