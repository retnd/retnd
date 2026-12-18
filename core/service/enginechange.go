package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/model"
)

func refuseEngineChange(path string, next []byte) error {
	current, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the configuration before replacing it: %w", err)
	}

	before, ok := enginesByBackupSet(current)
	if !ok {
		return nil
	}
	after, ok := enginesByBackupSet(next)
	if !ok {
		return nil
	}

	ids := make([]string, 0, len(before))
	for id := range before {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if now, kept := after[id]; kept && now != before[id] {
			return fmt.Errorf("service: refusing to write the configuration: it would change %s from the %s engine to the %s engine. retnd never changes the engine of a set that exists, because the two engines identify what they store in incompatible ways; create a twin beside it with backup-set twin instead",
				id, before[id], now)
		}
	}
	return nil
}

func enginesByBackupSet(raw []byte) (map[string]model.BackupEngine, bool) {
	var doc struct {
		Sources []struct {
			ID         string `yaml:"id"`
			BackupSets []struct {
				ID     string `yaml:"id"`
				Engine string `yaml:"engine"`
			} `yaml:"backup_sets"`
		} `yaml:"sources"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, false
	}

	engines := map[string]model.BackupEngine{}
	for _, src := range doc.Sources {
		for _, set := range src.BackupSets {
			engine, err := model.ResolveBackupEngine(set.Engine)
			if err != nil {
				engine = model.BackupEngine(set.Engine)
			}
			engines[src.ID+"/"+set.ID] = engine
		}
	}
	return engines, true
}
