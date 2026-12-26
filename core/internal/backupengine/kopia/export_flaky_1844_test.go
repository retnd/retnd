package kopia

import (
	"context"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/object"
	"github.com/retnd/retnd/core/internal/backupengine"
)

type flakyRep struct {
	repo.Repository
	open func(object.ID, object.Reader) error
}

func (f flakyRep) OpenObject(ctx context.Context, id object.ID) (object.Reader, error) {
	r, err := f.Repository.OpenObject(ctx, id)
	if err != nil {
		return nil, err
	}
	if ferr := f.open(id, r); ferr != nil {
		_ = r.Close()
		return nil, ferr
	}
	if _, err := r.Seek(0, 0); err != nil {
		return nil, err
	}
	return r, nil
}

func FlakyObjects1844(r backupengine.Repository, open func(object.ID, object.Reader) error) {
	x := r.(*repository)
	x.rep = flakyRep{Repository: x.rep, open: open}
}
