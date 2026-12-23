CREATE TABLE IF NOT EXISTS accounts (
 username text PRIMARY KEY,
 password_hash blob NOT NULL,
 api_key_hash blob UNIQUE,
 admin boolean NOT NULL DEFAULT false,
 disabled boolean NOT NULL DEFAULT false
);
CREATE TABLE IF NOT EXISTS sessions (
 digest blob PRIMARY KEY,
 owner text NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
 expires datetime NOT NULL
);
CREATE TABLE IF NOT EXISTS voices (
 id text PRIMARY KEY,
 owner text NOT NULL REFERENCES accounts(username),
 name text NOT NULL,
 transcript text NOT NULL,
 created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP,
 UNIQUE(owner,id)
);
CREATE TABLE IF NOT EXISTS nodes (
 name text PRIMARY KEY,
 seen datetime NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS jobs (
 seq integer PRIMARY KEY AUTOINCREMENT,
 id text UNIQUE NOT NULL,
 owner text NOT NULL REFERENCES accounts(username),
 request text NOT NULL CHECK(json_valid(request)),
 voice_id text,
 transcript text NOT NULL DEFAULT '',
 created_at datetime NOT NULL DEFAULT CURRENT_TIMESTAMP,
 state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','done','failed','cancelled')),
 stage text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',
 node text,
 lease text,
 deadline datetime,
 attempts int NOT NULL DEFAULT 0,
 artifact text,
 seconds real NOT NULL DEFAULT 0,
 FOREIGN KEY (owner,voice_id) REFERENCES voices(owner,id),
 CHECK ((state = 'done') = (artifact IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS jobs_by_owner ON jobs(owner,seq DESC);
CREATE INDEX IF NOT EXISTS jobs_ready ON jobs(seq) WHERE state='queued';
CREATE INDEX IF NOT EXISTS running_jobs ON jobs(deadline) WHERE state='running';

CREATE TABLE IF NOT EXISTS worker_keys (
 name text PRIMARY KEY,
 digest blob NOT NULL UNIQUE
);
