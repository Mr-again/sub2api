CREATE TABLE IF NOT EXISTS feishu_notifications (
    id integer PRIMARY KEY CHECK (id = 1),
    config jsonb NOT NULL DEFAULT '{}',
    state jsonb NOT NULL DEFAULT '{}'
);
INSERT INTO feishu_notifications (id) VALUES (1) ON CONFLICT DO NOTHING;
