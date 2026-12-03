ALTER TABLE scheduled_runs ADD COLUMN existing_session INTEGER NOT NULL DEFAULT 0;
ALTER TABLE message_queue ADD COLUMN scheduled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE message_queue ADD COLUMN goal_budget INTEGER;
