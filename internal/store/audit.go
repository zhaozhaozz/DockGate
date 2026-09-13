package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/self/dockgate/internal/model"
)

func (s *Store) AppendAudit(ctx context.Context, e *model.AuditEntry) error {
	params := "{}"
	if e.Params != nil {
		params = toJSON(e.Params)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit_logs(time,actor_type,agent_id,agent_name,grant_id,resource_type,resource_key,resource_label,action,result,error,params,duration_ms,channel)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		fmtTime(e.Time), e.ActorType, nullStr(e.AgentID), e.AgentName, nullStr(e.GrantID), e.ResourceType, e.ResourceKey, e.ResourceLabel,
		e.Action, e.Result, e.Error, params, e.DurationMS, e.Channel)
	return err
}

type AuditFilter struct {
	AgentID      string
	ResourceType string
	ResourceKey  string
	Action       string
	Result       string
	From, To     *time.Time
	Limit        int
	Offset       int
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]*model.AuditEntry, int, error) {
	where := ` WHERE 1=1`
	var args []any
	if f.AgentID != "" {
		where += ` AND agent_id=?`
		args = append(args, f.AgentID)
	}
	if f.ResourceType != "" {
		where += ` AND resource_type=?`
		args = append(args, f.ResourceType)
	}
	if f.ResourceKey != "" {
		where += ` AND resource_key=?`
		args = append(args, f.ResourceKey)
	}
	if f.Action != "" {
		where += ` AND action=?`
		args = append(args, f.Action)
	}
	if f.Result != "" {
		where += ` AND result=?`
		args = append(args, f.Result)
	}
	if f.From != nil {
		where += ` AND time>=?`
		args = append(args, fmtTime(*f.From))
	}
	if f.To != nil {
		where += ` AND time<=?`
		args = append(args, fmtTime(*f.To))
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q := `SELECT id,time,actor_type,agent_id,agent_name,grant_id,resource_type,resource_key,resource_label,action,result,error,params,duration_ms,channel FROM audit_logs` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, f.Limit, f.Offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*model.AuditEntry
	for rows.Next() {
		var e model.AuditEntry
		var t, params string
		var agentID, grantID sql.NullString
		if err := rows.Scan(&e.ID, &t, &e.ActorType, &agentID, &e.AgentName, &grantID, &e.ResourceType, &e.ResourceKey, &e.ResourceLabel,
			&e.Action, &e.Result, &e.Error, &params, &e.DurationMS, &e.Channel); err != nil {
			return nil, 0, err
		}
		e.Time = parseTime(t)
		e.AgentID = agentID.String
		e.GrantID = grantID.String
		_ = json.Unmarshal([]byte(params), &e.Params)
		out = append(out, &e)
	}
	return out, total, rows.Err()
}
