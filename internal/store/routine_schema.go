package store

const routineSchema = `
CREATE TABLE routine_runs (
  routine_id TEXT NOT NULL,
  scheduled_at INTEGER NOT NULL,
  routine_name TEXT NOT NULL,
  task_id TEXT NOT NULL UNIQUE REFERENCES tasks(id) ON DELETE CASCADE,
  attempts INTEGER NOT NULL DEFAULT 1 CHECK(attempts > 0),
  retry_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(routine_id, scheduled_at)
);
CREATE INDEX routine_runs_retry ON routine_runs(retry_at) WHERE retry_at > 0;

INSERT INTO routine_runs(routine_id,scheduled_at,routine_name,task_id)
  SELECT r.id,unixepoch(substr(t.client_request_id,length(r.id)+19)),r.name,t.id
  FROM tasks t JOIN routines r
    ON r.id=substr(t.client_request_id,18,instr(substr(t.client_request_id,18),':')-1)
    AND r.bot_id=t.bot_id
  WHERE t.client_request_id GLOB 'internal:routine:*'
    AND unixepoch(substr(t.client_request_id,length(r.id)+19)) IS NOT NULL;
`
