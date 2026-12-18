package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/cliecho"
	"github.com/retnd/retnd/core/service"
)

func cmdBackupSetTwin(args []string) int {
	fs, cfgPath := newFlagSet("backup-set twin")
	domain := fs.String("repository-domain", "",
		"the declared repository domain the twin stores its snapshots in. Required: where a set's snapshots live is a decision nobody can make for it")
	name := fs.String("name", "",
		"the twin's name within the same source; absent means the artifact set's name followed by -incremental")
	apply := fs.Bool("apply", false,
		"create the twin. Without it the command prints the plan and writes nothing")
	asJSON := fs.Bool("json", false,
		"print the API's BackupSetTwin object instead of text")

	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return 2
	}
	if len(operands) != 2 || operands[0] != "twin" {
		return usageError(`backup-set twin: expected "twin <source/backup-set> --repository-domain D" and exactly one backup set id`)
	}
	id := operands[1]
	if _, _, ok := splitBackupSetID(id); !ok {
		return usageError("backup-set twin: %q is not a backup set id; a backup set id is exactly source/name", id)
	}
	if *domain == "" {
		return usageError("backup-set twin: --repository-domain is required, because where a set stores its snapshots is a decision nobody else can make for it")
	}

	ctx := context.Background()
	announceTo := os.Stdout
	if *asJSON {
		announceTo = os.Stderr
	}
	route, cleanup, err := openConfigWriteRouteTo(ctx, *cfgPath, announceTo)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	twin, err := route.TwinBackupSet(ctx, service.TwinBackupSetRequest{
		SourceID:         id,
		Name:             *name,
		RepositoryDomain: *domain,
		Apply:            *apply,
	})
	if err != nil {
		return fail(err)
	}

	if *asJSON {
		return printBackupSetTwinJSON(twin)
	}
	printBackupSetTwin(twin)
	return 0
}

func printBackupSetTwin(twin service.BackupSetTwin) {
	if twin.Applied {
		fmt.Printf("created %s, an incremental twin of %s\n", twin.TwinID, twin.SourceID)
	} else {
		fmt.Printf("twin plan for %s: %s in repository domain %s\n", twin.SourceID, twin.TwinID, twin.RepositoryDomain)
	}

	fmt.Println("carries over:")
	for _, item := range twin.Carries {
		fmt.Printf("  %s: %s\n", item.Key, item.Detail)
	}
	fmt.Println("cannot carry over:")
	for _, item := range twin.CannotCarry {
		fmt.Printf("  %s: %s\n", item.Key, item.Detail)
	}
	fmt.Printf("first run: %s\n", twin.FirstRun)

	if !twin.Applied {
		fmt.Printf("nothing was written; run again with --apply to create %s\n", twin.TwinID)
		return
	}
	fmt.Printf("  uuid: %s\n", twin.Created.UUID)
	fmt.Printf("%s was not touched: its configuration and its journal rows are as they were\n", twin.SourceID)
	fmt.Printf("run both until you trust the twin, then retire the old set with %s backup-set enabled %s off and %s backup-set remove %s\n",
		cliecho.Binary, twin.SourceID, cliecho.Binary, twin.SourceID)
}

func backupSetTwinToWire(twin service.BackupSetTwin) apicontract.BackupSetTwin {
	wire := apicontract.BackupSetTwin{
		SourceID:         twin.SourceID,
		TwinID:           twin.TwinID,
		RepositoryDomain: twin.RepositoryDomain,
		Applied:          twin.Applied,
		Carries:          twinItemsToWire(twin.Carries),
		CannotCarry:      twinItemsToWire(twin.CannotCarry),
		FirstRun:         twin.FirstRun,
		ArtifactsStaying: twin.ArtifactsStaying,
	}
	if twin.Created != nil {
		created := backupSetToWire(*twin.Created)
		wire.Created = &created
	}
	return wire
}

func printBackupSetTwinJSON(twin service.BackupSetTwin) int {
	out, err := json.MarshalIndent(backupSetTwinToWire(twin), "", "  ")
	if err != nil {
		return fail(fmt.Errorf("encoding the twin: %w", err))
	}
	fmt.Println(string(out))
	return 0
}

func twinItemsToWire(items []service.TwinItem) []apicontract.BackupSetTwinItem {
	out := make([]apicontract.BackupSetTwinItem, 0, len(items))
	for _, item := range items {
		out = append(out, apicontract.BackupSetTwinItem{Key: item.Key, Detail: item.Detail})
	}
	return out
}

func twinItemsFromWire(items []apicontract.BackupSetTwinItem) []service.TwinItem {
	out := make([]service.TwinItem, 0, len(items))
	for _, item := range items {
		out = append(out, service.TwinItem{Key: item.Key, Detail: item.Detail})
	}
	return out
}
