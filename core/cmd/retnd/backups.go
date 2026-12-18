package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/model"
)

func cmdBackups(args []string) int {
	if len(args) < 2 || args[0] != "aside" {
		return usageError("backups: expected \"aside list\" or \"aside remove <source/backup-set/name> --acknowledge\"")
	}
	switch args[1] {
	case "list":
		return cmdBackupsAsideList(args[2:])
	case "remove":
		return cmdBackupsAsideRemove(args[2:])
	}
	return usageError("backups aside: unknown verb %q; expected list or remove", args[1])
}

func cmdBackupsAsideList(args []string) int {
	fs, cfgPath := newFlagSet("backups aside list")
	setFlag := fs.String("set", "", "list only this backup set's aside files, named <source/backup-set>")
	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return 2
	}
	if len(operands) != 0 {
		return usageError("backups aside list takes no argument; %q is one (use --set to narrow it)", operands[0])
	}
	var only *model.BackupSetID
	if *setFlag != "" {
		id, err := model.ParseBackupSetID(*setFlag)
		if err != nil {
			return usageError("backups aside list: --set %q is not a backup set id; a backup set id is exactly source/name", *setFlag)
		}
		only = &id
	}

	ctx := context.Background()
	svc, cfg, cleanup, err := openService(ctx, *cfgPath, false)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	var sets []model.BackupSetID
	if only != nil {
		sets = []model.BackupSetID{*only}
	} else {
		for _, src := range cfg.Sources {
			for _, bs := range src.BackupSets {
				sets = append(sets, bs.ID)
			}
		}
	}
	listed := 0
	for _, set := range sets {
		files, err := svc.ListAsideFiles(ctx, set)
		if err != nil {
			var nf *app.NotFoundError
			if errors.As(err, &nf) {
				return fail(fmt.Errorf("backups aside list: no such backup set %q", set))
			}
			return fail(err)
		}
		for _, f := range files {
			fmt.Printf("%s/%s  %d bytes  moved %s  %s\n", set, f.Name, f.Bytes, f.MovedAt.UTC().Format("2006-01-02T15:04:05Z"), f.Path)
			listed++
		}
	}
	if listed == 0 {
		fmt.Println("nothing has been moved aside")
	}
	return 0
}

func cmdBackupsAsideRemove(args []string) int {
	fs, cfgPath := newFlagSet("backups aside remove")
	acknowledge := fs.Bool("acknowledge", false, "confirm that this deletes a file a retry moved aside, which nothing else tracks (required)")
	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return 2
	}
	if len(operands) != 1 {
		return usageError("backups aside remove: expected <source/backup-set/name>")
	}
	parts := strings.SplitN(operands[0], "/", 3)
	if len(parts) != 3 || parts[2] == "" {
		return usageError("backups aside remove: %q is not <source/backup-set/name>", operands[0])
	}
	set, err := model.NewBackupSetID(parts[0], parts[1])
	if err != nil {
		return usageError("backups aside remove: %q does not name a backup set: %v", operands[0], err)
	}
	if !*acknowledge {
		return usageError("backups aside remove: this deletes %s for good and nothing else tracks it; pass --acknowledge to remove it", operands[0])
	}

	ctx := context.Background()
	svc, _, cleanup, err := openService(ctx, *cfgPath, false)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	if err := svc.RemoveAsideFile(ctx, set, parts[2]); err != nil {
		if errors.Is(err, app.ErrAsideFileNotFound) {
			return fail(fmt.Errorf("backups aside remove: nothing named %q is aside in %s", parts[2], set))
		}
		return fail(err)
	}
	fmt.Printf("%s: removed\n", operands[0])
	return 0
}
