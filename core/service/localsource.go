package service

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/retnd/retnd/core/internal/config"
)

func refuseLocalSourceOverlap(cfg *config.Config, configPath, sourceName string, req CreateBackupSetRequest, twinOf string) error {
	if req.RemoteType != remoteTypeLocal {
		return nil
	}
	type held struct{ what, path string }
	var others []held
	if cfg != nil && cfg.State.Database != "" {
		others = append(others, held{"the state directory", filepath.Dir(cfg.State.Database)})
	}
	if configPath != "" {
		others = append(others, held{"the configuration directory", filepath.Dir(configPath)})
	}
	if cfg != nil {
		for _, m := range cfg.StorageMediums {
			if m.Path != "" {
				others = append(others, held{"storage medium " + m.ID + "'s path", m.Path})
			}
		}
		for _, src := range cfg.Sources {
			for _, bs := range src.BackupSets {
				if src.Name == sourceName && bs.Name == req.Name {
					continue
				}
				id := src.Name + "/" + bs.Name
				if id == twinOf {
					continue
				}
				if bs.LocalPath != "" {
					others = append(others, held{id + "'s local_path", bs.LocalPath})
				}
				if bs.Remote.Type == remoteTypeLocal && bs.RemotePath != "" {
					others = append(others, held{id + "'s local source", bs.RemotePath})
				}
			}
		}
	}
	if req.LocalPath != "" {
		others = append(others, held{"this set's own local_path", req.LocalPath})
	}

	source := resolvedPath(req.RemotePath)
	var hits []string
	for _, o := range others {
		if pathsOverlap(source, resolvedPath(o.path)) {
			hits = append(hits, fmt.Sprintf("%s (%s)", o.what, o.path))
		}
	}
	if len(hits) == 0 {
		return nil
	}
	return fmt.Errorf("%w: the local source %s overlaps %s; an artifact set deletes from its source unless it is read-only, so a local source must not be, sit inside, or hold a directory this deployment writes to",
		ErrInvalidRequest, req.RemotePath, strings.Join(hits, ", "))
}

func resolvedPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	rest := ""
	for dir := abs; ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest)
		}
		if filepath.Dir(dir) == dir {
			return abs
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

func pathsOverlap(a, b string) bool {
	return a == b || pathWithin(a, b) || pathWithin(b, a)
}

func pathWithin(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
