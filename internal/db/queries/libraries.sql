-- name: ListLibraries :many
SELECT id, name, root_path, read_only
FROM libraries
ORDER BY name, id;

-- name: SetLibraryReadOnly :one
UPDATE libraries
SET read_only = $2
WHERE id = $1
RETURNING id, name, root_path, read_only;
