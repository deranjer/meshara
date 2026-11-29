ALTER TABLE projects ADD COLUMN cover_icon text NOT NULL DEFAULT ''
    CHECK (cover_icon IN ('', '3mf', 'stl', 'obj', 'step', 'iges', 'cad', 'mesh', 'gcode'));
