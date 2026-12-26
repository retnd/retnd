package app

import (
	"context"
	"fmt"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
)

type artifactMoveReader interface {
	MovesForArtifact(ctx context.Context, artifact model.ArtifactID) ([]state.Move, error)
}

func (s *Service) offsiteRefusals(ctx context.Context, rec state.Record) ([]placement.Refusal, error) {
	reader, ok := s.Journal.(artifactMoveReader)
	if !ok {
		return nil, nil
	}
	moves, err := reader.MovesForArtifact(ctx, rec.Artifact)
	if err != nil {
		return nil, fmt.Errorf("app: artifact detail: reading the moves of %s: %w", rec.Artifact, err)
	}
	return placement.RefusalsFor(rec, moves), nil
}
