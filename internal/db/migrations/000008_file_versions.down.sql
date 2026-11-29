DROP TRIGGER file_versions_follow_file ON files;
DROP FUNCTION move_file_versions();
DROP INDEX file_trash_version_idx;
ALTER TABLE file_trash DROP COLUMN version_note, DROP COLUMN version_file_id;
ALTER TABLE files DROP COLUMN version_note, DROP COLUMN track_versions;
