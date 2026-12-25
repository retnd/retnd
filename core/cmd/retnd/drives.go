package main

import (
	"context"
	"fmt"
	"os"

	"github.com/retnd/retnd/core/apicontract"
)

func cmdDrives(args []string) int {
	fs, cfgPath := newFlagSet("drives")
	asJSON := fs.Bool("json", false, "emit JSON, the same body GET /api/v1/drives serves, instead of text")
	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(operands) != 0 {
		return usageError("drives takes no argument; %q is one", operands[0])
	}

	ctx := context.Background()
	svc, cleanup, err := openBackupServiceLoggingTo(ctx, *cfgPath, readsConfig, os.Stderr)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	resp, err := svc.Drives(ctx)
	if err != nil {
		return fail(fmt.Errorf("could not read the drives: %w", err))
	}
	if *asJSON {
		return printMediumJSON(resp)
	}
	printDrives(resp)
	return 0
}

func printDrives(resp apicontract.DrivesResponse) {
	if !resp.Enabled {
		fmt.Println("drives: off (there is no drives: block in the configuration)")
		return
	}
	fmt.Printf("reader: %s\n", resp.Reader)
	for _, m := range resp.Missing {
		fmt.Printf("missing: %s: %s\n", m.What, m.Why)
		if m.Allow != nil {
			fmt.Printf("  to allow it: %s\n", *m.Allow)
		}
	}
	if len(resp.Drives) == 0 {
		fmt.Println("no drives under a backup set")
	}
	for _, d := range resp.Drives {
		fmt.Printf("%s (%s) %s\n", d.ID, d.Kind, d.Model)
		fmt.Printf("  path: %s\n", d.Path)
		fmt.Printf("  health: %s\n", d.Health)
		if d.ReadBytes != nil {
			fmt.Printf("  read_bytes: %d\n", *d.ReadBytes)
		}
		if d.WrittenBytes != nil {
			fmt.Printf("  written_bytes: %d\n", *d.WrittenBytes)
		}
		if d.WearUsed != nil {
			fmt.Printf("  wear_used: %d%%\n", *d.WearUsed)
		}
		if y := d.YearsLeft; y != nil {
			if y.Sd != nil {
				fmt.Printf("  years_left: %.1f (sd %.1f, %s)\n", y.Mean, *y.Sd, y.Basis)
			} else {
				fmt.Printf("  years_left: %.1f (%s)\n", y.Mean, y.Basis)
			}
		} else if d.YearsLeftReason != nil {
			fmt.Printf("  years_left: none (%s)\n", *d.YearsLeftReason)
		}
		if w := d.Workload; w != nil && w.TbPerYear != nil {
			fmt.Printf("  workload_tb_per_year: %.1f\n", *w.TbPerYear)
		}
		for _, w := range d.Warnings {
			fmt.Printf("  warning: %s: %s\n", w.Code, w.Message)
		}
		for _, m := range d.Missing {
			fmt.Printf("  missing: %s: %s\n", m.What, m.Why)
			if m.Allow != nil {
				fmt.Printf("    to allow it: %s\n", *m.Allow)
			}
		}
	}
}
