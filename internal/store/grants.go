package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/self/dockgate/internal/model"
)

const grantCols = `g.id, g.agent_id, g.resource_type, g.resource_key, g.resource_label, g.actions, g.mode,
 g.duration_seconds, g.expires_at, g.status, g.created_at, g.claimed_at, g.updated_at, g.note, COALESCE(a.name,'')`

func scanGrant(row interface{ Scan(...any) error }) (*model.Grant, error) {
	var g model.Grant
	var agentID sql.NullString
	var actions, created, updated string
	var expires, claimed sql.NullString
	if err := row.Scan(&g.ID, &agentID, &g.ResourceType, &g.ResourceKey, &g.ResourceLabel, &actions, &g.Mode,
		&g.DurationSeconds, &expires, &g.Status, &created, &claimed, &updated, &g.Note, &g.AgentName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	g.AgentID = agentID.String
	_ = json.Unmarshal([]byte(actions), &g.Actions)
	g.ExpiresAt = parseTimePtr(expires)
	g.ClaimedAt = parseTimePtr(claimed)
	g.CreatedAt = parseTime(created)
	g.UpdatedAt = parseTime(updated)
	g.EffectiveStatus = g.ComputeEffectiveStatus(time.Now())
	return &g, nil
}

func (s *Store) CreateGrant(ctx context.Context, g *model.Grant) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO grants(id,agent_id,resource_type,resource_key,resource_label,actions,mode,duration_seconds,expires_at,status,created_at,claimed_at,updated_at,note)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		g.ID, nullStr(g.AgentID), g.ResourceType, g.ResourceKey, g.ResourceLabel, toJSON(g.Actions), g.Mode, g.DurationSeconds,
		fmtTimePtr(g.ExpiresAt), g.Status, fmtTime(g.CreatedAt), fmtTimePtr(g.ClaimedAt), fmtTime(g.UpdatedAt), g.Note)
	return err
}

// UpdateGrant persists the mutable fields (agent binding, actions, expiry, status).
func (s *Store) UpdateGrant(ctx context.Context, g *model.Grant) error {
	res, err := s.db.ExecContext(ctx, `UPDATE grants SET agent_id=?, actions=?, mode=?, duration_seconds=?, expires_at=?, status=?, claimed_at=?, updated_at=?, note=?, resource_label=? WHERE id=?`,
		nullStr(g.AgentID), toJSON(g.Actions), g.Mode, g.DurationSeconds, fmtTimePtr(g.ExpiresAt), g.Status, fmtTimePtr(g.ClaimedAt), fmtTime(g.UpdatedAt), g.Note, g.ResourceLabel, g.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetGrant(ctx context.Context, id string) (*model.Grant, error) {
	return scanGrant(s.db.QueryRowContext(ctx, `SELECT `+grantCols+` FROM grants g LEFT JOIN agents a ON a.id=g.agent_id WHERE g.id=?`, id))
}

// GrantFilter narrows ListGrants. Empty fields match everything.
type GrantFilter struct {
	AgentID      string
	ResourceType model.ResourceType
	ResourceKey  string
	Statuses     []model.GrantStatus // stored statuses
}

func (s *Store) ListGrants(ctx context.Context, f GrantFilter) ([]*model.Grant, error) {
	q := `SELECT ` + grantCols + ` FROM grants g LEFT JOIN agents a ON a.id=g.agent_id WHERE 1=1`
	var args []any
	if f.AgentID != "" {
		q += ` AND g.agent_id=?`
		args = append(args, f.AgentID)
	}
	if f.ResourceType != "" {
		q += ` AND g.resource_type=?`
		args = append(args, f.ResourceType)
	}
	if f.ResourceKey != "" {
		q += ` AND g.resource_key=?`
		args = append(args, f.ResourceKey)
	}
	if len(f.Statuses) > 0 {
		q += ` AND g.status IN (?` + strings.Repeat(",?", len(f.Statuses)-1) + `)`
		for _, st := range f.Statuses {
			args = append(args, st)
		}
	}
	q += ` ORDER BY g.created_at DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Grant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) DeleteGrant(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM grants WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeAgentGrants revokes every non-terminal grant of an agent.
func (s *Store) RevokeAgentGrants(ctx context.Context, agentID string, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE grants SET status='revoked', updated_at=? WHERE agent_id=? AND status IN ('pending','active','paused')`, fmtTime(now), agentID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MigrateGrantResource re-points every live grant on one resource key to a new
// key. Used when DockGate itself recreates a container: the admin's intent is
// that the agent keeps managing "the same" container under its new ID.
func (s *Store) MigrateGrantResource(ctx context.Context, rt model.ResourceType, oldKey, newKey string, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE grants SET resource_key=?, updated_at=? WHERE resource_type=? AND resource_key=? AND status IN ('pending','active','paused')`,
		newKey, fmtTime(now), rt, oldKey)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
