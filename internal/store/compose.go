package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/self/dockgate/internal/model"
)

func scanCompose(row interface{ Scan(...any) error }) (*model.ComposeProject, error) {
	var p model.ComposeProject
	var created, updated string
	if err := row.Scan(&p.Name, &p.ComposeYAML, &p.EnvFile, &p.WorkDir, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.CreatedAt = parseTime(created)
	p.UpdatedAt = parseTime(updated)
	return &p, nil
}

func (s *Store) UpsertComposeProject(ctx context.Context, p *model.ComposeProject) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO compose_projects(name,compose_yaml,env_file,work_dir,created_at,updated_at) VALUES(?,?,?,?,?,?)
 ON CONFLICT(name) DO UPDATE SET compose_yaml=excluded.compose_yaml, env_file=excluded.env_file, work_dir=excluded.work_dir, updated_at=excluded.updated_at`,
		p.Name, p.ComposeYAML, p.EnvFile, p.WorkDir, fmtTime(p.CreatedAt), fmtTime(p.UpdatedAt))
	return err
}

func (s *Store) GetComposeProject(ctx context.Context, name string) (*model.ComposeProject, error) {
	return scanCompose(s.db.QueryRowContext(ctx, `SELECT name,compose_yaml,env_file,work_dir,created_at,updated_at FROM compose_projects WHERE name=?`, name))
}

func (s *Store) ListComposeProjects(ctx context.Context) ([]*model.ComposeProject, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name,compose_yaml,env_file,work_dir,created_at,updated_at FROM compose_projects ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.ComposeProject
	for rows.Next() {
		p, err := scanCompose(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeleteComposeProject(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM compose_projects WHERE name=?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
