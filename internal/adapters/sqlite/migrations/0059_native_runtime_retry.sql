ALTER TABLE native_runtime_settings ADD COLUMN retry_max_attempts INTEGER NOT NULL DEFAULT 3 CHECK (retry_max_attempts BETWEEN 1 AND 5);
