package main

import (
	"context"
	"fmt"
	"os"

	"github.com/retnd/retnd/core/apicontract"
)

func cmdStorageCosts(args []string) int {
	fs, cfgPath := newFlagSet("storage-costs")
	asJSON := fs.Bool("json", false, "emit JSON, the same body GET /api/v1/storage-costs serves, instead of text")
	set := fs.String("set", "", "a backup set as source/set; without it the comparison is for everything")
	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(operands) != 0 {
		return usageError("storage-costs takes no argument; %q is one", operands[0])
	}

	ctx := context.Background()
	svc, cleanup, err := openBackupServiceLoggingTo(ctx, *cfgPath, readsConfig, os.Stderr)
	if err != nil {
		return fail(err)
	}
	defer cleanup()

	costs, err := svc.StorageCosts(ctx, *set)
	if err != nil {
		return fail(fmt.Errorf("could not compare storage costs: %w", err))
	}
	if *asJSON {
		return printMediumJSON(costs)
	}
	printStorageCosts(costs)
	return 0
}

func figure(c apicontract.StorageCostCell, currency string) string {
	switch {
	case c.Value != nil && c.Reason != nil:
		return *c.Value + " " + currency + " (" + *c.Reason + ")"
	case c.Value != nil:
		return *c.Value + " " + currency
	case c.AtLeast != nil && c.Reason != nil:
		return "unknown, at least " + *c.AtLeast + " " + currency + " (" + *c.Reason + ")"
	case c.Reason != nil:
		return "unknown (" + *c.Reason + ")"
	}
	return "unknown"
}

func printStorageCosts(costs apicontract.StorageCostsResponse) {
	scope := "everything"
	if costs.Set != nil {
		scope = *costs.Set
	}
	fmt.Printf("storage costs for %s\n", scope)
	fmt.Printf("  %s\n", costs.Note)
	fmt.Printf("  price file: %s, prices read on %s\n", costs.PriceFile.Source, costs.PriceFile.CollectedOn)
	if costs.PriceFile.Problem != nil {
		fmt.Printf("  the configured price file was not used: %s\n", *costs.PriceFile.Problem)
	}
	fmt.Printf("  measured: %s stored in %d objects, %s written and %d writes in the last 30 days\n",
		bytesWithSize(uint64(costs.Usage.StoredBytes)), costs.Usage.Objects, bytesWithSize(uint64(costs.Usage.WrittenBytesPerMonth)), costs.Usage.PutOpsPerMonth)
	for _, col := range costs.Columns {
		fmt.Printf("\n%s (%s, %s)\n", col.Label, col.ID, col.Currency)
		fmt.Printf("  copies: %s, places: %s\n", countOrUnknown(col.Copies), placesText(col))
		printRedundancy(col.Redundancy)
		if col.LimitedBy != nil {
			fmt.Printf("  the drive's life is limited by: %s\n", *col.LimitedBy)
		}
		cells := []struct {
			name string
			cell apicontract.StorageCostCell
		}{
			{"stored, per GB and month", col.Cells.StoredPerGbMonth},
			{"1,000 writes", col.Cells.Per1000Writes},
			{"1,000 reads", col.Cells.Per1000Reads},
			{"per GB written", col.Cells.PerGbWritten},
			{"per GB read back", col.Cells.PerGbRead},
			{"per GB sent out", col.Cells.PerGbSentOut},
			{"per month for this set", col.Cells.MonthlyForSet},
			{"one full restore", col.Cells.FullRestore},
		}
		for _, c := range cells {
			fmt.Printf("  %-26s %s\n", c.name, figure(c.cell, col.Currency))
		}
		for _, line := range col.Lines {
			value := "unknown"
			if line.Value != nil {
				value = *line.Value + " " + col.Currency
			} else if line.Reason != nil {
				value = "unknown (" + *line.Reason + ")"
			}
			fmt.Printf("    %-48s %s\n", line.Item, value)
		}
		for _, caveat := range col.Caveats {
			fmt.Printf("  note: %s\n", caveat)
		}
	}
}

func countOrUnknown(n *int) string {
	if n == nil {
		return "not stated"
	}
	return fmt.Sprint(*n)
}

func placesText(col apicontract.StorageCostColumn) string {
	if col.Places == nil {
		return "not stated"
	}
	text := fmt.Sprint(*col.Places)
	if col.Redundancy.PlacesAtLeast != nil && *col.Redundancy.PlacesAtLeast {
		text = "at least " + text
	}
	if col.Redundancy.PlacesKind != nil {
		text += " " + *col.Redundancy.PlacesKind + "s"
	}
	return text
}

func printRedundancy(r apicontract.StorageCostRedundancy) {
	if r.CopiesReason != nil {
		fmt.Printf("  copies: %s\n", *r.CopiesReason)
	}
	if r.Scheme != nil {
		fmt.Printf("  kept as: %s\n", *r.Scheme)
	}
	if r.DesignedDurability != nil {
		fmt.Printf("  designed durability: %s\n", *r.DesignedDurability)
	}
	if r.SourceURL != nil {
		fmt.Printf("  redundancy source: %s\n", *r.SourceURL)
	}
}
