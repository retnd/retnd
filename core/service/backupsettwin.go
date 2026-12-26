package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/retnd/retnd/core/internal/backupengine/source"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/obs"
)

var ErrTwinSourceNotWalkable = errors.New("service: a twin needs a source the incremental engine can walk")

type TwinBackupSetRequest struct {
	SourceID         string
	Name             string
	RepositoryDomain string
	Apply            bool
}

type TwinItem struct {
	Key    string
	Detail string
}

type BackupSetTwin struct {
	SourceID         string
	TwinID           string
	RepositoryDomain string
	Applied          bool
	Carries          []TwinItem
	CannotCarry      []TwinItem
	FirstRun         string
	ArtifactsStaying int
	Created          *BackupSet
}

func (b *BackupService) TwinBackupSet(ctx context.Context, req TwinBackupSetRequest) (BackupSetTwin, error) {
	if b.configPath == "" {
		return BackupSetTwin{}, ErrConfigNotFileBacked
	}

	twin, original, err := planTwin(b.state.Load().inner.Config, req, max(b.artifactCountFor(ctx, req.SourceID), 0))
	if err != nil {
		return BackupSetTwin{}, err
	}
	if !req.Apply {
		return twin, nil
	}

	sourceName, _, _ := splitBackupSetID(twin.TwinID)
	_, twinName, _ := strings.Cut(twin.TwinID, "/")
	created, err := b.createBackupSet(ctx, CreateBackupSetRequest{
		SourceName:       sourceName,
		Name:             twinName,
		RemoteType:       original.Remote.Type,
		RemotePath:       original.RemotePath,
		ReadOnly:         original.ReadOnly,
		Engine:           string(model.EngineKopia),
		RepositoryDomain: twin.RepositoryDomain,
	}, twin.SourceID)
	if err != nil {
		return BackupSetTwin{}, err
	}

	twin.Applied = true
	twin.Created = &created.Set
	b.logger.Event(ctx, obs.LevelInfo, "backup_set_twin",
		"an incremental twin was created beside an artifact set, which was left as it was",
		slog.String("backup_set", twin.SourceID),
		slog.String("twin", twin.TwinID),
		slog.String("repository_domain", twin.RepositoryDomain),
	)
	return twin, nil
}

func planTwin(cfg *config.Config, req TwinBackupSetRequest, artifactsStaying int) (BackupSetTwin, config.BackupSet, error) {
	sourceName, setName, ok := splitBackupSetID(req.SourceID)
	if !ok {
		return BackupSetTwin{}, config.BackupSet{}, fmt.Errorf("%w: %s", ErrBackupSetNotFound, req.SourceID)
	}
	found := findBackupSetPointer(cfg, sourceName, setName)
	if found == nil {
		return BackupSetTwin{}, config.BackupSet{}, fmt.Errorf("%w: %s", ErrBackupSetNotFound, req.SourceID)
	}
	original := *found
	if original.Engine.UsesRepository() {
		return BackupSetTwin{}, original, fmt.Errorf("%w: %s already runs the incremental engine, and a twin is how an artifact set gets one", ErrInvalidRequest, req.SourceID)
	}

	profile, err := source.ProfileFor(original.Remote.Type)
	if err != nil {
		return BackupSetTwin{}, original, fmt.Errorf("service: reading what a %s source can do: %w", original.Remote.Type, err)
	}
	if err := profile.Enumerable(); err != nil {
		return BackupSetTwin{}, original, fmt.Errorf("%w: %v. Mount the tree on this machine (NFS, SMB or a bind mount into the container) and point a new set at the mount, or keep the artifact engine, which is the right engine for a source reached over SSH", ErrTwinSourceNotWalkable, err)
	}

	if err := refuseGatedIncrementalEngine(cfg); err != nil {
		return BackupSetTwin{}, original, err
	}

	if req.RepositoryDomain == "" {
		return BackupSetTwin{}, original, fmt.Errorf("%w: repository_domain is required, because where a set stores its snapshots is a decision nobody else can make for it", ErrInvalidRequest)
	}
	declared := false
	for _, d := range cfg.RepositoryDomains {
		declared = declared || d.ID == req.RepositoryDomain
	}
	if !declared {
		return BackupSetTwin{}, original, fmt.Errorf("%w: repository domain %q is not declared in this deployment's configuration", ErrInvalidRequest, req.RepositoryDomain)
	}

	name := req.Name
	if name == "" {
		name = setName + "-incremental"
	}
	if err := validPathSegment("name", name); err != nil {
		return BackupSetTwin{}, original, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	if findBackupSetPointer(cfg, sourceName, name) != nil {
		return BackupSetTwin{}, original, fmt.Errorf("%w: %s/%s is already a backup set; pick another name with name (--name)", ErrInvalidRequest, sourceName, name)
	}

	staying := fmt.Sprintf("The %d artifacts the old set holds stay where they are", artifactsStaying)
	if artifactsStaying == 1 {
		staying = "The 1 artifact the old set holds stays where it is"
	}
	return BackupSetTwin{
		SourceID:         req.SourceID,
		TwinID:           sourceName + "/" + name,
		RepositoryDomain: req.RepositoryDomain,
		ArtifactsStaying: artifactsStaying,
		Carries:          twinCarries(cfg, original),
		CannotCarry:      twinCannotCarry(original, req.SourceID),
		FirstRun: fmt.Sprintf("the first run reads all of %s and stores a full copy of it in repository domain %s, because a new lineage has nothing to reuse; every later run reads the whole tree again and stores only what changed, and it needs about 250 MiB of memory plus 0.7 KiB for every file and directory in the tree. %s, so storage holds both until you retire the old set",
			original.RemotePath, req.RepositoryDomain, staying),
	}, original, nil
}

func twinCarries(cfg *config.Config, original config.BackupSet) []TwinItem {
	items := []TwinItem{{"source", fmt.Sprintf("%s on this machine, walked as a tree rather than watched for finished files", original.RemotePath)}}

	if original.PollInterval != nil {
		items = append(items, TwinItem{"schedule", fmt.Sprintf("every %s, this set's own poll_interval", original.PollInterval.Duration())})
	} else {
		items = append(items, TwinItem{"schedule", fmt.Sprintf("every %s, inherited from the deployment, so the twin inherits it too", cfg.PollInterval.Duration())})
	}

	if original.RetentionConfig != nil {
		items = append(items, TwinItem{"retention", "this set's own override, as written"})
	} else {
		items = append(items, TwinItem{"retention", "inherited from the deployment, so the twin inherits it too"})
	}

	if original.Workflow != nil || len(original.Environment) > 0 {
		items = append(items, TwinItem{"workflow", "the hook directories, the script timeout and the environment, as written. The hooks run around each set's own pass, so while both sets are enabled they run twice a cycle"})
	}
	if original.ReadOnly {
		items = append(items, TwinItem{"read_only", "declared read-only"})
	}
	return items
}

func twinCannotCarry(original config.BackupSet, id string) []TwinItem {
	include := "none written, and the incremental engine reads the whole tree"
	if len(original.Include) > 0 {
		include = fmt.Sprintf("the patterns %s pick finished files by name, and the incremental engine reads the whole tree", strings.Join(original.Include, ", "))
	}
	items := []TwinItem{
		{"include", include},
		{"completion", fmt.Sprintf("the %q strategy recognises a finished file, and the incremental engine has no finished file to recognise", original.Completion.Strategy)},
		{"validation", "validation runs against a local copy of one file, and the incremental engine makes none; verification_level covers it"},
		{"local_path", fmt.Sprintf("%s holds the artifact set's copies and stays with it", original.LocalPath)},
	}
	items = append(items, TwinItem{"overrides", "an assurance or retained-copy encryption override on the old set is not copied; the twin starts on the deployment's policy, and backup-set assurance sets its own"})
	if !original.ReadOnly {
		items = append(items, TwinItem{"delete_from_source", fmt.Sprintf("%s deletes each file it has copied from %s, and the twin never deletes anything, so while both run the twin only snapshots what the old set has not removed yet. Turn the old set read-only first (backup-set read-only %s on) if the twin should see every file; once the old set is retired, nothing removes them",
			id, original.RemotePath, id)})
	}
	return items
}

func carryIntoTwin(twin *config.BackupSet, original config.BackupSet) {
	twin.PollInterval = original.PollInterval
	twin.Workflow = original.Workflow
	twin.Environment = original.Environment
	if original.RetentionConfig != nil {
		retention := *original.RetentionConfig
		twin.RetentionConfig = &retention
	}
}
