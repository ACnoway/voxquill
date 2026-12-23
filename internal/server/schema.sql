CREATE TABLE IF NOT EXISTS accounts (
 username text PRIMARY KEY,
 password_hash bytea NOT NULL,
 api_key_hash bytea UNIQUE
);
CREATE TABLE IF NOT EXISTS sessions (
 digest bytea PRIMARY KEY,
 owner text NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
 expires timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS voices (
 id text PRIMARY KEY,
 owner text NOT NULL REFERENCES accounts(username),
 name text NOT NULL,
 transcript text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(owner,id)
);
CREATE TABLE IF NOT EXISTS nodes (
 name text PRIMARY KEY,
 seen timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS jobs (
 seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 id text UNIQUE NOT NULL,
 owner text NOT NULL REFERENCES accounts(username),
 request jsonb NOT NULL,
 voice_id text,
 transcript text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','done','failed','cancelled')),
 stage text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',
 node text,
 lease text,
 deadline timestamptz,
 attempts int NOT NULL DEFAULT 0,
 artifact text,
 seconds float8 NOT NULL DEFAULT 0,
 FOREIGN KEY (owner,voice_id) REFERENCES voices(owner,id),
 CHECK ((state = 'done') = (artifact IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS jobs_by_owner ON jobs(owner,seq DESC);
CREATE INDEX IF NOT EXISTS jobs_ready ON jobs(seq) WHERE state='queued';
CREATE INDEX IF NOT EXISTS running_jobs ON jobs(deadline) WHERE state='running';

-- An existing PostgreSQL installation has no trusted role information.
-- Never promote an arbitrary old account automatically.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS admin boolean NOT NULL DEFAULT false;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS disabled boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS worker_keys (
 name text PRIMARY KEY,
 digest bytea NOT NULL UNIQUE
);
