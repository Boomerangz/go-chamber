ALTER TABLE native_runtime_settings
	ADD COLUMN persistent_shell INTEGER NOT NULL DEFAULT 0 CHECK (persistent_shell IN (0, 1));
