CREATE TABLE IF NOT EXISTS jobs (
  id uuid PRIMARY KEY,
  idempotency_key text NOT NULL UNIQUE,
  digest text NOT NULL,
  status text NOT NULL CHECK (status IN ('pending','processing','waiting_review','completed','rejected')),
  version bigint NOT NULL CHECK (version > 0),
  state jsonb NOT NULL,
  lease_until timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS claimable_jobs ON jobs (created_at)
  WHERE status IN ('pending','processing');

CREATE TABLE IF NOT EXISTS job_images (
  job_id uuid PRIMARY KEY REFERENCES jobs(id),
  data bytea NOT NULL,
  expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS image_expiry ON job_images (expires_at);
