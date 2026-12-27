-- 0033_import_jobs: large imports run in the background, because they take
-- longer than a request may. Reports are kept for a day.

CREATE TABLE ipam.import_jobs (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid        REFERENCES ipam.users (id) ON DELETE CASCADE,
    status       text        NOT NULL DEFAULT 'running'
        CONSTRAINT import_jobs_status CHECK (status IN ('running', 'succeeded', 'failed')),
    dry_run      boolean     NOT NULL,
    total        integer     NOT NULL,
    done         integer     NOT NULL DEFAULT 0,
    result       json,       -- the import report; NULL while running and after an interruption
    error        text,       -- why there is no report
    created_at   timestamptz NOT NULL DEFAULT now(),
    -- The server that runs the job renews this; a job whose server is gone counts as failed.
    heartbeat_at timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    CONSTRAINT import_jobs_finished CHECK ((status = 'running') = (finished_at IS NULL))
);

-- One at a time: a large import holds row locks and a good part of a replica's memory.
CREATE UNIQUE INDEX import_jobs_one_running ON ipam.import_jobs ((true)) WHERE status = 'running';
