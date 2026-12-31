package store

import (
	"context"
	_ "embed"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"selfagent/internal/receipt"
)

//go:embed schema.sql
var schema string

type Postgres struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, dsn string) (*Postgres, error) {
	p, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if _, err = p.Exec(ctx, schema); err != nil {
		p.Close()
		return nil, err
	}
	return &Postgres{pool: p}, nil
}

func (p *Postgres) Close() { p.pool.Close() }

func (p *Postgres) Create(ctx context.Context, in Input) (receipt.Job, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return receipt.Job{}, err
	}
	defer tx.Rollback(ctx)
	j := in.Job
	tag, err := tx.Exec(ctx, `INSERT INTO jobs(id,idempotency_key,digest,status,version,state)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(idempotency_key) DO NOTHING`,
		j.ID, in.Key, in.Digest, j.Status, j.Version, j.State)
	if err != nil {
		return receipt.Job{}, err
	}
	if tag.RowsAffected() == 0 {
		var digest string
		// Never merge a fresh budget into a previous submission's snapshot.
		j = receipt.Job{}
		err = tx.QueryRow(ctx, `SELECT id::text,status,version,state,digest FROM jobs WHERE idempotency_key=$1`, in.Key).Scan(&j.ID, &j.Status, &j.Version, &j.State, &digest)
		if err != nil {
			return receipt.Job{}, err
		}
		if digest != in.Digest {
			return receipt.Job{}, receipt.ErrConflict
		}
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO job_images(job_id,data,expires_at) VALUES($1,$2,$3)`, j.ID, in.Image, in.Expires)
		if err != nil {
			return receipt.Job{}, err
		}
	}
	return j, tx.Commit(ctx)
}

func scanJob(row pgx.Row) (receipt.Job, error) {
	var j receipt.Job
	err := row.Scan(&j.ID, &j.Status, &j.Version, &j.State)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return j, err
}

func (p *Postgres) Get(ctx context.Context, id string) (receipt.Job, error) {
	return scanJob(p.pool.QueryRow(ctx, `SELECT id::text,status,version,state FROM jobs WHERE id=$1`, id))
}

func (p *Postgres) Image(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := p.pool.QueryRow(ctx, `SELECT data FROM job_images WHERE job_id=$1 AND expires_at>now()`, id).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return data, err
}

func (p *Postgres) Claim(ctx context.Context) (receipt.Job, error) {
	return scanJob(p.pool.QueryRow(ctx, `WITH next_job AS (
  SELECT id FROM jobs WHERE state->>'rules'=$1 AND
   (status='pending' OR (status='processing' AND lease_until<=now()))
  ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED
 )
 UPDATE jobs j SET status='processing',version=version+1,
 lease_until=now()+$2*interval '1 second',updated_at=now()
 FROM next_job n WHERE j.id=n.id RETURNING j.id::text,j.status,j.version,j.state`, receipt.RulesVersion, Lease.Seconds()))
}

// The job row contains the assessment, review and unique final result in one atomic snapshot.
func (p *Postgres) Save(ctx context.Context, j *receipt.Job) error {
	return p.save(ctx, j, previousStatus(j))
}

func (p *Postgres) save(ctx context.Context, j *receipt.Job, from string) error {
	tag, err := p.pool.Exec(ctx, `UPDATE jobs SET state=$1,status=$2,version=version+1,updated_at=now(),
 lease_until=CASE WHEN $2='processing' THEN lease_until ELSE NULL END
 WHERE id=$3 AND version=$4 AND status=$5 AND (status!='processing' OR lease_until>clock_timestamp())`,
		j.State, j.Status, j.ID, j.Version, from)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return receipt.ErrConflict
	}
	j.Version++
	return nil
}

func (p *Postgres) PurgeImages(ctx context.Context) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM job_images WHERE expires_at<=now()`)
	return err
}
