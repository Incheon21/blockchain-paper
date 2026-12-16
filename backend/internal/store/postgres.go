package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// Postgres is the PostgreSQL implementation (schema: backend/migrations).
type Postgres struct{ pool *pgxpool.Pool }

var _ Store = (*Postgres)(nil)

// NewPostgres connects with a pool.
func NewPostgres(ctx context.Context, url string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	cfg.MaxConns = 10
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }
func (p *Postgres) Close()                         { p.pool.Close() }

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505", "23503", "23514": // unique, foreign key, check
			return fmt.Errorf("%w: %s", ErrConflict, pe.ConstraintName)
		case "55006": // object_in_use
			return ErrInFlight
		}
	}
	return err
}

func (p *Postgres) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Postgres) CreateDraft(ctx context.Context, in DraftInput) error {
	return mapErr(p.inTx(ctx, func(tx pgx.Tx) error {
		// A FAILED, never-committed attempt for the same certificate number
		// blocks the unique key; drop it so the registrar can retry.
		if _, err := tx.Exec(ctx, `
			DELETE FROM diplomas_offchain d
			WHERE d.issuer_msp = $1 AND d.certificate_number = $2 AND d.version = $3 AND d.status = 'PENDING'
			  AND EXISTS (SELECT 1 FROM issuance_outbox o WHERE o.diploma_id = d.diploma_id AND o.state = 'FAILED')
			  AND NOT EXISTS (SELECT 1 FROM issuance_outbox o WHERE o.diploma_id = d.diploma_id AND o.state IN ('DRAFT','ATTESTED','SUBMITTED'))`,
			in.IssuerMSP, in.Claims.CertificateNumber, in.Version); err != nil {
			return err
		}
		var gid int64
		err := tx.QueryRow(ctx, `
			INSERT INTO graduates (nim, name, program, graduation_date, certificate_number, issuer_msp)
			VALUES ($1,$2,$3,$4::date,$5,$6)
			ON CONFLICT (nim) DO UPDATE SET name = EXCLUDED.name, program = EXCLUDED.program,
			    graduation_date = EXCLUDED.graduation_date, certificate_number = EXCLUDED.certificate_number
			WHERE graduates.issuer_msp = EXCLUDED.issuer_msp
			RETURNING id`,
			in.Claims.NIM, in.Claims.Name, in.Claims.Program, in.Claims.GraduationDate, in.Claims.CertificateNumber, in.IssuerMSP).Scan(&gid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict // NIM belongs to another issuer
		}
		if err != nil {
			return err
		}
		var replaces any
		if in.Replaces != "" {
			replaces = in.Replaces
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO diplomas_offchain (diploma_id, issuer_msp, nim, certificate_number, version, status, document_hash, replaces, backfill)
			VALUES ($1,$2,$3,$4,$5,'PENDING',$6,$7,$8)`,
			in.DiplomaID, in.IssuerMSP, in.Claims.NIM, in.Claims.CertificateNumber, in.Version, in.DocumentHash, replaces, in.Backfill); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pdf_blobs (diploma_id, bytes, sha256) VALUES ($1,$2,$3)`, in.DiplomaID, in.PDF, in.DocumentHash); err != nil {
			return err
		}
		var reason any
		if in.ReasonCode != "" {
			reason = in.ReasonCode
		}
		_, err = tx.Exec(ctx, `INSERT INTO issuance_outbox (diploma_id, operation, reason_code, state, challenge) VALUES ($1,$2,$3,'DRAFT',$4)`,
			in.DiplomaID, in.Operation, reason, in.Challenge)
		return err
	}))
}

const outboxSelect = `
	SELECT o.id, o.diploma_id, d.issuer_msp, o.operation, COALESCE(o.reason_code,''), o.state, o.challenge,
	       COALESCE(o.attestation::text,''), COALESCE(o.tx_id,''), COALESCE(o.last_error,''), o.attempts,
	       COALESCE(d.replaces,''), d.document_hash, o.created_at, o.updated_at
	FROM issuance_outbox o JOIN diplomas_offchain d ON d.diploma_id = o.diploma_id`

func scanOutbox(row pgx.Row) (*OutboxRow, error) {
	var o OutboxRow
	var att string
	err := row.Scan(&o.ID, &o.DiplomaID, &o.IssuerMSP, &o.Operation, &o.ReasonCode, &o.State, &o.Challenge, &att, &o.TxID, &o.LastError,
		&o.Attempts, &o.Replaces, &o.DocumentHash, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	if att != "" {
		o.Attestation = []byte(att)
	}
	return &o, nil
}

func (p *Postgres) GetOutbox(ctx context.Context, id string) (*OutboxRow, error) {
	return scanOutbox(p.pool.QueryRow(ctx, outboxSelect+` WHERE o.diploma_id = $1 ORDER BY o.id DESC LIMIT 1`, id))
}

func (p *Postgres) advance(ctx context.Context, sql string, args ...any) error {
	tag, err := p.pool.Exec(ctx, sql, args...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

func (p *Postgres) MarkAttested(ctx context.Context, id string, att []byte) error {
	return p.advance(ctx, `UPDATE issuance_outbox SET state='ATTESTED', attestation=$2::jsonb
		WHERE diploma_id=$1 AND state IN ('DRAFT','ATTESTED','SUBMITTED')`, id, string(att))
}

func (p *Postgres) MarkSubmitted(ctx context.Context, id string) error {
	return p.advance(ctx, `UPDATE issuance_outbox SET state='SUBMITTED', attempts=attempts+1
		WHERE diploma_id=$1 AND state IN ('ATTESTED','SUBMITTED')`, id)
}

func (p *Postgres) MarkCommitted(ctx context.Context, id, txID string, at time.Time) error {
	return mapErr(p.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE issuance_outbox SET state='COMMITTED', tx_id=$2
			WHERE diploma_id=$1 AND state IN ('DRAFT','ATTESTED','SUBMITTED')`, id, txID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrConflict
		}
		var replaces *string
		if err := tx.QueryRow(ctx, `UPDATE diplomas_offchain SET status='ACTIVE', issued_tx_id=$2, issued_at=$3
			WHERE diploma_id=$1 RETURNING replaces`, id, txID, at).Scan(&replaces); err != nil {
			return err
		}
		if replaces != nil {
			if _, err := tx.Exec(ctx, `UPDATE diplomas_offchain SET status='SUPERSEDED', replaced_by=$2 WHERE diploma_id=$1`, *replaces, id); err != nil {
				return err
			}
		}
		return nil
	}))
}

func (p *Postgres) MarkFailed(ctx context.Context, id, reason string) error {
	return mapErr(p.inTx(ctx, func(tx pgx.Tx) error {
		var op string
		err := tx.QueryRow(ctx, `UPDATE issuance_outbox SET state='FAILED', last_error=$2
			WHERE diploma_id=$1 AND state IN ('DRAFT','ATTESTED','SUBMITTED') RETURNING operation`, id, reason).Scan(&op)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		// Never release the PDF of an uncommitted diploma, and do not keep
		// personal data of a failed first issuance.
		if _, err := tx.Exec(ctx, `DELETE FROM pdf_blobs WHERE diploma_id=$1`, id); err != nil {
			return err
		}
		if op == OpIssue {
			_, err = tx.Exec(ctx, `
				DELETE FROM graduates g
				WHERE g.nim = (SELECT nim FROM diplomas_offchain WHERE diploma_id=$1)
				  AND NOT EXISTS (SELECT 1 FROM diplomas_offchain d WHERE d.nim = g.nim AND d.diploma_id <> $1)`, id)
		}
		return err
	}))
}

func (p *Postgres) ListInFlight(ctx context.Context, olderThan time.Time) ([]OutboxRow, error) {
	rows, err := p.pool.Query(ctx, outboxSelect+` WHERE o.state IN ('DRAFT','ATTESTED','SUBMITTED') AND o.updated_at < $1 ORDER BY o.updated_at LIMIT 100`, olderThan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxRow
	for rows.Next() {
		o, err := scanOutbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func (p *Postgres) GetClaims(ctx context.Context, id string) (model.Claims, error) {
	var c model.Claims
	err := p.pool.QueryRow(ctx, `
		SELECT g.name, g.nim, g.program, to_char(g.graduation_date,'YYYY-MM-DD'), g.certificate_number
		FROM diplomas_offchain d JOIN graduates g ON g.nim = d.nim WHERE d.diploma_id=$1`, id).
		Scan(&c.Name, &c.NIM, &c.Program, &c.GraduationDate, &c.CertificateNumber)
	return c, mapErr(err)
}

const diplomaSelect = `
	SELECT d.diploma_id, d.issuer_msp, COALESCE(d.nim,''), COALESCE(g.name,''), d.certificate_number, d.version, d.status,
	       COALESCE((SELECT o.state FROM issuance_outbox o WHERE o.diploma_id = d.diploma_id ORDER BY o.id DESC LIMIT 1),''),
	       d.document_hash, COALESCE(d.issued_tx_id,''), d.issued_at, COALESCE(d.replaces,''), COALESCE(d.replaced_by,''),
	       d.backfill, d.erased_at IS NOT NULL, d.created_at
	FROM diplomas_offchain d LEFT JOIN graduates g ON g.nim = d.nim`

func scanDiploma(row pgx.Row) (*DiplomaRecord, error) {
	var r DiplomaRecord
	err := row.Scan(&r.DiplomaID, &r.IssuerMSP, &r.NIM, &r.HolderName, &r.CertificateNumber, &r.Version, &r.Status, &r.OutboxState,
		&r.DocumentHash, &r.IssuedTxID, &r.IssuedAt, &r.Replaces, &r.ReplacedBy, &r.Backfill, &r.Erased, &r.CreatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	if r.Status != StatusPending {
		r.OutboxState = ""
	}
	return &r, nil
}

func (p *Postgres) listDiplomas(ctx context.Context, where string, args ...any) ([]DiplomaRecord, error) {
	rows, err := p.pool.Query(ctx, diplomaSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiplomaRecord{}
	for rows.Next() {
		r, err := scanDiploma(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (p *Postgres) GetDiploma(ctx context.Context, id string) (*DiplomaRecord, error) {
	return scanDiploma(p.pool.QueryRow(ctx, diplomaSelect+` WHERE d.diploma_id=$1`, id))
}

func (p *Postgres) ListByIssuer(ctx context.Context, msp string, limit, offset int) ([]DiplomaRecord, error) {
	if limit <= 0 {
		limit = 100
	}
	return p.listDiplomas(ctx, ` WHERE d.issuer_msp=$1 ORDER BY d.created_at DESC, d.diploma_id LIMIT $2 OFFSET $3`, msp, limit, offset)
}

func (p *Postgres) ListByNIM(ctx context.Context, nim string) ([]DiplomaRecord, error) {
	if nim == "" {
		return []DiplomaRecord{}, nil
	}
	return p.listDiplomas(ctx, ` WHERE d.nim=$1 AND d.status <> 'PENDING' ORDER BY d.created_at DESC, d.diploma_id`, nim)
}

func (p *Postgres) GetPDF(ctx context.Context, id string) ([]byte, error) {
	var b []byte
	err := p.pool.QueryRow(ctx, `SELECT b.bytes FROM pdf_blobs b JOIN diplomas_offchain d USING (diploma_id)
		WHERE b.diploma_id=$1 AND d.status <> 'PENDING'`, id).Scan(&b)
	return b, mapErr(err)
}

func (p *Postgres) SetStatus(ctx context.Context, id, status string) error {
	return p.advance(ctx, `UPDATE diplomas_offchain SET status=$2 WHERE diploma_id=$1`, id, status)
}

func (p *Postgres) CreateShare(ctx context.Context, r ShareRecord) error {
	return mapErr(func() error {
		_, err := p.pool.Exec(ctx, `INSERT INTO share_tokens (token_hash, diploma_id, created_by_sub, created_at, expires_at) VALUES ($1,$2,$3,$4,$5)`,
			r.TokenHash, r.DiplomaID, r.CreatedBy, r.CreatedAt, r.ExpiresAt)
		return err
	}())
}

func (p *Postgres) GetShare(ctx context.Context, h []byte) (*ShareRecord, error) {
	var r ShareRecord
	err := p.pool.QueryRow(ctx, `SELECT token_hash, diploma_id, created_by_sub, created_at, expires_at, revoked_at FROM share_tokens WHERE token_hash=$1`, h).
		Scan(&r.TokenHash, &r.DiplomaID, &r.CreatedBy, &r.CreatedAt, &r.ExpiresAt, &r.RevokedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &r, nil
}

func (p *Postgres) RevokeShare(ctx context.Context, h []byte, by string, at time.Time) (bool, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE share_tokens SET revoked_at = COALESCE(revoked_at, $3) WHERE token_hash=$1 AND created_by_sub=$2`, h, by, at)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func scanAudit(row pgx.Row) (AuditEntry, error) {
	var e AuditEntry
	err := row.Scan(&e.Seq, &e.PrevHash, &e.Hash, &e.Actor, &e.DiplomaID, &e.IssuerMSP, &e.Verdict, &e.At)
	return e, err
}

const auditCols = `seq, prev_hash, hash, actor_pseudonym, diploma_id, issuer_msp, verdict, at`

func (p *Postgres) AppendAudit(ctx context.Context, actor, diplomaID, msp, verdict string, at time.Time) (AuditEntry, error) {
	e, err := scanAudit(p.pool.QueryRow(ctx, `SELECT `+auditCols+` FROM append_verification_audit($1,$2,$3,$4,$5)`, actor, diplomaID, msp, verdict, at))
	return e, mapErr(err)
}

func (p *Postgres) queryAudit(ctx context.Context, sql string, args ...any) ([]AuditEntry, error) {
	rows, err := p.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (p *Postgres) ListAudit(ctx context.Context, after int64, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 1000
	}
	return p.queryAudit(ctx, `SELECT `+auditCols+` FROM verification_audit WHERE seq > $1 ORDER BY seq LIMIT $2`, after, limit)
}

func (p *Postgres) ListAuditByDiploma(ctx context.Context, id string, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	out, err := p.queryAudit(ctx, `SELECT `+auditCols+` FROM (SELECT * FROM verification_audit WHERE diploma_id=$1 ORDER BY seq DESC LIMIT $2) t ORDER BY seq`, id, limit)
	return out, err
}

func (p *Postgres) AuditHead(ctx context.Context) (*AuditEntry, int64, error) {
	e, err := scanAudit(p.pool.QueryRow(ctx, `SELECT `+auditCols+` FROM verification_audit ORDER BY seq DESC LIMIT 1`))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var n int64
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM verification_audit WHERE seq <= $1`, e.Seq).Scan(&n); err != nil {
		return nil, 0, err
	}
	return &e, n, nil
}

func (p *Postgres) InsertAnchor(ctx context.Context, a AnchorRecord) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO audit_anchors (seq, head_hash, count, tx_id) VALUES ($1,$2,$3,$4)`, a.Seq, a.HeadHash, a.Count, a.TxID)
	return mapErr(err)
}

func (p *Postgres) ListAnchors(ctx context.Context) ([]AnchorRecord, error) {
	rows, err := p.pool.Query(ctx, `SELECT seq, head_hash, count, tx_id, at FROM audit_anchors ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AnchorRecord
	for rows.Next() {
		var a AnchorRecord
		if err := rows.Scan(&a.Seq, &a.HeadHash, &a.Count, &a.TxID, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (p *Postgres) CreateErasure(ctx context.Context, diplomaID, sub, role, reason string) (ErasureRecord, error) {
	var r ErasureRecord
	err := p.pool.QueryRow(ctx, `SELECT id, diploma_id, state, COALESCE(purge_tx_id,'') FROM erasure_requests
		WHERE diploma_id=$1 AND state IN ('REQUESTED','CHAIN_PURGED')`, diplomaID).Scan(&r.ID, &r.DiplomaID, &r.State, &r.PurgeTxID)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return r, err
	}
	var rs any
	if reason != "" {
		rs = reason
	}
	err = p.pool.QueryRow(ctx, `INSERT INTO erasure_requests (diploma_id, requested_by_sub, requested_by_role, reason) VALUES ($1,$2,$3,$4)
		RETURNING id, diploma_id, state, COALESCE(purge_tx_id,'')`, diplomaID, sub, role, rs).Scan(&r.ID, &r.DiplomaID, &r.State, &r.PurgeTxID)
	return r, mapErr(err)
}

func (p *Postgres) UpdateErasure(ctx context.Context, id int64, state, purgeTxID, lastErr string) error {
	var tx, le any
	if purgeTxID != "" {
		tx = purgeTxID
	}
	if lastErr != "" {
		le = lastErr
	}
	_, err := p.pool.Exec(ctx, `UPDATE erasure_requests SET state=$2, purge_tx_id=COALESCE($3, purge_tx_id), last_error=$4,
		completed_at = CASE WHEN $2 = 'COMPLETED' THEN now() ELSE completed_at END WHERE id=$1`, id, state, tx, le)
	return mapErr(err)
}

func (p *Postgres) EraseHolder(ctx context.Context, diplomaID string) (int, error) {
	var n int
	err := p.pool.QueryRow(ctx, `SELECT erase_holder_offchain($1)`, diplomaID).Scan(&n)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "P0002" {
		return 0, ErrNotFound
	}
	return n, mapErr(err)
}

// Exec runs a statement (test and maintenance helper).
func (p *Postgres) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	tag, err := p.pool.Exec(ctx, sql, args...)
	return tag.RowsAffected(), err
}
