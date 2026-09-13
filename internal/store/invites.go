package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/self/dockgate/internal/model"
)

func scanInvite(row interface{ Scan(...any) error }) (*model.Invite, error) {
	var iv model.Invite
	var bound, claimedAt, claimedBy sql.NullString
	var expires, created string
	if err := row.Scan(&iv.ID, &iv.GrantID, &iv.TokenHash, &bound, &expires, &created, &claimedAt, &claimedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	iv.BoundAgentID = bound.String
	iv.ExpiresAt = parseTime(expires)
	iv.CreatedAt = parseTime(created)
	iv.ClaimedAt = parseTimePtr(claimedAt)
	iv.ClaimedBy = claimedBy.String
	return &iv, nil
}

const inviteCols = `id, grant_id, token_hash, bound_agent_id, expires_at, created_at, claimed_at, claimed_by`

func (s *Store) CreateInvite(ctx context.Context, iv *model.Invite) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO invites(id,grant_id,token_hash,bound_agent_id,expires_at,created_at) VALUES(?,?,?,?,?,?)`,
		iv.ID, iv.GrantID, iv.TokenHash, nullStr(iv.BoundAgentID), fmtTime(iv.ExpiresAt), fmtTime(iv.CreatedAt))
	return err
}

func (s *Store) GetInviteByTokenHash(ctx context.Context, hash string) (*model.Invite, error) {
	return scanInvite(s.db.QueryRowContext(ctx, `SELECT `+inviteCols+` FROM invites WHERE token_hash=?`, hash))
}

// LatestInviteForGrant returns the most recently issued invite of a grant.
func (s *Store) LatestInviteForGrant(ctx context.Context, grantID string) (*model.Invite, error) {
	return scanInvite(s.db.QueryRowContext(ctx, `SELECT `+inviteCols+` FROM invites WHERE grant_id=? ORDER BY created_at DESC LIMIT 1`, grantID))
}

// ClaimInvite atomically marks an unclaimed, unexpired invite as claimed.
// It returns ErrNotFound if the invite was already used or has expired, so a
// leaked link can never be redeemed twice.
func (s *Store) ClaimInvite(ctx context.Context, hash, agentID string, now time.Time) (*model.Invite, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE invites SET claimed_at=?, claimed_by=? WHERE token_hash=? AND claimed_at IS NULL AND expires_at > ?`,
		fmtTime(now), agentID, hash, fmtTime(now))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetInviteByTokenHash(ctx, hash)
}

// ExpireOpenInvites invalidates unclaimed invites of a grant (used when reissuing).
func (s *Store) ExpireOpenInvites(ctx context.Context, grantID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE invites SET expires_at=? WHERE grant_id=? AND claimed_at IS NULL AND expires_at > ?`, fmtTime(now), grantID, fmtTime(now))
	return err
}
