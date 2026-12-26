package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/backupengine/source"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
)

const (
	remoteTypeSFTP  = "sftp"
	remoteTypeLocal = "local"
)

var newSetRemoteTypes = []string{remoteTypeLocal, remoteTypeSFTP}

type NewSetDefaults struct {
	RemoteType                    string
	Backend                       string
	BoundedListing                bool
	Engine                        model.BackupEngine
	EngineReason                  string
	SourceConsistency             model.ConsistencyMode
	VerificationLevel             model.VerificationLevel
	VerificationSamplePercent     int
	VerificationFullEvery         time.Duration
	VerificationRestoreDrillEvery time.Duration
}

func NewSetDefaultsFor(cfg *config.Config, remoteType string) (NewSetDefaults, error) {
	if remoteType == "" {
		remoteType = remoteTypeSFTP
	}
	if !slices.Contains(newSetRemoteTypes, remoteType) {
		return NewSetDefaults{}, fmt.Errorf("%w: remote_type %q is not a source a backup set can be created on; use %q (a directory on this machine) or %q (another machine over SSH)",
			ErrInvalidRequest, remoteType, remoteTypeLocal, remoteTypeSFTP)
	}
	profile, err := source.ProfileFor(remoteType)
	if err != nil {
		return NewSetDefaults{}, fmt.Errorf("service: reading what a %s source can do: %w", remoteType, err)
	}

	defaults := NewSetDefaults{
		RemoteType:                    remoteType,
		Backend:                       profile.BackendID,
		BoundedListing:                profile.Enumerable() == nil,
		SourceConsistency:             model.ModeLiveBestEffort,
		VerificationLevel:             model.LevelContentSample,
		VerificationSamplePercent:     backupengine.DefaultVerifySamplePercent,
		VerificationFullEvery:         7 * 24 * time.Hour,
		VerificationRestoreDrillEvery: 30 * 24 * time.Hour,
	}

	gate := cfg
	if gate == nil {
		gate = &config.Config{}
	}
	switch {
	case !gate.IncrementalEngineEnabled():
		defaults.Engine = model.EngineArtifact
		defaults.EngineReason = "the incremental engine is turned off in this deployment, so a new set copies finished files with the artifact engine"
	case defaults.BoundedListing:
		defaults.Engine = model.EngineKopia
		defaults.EngineReason = fmt.Sprintf("a %s source can be walked in bounded memory, so a new set takes incremental snapshots of it", defaults.Backend)
	default:
		defaults.Engine = model.EngineArtifact
		defaults.EngineReason = fmt.Sprintf("a %s source cannot be walked in bounded memory, so a new set copies its finished files with the artifact engine", defaults.Backend)
	}
	return defaults, nil
}

func (b *BackupService) NewBackupSetDefaults(_ context.Context) ([]NewSetDefaults, error) {
	return AllNewSetDefaults(b.state.Load().inner.Config)
}

func AllNewSetDefaults(cfg *config.Config) ([]NewSetDefaults, error) {
	out := make([]NewSetDefaults, 0, len(newSetRemoteTypes))
	for _, remoteType := range newSetRemoteTypes {
		defaults, err := NewSetDefaultsFor(cfg, remoteType)
		if err != nil {
			return nil, err
		}
		out = append(out, defaults)
	}
	return out, nil
}

func ApplyNewSetDefaults(cfg *config.Config, req *CreateBackupSetRequest) (NewSetDefaults, error) {
	defaults, err := NewSetDefaultsFor(cfg, req.RemoteType)
	if err != nil {
		return NewSetDefaults{}, err
	}
	return defaults, ApplyNewSetDefaultsFrom(defaults, req)
}

func PickNewSetDefaults(answers []NewSetDefaults, remoteType string) (NewSetDefaults, error) {
	if remoteType == "" {
		remoteType = remoteTypeSFTP
	}
	for _, d := range answers {
		if d.RemoteType == remoteType {
			return d, nil
		}
	}
	return NewSetDefaults{}, fmt.Errorf("%w: remote_type %q is not a source the engine creates backup sets on", ErrInvalidRequest, remoteType)
}

func ApplyNewSetDefaultsFrom(defaults NewSetDefaults, req *CreateBackupSetRequest) error {
	req.RemoteType = defaults.RemoteType

	if req.Engine == "" {
		req.Engine = string(defaults.Engine)
		if defaults.Engine == model.EngineKopia && req.RepositoryDomain == "" {
			return fmt.Errorf("%w: %s, and an incremental set needs a repository domain to keep them in; name one with repository_domain (--repository-domain), or ask for the artifact engine with engine: artifact (--engine artifact). A domain this deployment does not declare yet is declared by the same create when it carries that domain's answers: %s",
				ErrInvalidRequest, defaults.EngineReason, repositoryDomainDeclarationFlags)
		}
	}
	if req.Engine != string(model.EngineKopia) {
		return nil
	}

	if req.SourceConsistency == "" {
		req.SourceConsistency = string(defaults.SourceConsistency)
	}
	if req.VerificationLevel == "" {
		req.VerificationLevel = string(defaults.VerificationLevel)
	}
	if req.VerificationSamplePercent == nil {
		req.VerificationSamplePercent = new(defaults.VerificationSamplePercent)
	}
	if req.VerificationFullEvery == nil {
		req.VerificationFullEvery = new(defaults.VerificationFullEvery)
	}
	if req.VerificationRestoreDrillEvery == nil {
		req.VerificationRestoreDrillEvery = new(defaults.VerificationRestoreDrillEvery)
	}
	return nil
}

func proveLocalSource(req CreateBackupSetRequest) error {
	if !filepath.IsAbs(req.RemotePath) {
		return fmt.Errorf("%w: remote_path %q is not an absolute path on this machine", ErrConnectionNotProven, req.RemotePath)
	}
	if _, err := os.ReadDir(req.RemotePath); err != nil {
		return fmt.Errorf("%w: %s is not a directory this machine can list", ErrConnectionNotProven, req.RemotePath)
	}
	if req.ReadOnly || req.Engine == string(model.EngineKopia) {
		return nil
	}
	probe, err := os.CreateTemp(req.RemotePath, ".retnd-write-check-*")
	if err != nil {
		return fmt.Errorf("%w: %s", ErrSourceNotWritable,
			"this machine can list the source directory but not write to it, so deleting from the source after backup cannot be enabled for it. Save this backup set as read-only, or grant write permission on the directory")
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		return err
	}
	return os.Remove(name)
}
