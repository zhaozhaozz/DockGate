package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/self/dockgate/internal/model"
)

const agentCols = `a.id, a.name, a.type, a.credential_prefix, a.status, a.created_at, a.last_seen_at, a.note,
 (SELECT COUNT(*) FROM grants g WHERE g.agent_id=a.id AND g.status IN ('active','paused','pending'))`

func scanAgent(row interface{ Scan(...any) error }) (*model.Agent, error) {
	var a model.Agent
	var created string
	var lastSeen sql.NullString
	if err := row.Scan(&a.ID, &a.Name, &a.Type, &a.CredentialPrefix, &a.Status, &created, &lastSeen, &a.Note, &a.GrantCount); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.CreatedAt = parseTime(created)
	a.LastSeenAt = parseTimePtr(lastSeen)
	return &a, nil
}

func (s *Store) CreateAgent(ctx context.Context, a *model.Agent, credentialHash string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO agents(id,name,type,credential_hash,credential_prefix,status,created_at,note) VALUES(?,?,?,?,?,?,?,?)`,
		a.ID, a.Name, a.Type, credentialHash, a.CredentialPrefix, a.Status, fmtTime(a.CreatedAt), a.Note)
	return err
}

func (s *Store) ListAgents(ctx context.Context) ([]*model.Agent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentCols+` FROM agents a ORDER BY a.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Agent
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAgent(ctx context.Context, id string) (*model.Agent, error) {
	return scanAgent(s.db.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents a WHERE a.id=?`, id))
}

// GetAgentByCredentialHash resolves a presented credential to an agent.
func (s *Store) GetAgentByCredentialHash(ctx context.Context, hash string) (*model.Agent, error) {
	return scanAgent(s.db.QueryRowContext(ctx, `SELECT `+agentCols+` FROM agents a WHERE a.credential_hash=?`, hash))
}

func (s *Store) UpdateAgent(ctx context.Context, a *model.Agent) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET name=?, type=?, status=?, note=? WHERE id=?`, a.Name, a.Type, a.Status, a.Note, a.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RotateAgentCredential(ctx context.Context, id, hash, prefix string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET credential_hash=?, credential_prefix=? WHERE id=?`, hash, prefix, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchAgent(ctx context.Context, id string, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET last_seen_at=? WHERE id=?`, fmtTime(t), id)
	return err
}

func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
