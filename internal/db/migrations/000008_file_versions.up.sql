ALTER TABLE files ADD COLUMN track_versions boolean NOT NULL DEFAULT false;
ALTER TABLE files ADD COLUMN version_note text NOT NULL DEFAULT '';
ALTER TABLE file_trash ADD COLUMN version_file_id bigint REFERENCES files(id) ON DELETE SET NULL;
ALTER TABLE file_trash ADD COLUMN version_note text NOT NULL DEFAULT '';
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
