package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
)

func imageRef(d *docker.ImageSummary) grant.ResourceRef {
	return grant.ResourceRef{Type: model.ResourceImage, Key: grant.ImageKey(d.ID), ImageRepos: d.Repositories}
}

// ListImages returns all images for the admin; agents only see images tagged
// under a repository they hold an image.read grant for.
func (s *Service) ListImages(ctx context.Context, p Principal) ([]docker.ImageSummary, error) {
	all, err := s.docker.ListImages(ctx)
	if err != nil {
		return nil, err
	}
	if p.Admin {
		return all, nil
	}
	grants, err := s.engine.UsableGrants(ctx, p.Agent.ID)
	if err != nil {
		return nil, err
	}
	out := []docker.ImageSummary{}
	for i := range all {
		for _, g := range grants {
			if grant.Covers(g, imageRef(&all[i]), model.ImageRead) {
				out = append(out, all[i])
				break
			}
		}
	}
	return out, nil
}

func (s *Service) resolveImage(ctx context.Context, p Principal, ref string) (*docker.ImageDetail, grant.ResourceRef, error) {
	d, err := s.docker.InspectImage(ctx, ref)
	if err != nil {
		return nil, grant.ResourceRef{}, s.notFoundFor(p, err)
	}
	return d, imageRef(&d.ImageSummary), nil
}

func (s *Service) GetImage(ctx context.Context, p Principal, ref string) (*docker.ImageDetail, error) {
	start := s.now()
	d, rref, err := s.resolveImage(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	g, err := s.authorize(ctx, p, rref, model.ImageRead)
	if err != nil {
		s.record(ctx, p, nil, rref, ref, string(model.ImageRead), nil, start, err)
		return nil, err
	}
	if !p.Admin {
		s.record(ctx, p, g, rref, ref, string(model.ImageRead), nil, start, nil)
	}
	return d, nil
}

// PullImage pulls a reference; agents need image.pull on its repository.
func (s *Service) PullImage(ctx context.Context, p Principal, ref string) (*docker.PullResult, error) {
	start := s.now()
	ref = strings.TrimSpace(ref)
	repo, err := docker.NormalizeRepo(ref)
	if err != nil {
		return nil, fmt.Errorf("%w: bad image reference: %v", ErrInvalid, err)
	}
	rref := grant.ResourceRef{Type: model.ResourceImage, Key: grant.ImageKey(repo), ImageRepos: []string{repo}}
	g, err := s.authorize(ctx, p, rref, model.ImagePull)
	if err != nil {
		s.record(ctx, p, nil, rref, ref, string(model.ImagePull), map[string]any{"ref": ref}, start, err)
		return nil, err
	}
	res, err := s.docker.PullImage(ctx, ref)
	s.record(ctx, p, g, rref, ref, string(model.ImagePull), map[string]any{"ref": ref}, start, err)
	return res, err
}

// RemoveImage deletes an image. Agents may only remove by a tag reference in
// a granted repository (never by ID, never with force), so a shared image
// tagged under another repository is only untagged, not destroyed.
func (s *Service) RemoveImage(ctx context.Context, p Principal, ref string, force bool) ([]string, error) {
	start := s.now()
	ref = strings.TrimSpace(ref)
	d, rref, err := s.resolveImage(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	target := ref
	if !p.Admin {
		force = false
		repo, err := docker.NormalizeRepo(ref)
		if err != nil || strings.HasPrefix(ref, "sha256:") || isHexID(ref) {
			s.record(ctx, p, nil, rref, ref, string(model.ImageRemove), map[string]any{"ref": ref}, start, ErrDenied)
			return nil, fmt.Errorf("%w: agents must remove images by repository tag (e.g. repo:tag)", ErrDenied)
		}
		rref.ImageRepos = []string{repo}
		if !strings.Contains(ref, ":") && !strings.Contains(ref, "@") {
			target = ref + ":latest"
		}
	}
	g, err := s.authorize(ctx, p, rref, model.ImageRemove)
	if err != nil {
		s.record(ctx, p, nil, rref, ref, string(model.ImageRemove), map[string]any{"ref": ref}, start, err)
		return nil, err
	}
	out, err := s.docker.RemoveImage(ctx, target, force)
	s.record(ctx, p, g, rref, ref, string(model.ImageRemove), map[string]any{"ref": ref, "image_id": d.ID, "force": force}, start, err)
	if out == nil {
		out = []string{}
	}
	return out, err
}

func isHexID(s string) bool {
	if len(s) < 12 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
