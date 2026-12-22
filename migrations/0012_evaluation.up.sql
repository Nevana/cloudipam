-- 0012_evaluation: the latest alert evaluation, written by the replica that
-- runs the workers and read by API replicas that do not evaluate themselves
-- (IPAM_WORKERS=false), so every replica serves the same /v1/status and
-- /v1/alerts. One row; the result is the evaluator's output as JSON.
CREATE TABLE ipam.evaluation (
    id           boolean     PRIMARY KEY DEFAULT true CONSTRAINT evaluation_single_row CHECK (id),
    result       jsonb       NOT NULL CONSTRAINT evaluation_object CHECK (jsonb_typeof(result) = 'object'),
    evaluated_at timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
