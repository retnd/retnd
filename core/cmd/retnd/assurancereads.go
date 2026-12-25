package main

import (
	"context"
	"fmt"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func assuranceReadsWire(a service.AssuranceReads) apicontract.AssuranceReadsResponse {
	out := apicontract.AssuranceReadsResponse{
		GeneratedAt: a.GeneratedAt.UTC().Format(time.RFC3339), Since: a.Since.UTC().Format(time.RFC3339), LocalBytes: a.LocalBytes,
		BytesToday: []apicontract.AssuranceReadByOp{}, Modes: []apicontract.AssuranceReadsMode{}, Sets: []apicontract.AssuranceReadsSet{},
		PollIntervalSeconds: secs(a.PollInterval), ScrubCadenceSeconds: secs(a.ScrubCadence),
		ReadBudgetPerDayBytes: a.ReadBudgetPerDay, ReadRateLimitBytesPerSecond: a.ReadRateLimit,
	}
	if a.ReadBudgetRemaining != nil {
		out.ReadBudgetRemainingBytes = *a.ReadBudgetRemaining
	}
	if a.LastFullCoverageAt != nil {
		out.LastFullCoverageAt = a.LastFullCoverageAt.UTC().Format(time.RFC3339)
	}
	for _, o := range a.BytesToday {
		out.BytesToday = append(out.BytesToday, apicontract.AssuranceReadByOp{Op: o.Op, Bytes: o.Bytes})
	}
	for _, s := range a.Sets {
		set := apicontract.AssuranceReadsSet{BackupSetID: s.BackupSetID, Priority: s.Priority, LocalBytes: s.LocalBytes}
		if s.CoverageAge != nil {
			set.CoverageAgeSeconds = secs(*s.CoverageAge)
		}
		out.Sets = append(out.Sets, set)
	}
	for _, m := range a.Modes {
		out.Modes = append(out.Modes, apicontract.AssuranceReadsMode{
			Priority: m.Priority, BytesPerDay: m.BytesPerDay, BytesPerDayIsUpperBound: m.BytesPerDayIsUpperBound,
			MostBytesPerDay: m.MostBytesPerDay, LongestUndetectedSeconds: secs(m.LongestUndetected),
			LongestUndetectedIsLowerBound: m.LongestUndetectedIsLowerBound, MetadataChangeFoundWithinSeconds: secs(m.MetadataChangeFoundWithin),
		})
	}
	return out
}

func assuranceReadsJSON(a service.AssuranceReads) any {
	wire := assuranceReadsWire(a)
	if a.ReadBudgetRemaining == nil || *a.ReadBudgetRemaining != 0 {
		return wire
	}
	return struct {
		apicontract.AssuranceReadsResponse
		ReadBudgetRemainingBytes int64 `json:"read_budget_remaining_bytes"`
	}{AssuranceReadsResponse: wire}
}

func cmdAssuranceReads(args []string) int {
	fs, cfgPath := newFlagSet("assurance reads")
	asJSON := fs.Bool("json", false, "print the read plan as JSON, the same object GET /api/v1/assurance/reads serves")
	set := fs.String("backup-set", "", "narrow the answer to one source/backup-set")
	operands, err := parseFlagsAroundOperands(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(operands) != 0 {
		return usageError("assurance reads takes no argument; %q is one", operands[0])
	}
	svc, cleanup, err := openBackupServiceForRead(context.Background(), *cfgPath, *asJSON)
	defer cleanup()
	if err != nil {
		return fail(err)
	}
	reads, err := svc.AssuranceReads(context.Background(), *set)
	if err != nil {
		return fail(err)
	}
	if *asJSON {
		return printWorkflowJSON(assuranceReadsJSON(reads))
	}
	printAssuranceReads(reads)
	return 0
}

func printAssuranceReads(a service.AssuranceReads) {
	fmt.Printf("local copies: %d bytes in %d set(s)\n", a.LocalBytes, len(a.Sets))
	for _, s := range a.Sets {
		fmt.Printf("  %s  %s  %d bytes\n", s.BackupSetID, s.Priority, s.LocalBytes)
	}
	fmt.Println("the read counts below are this command's own process, not the running daemon's: ask GET /api/v1/assurance/reads for those")
	if len(a.BytesToday) == 0 {
		fmt.Printf("read since %s: nothing counted yet\n", a.Since.Local().Format(time.RFC3339))
	}
	for _, o := range a.BytesToday {
		fmt.Printf("read since %s, %s: %d bytes\n", a.Since.Local().Format(time.RFC3339), o.Op, o.Bytes)
	}
	if a.ReadBudgetPerDay == 0 {
		fmt.Println("daily budget: none")
	} else if a.ReadBudgetRemaining != nil {
		fmt.Printf("daily budget: %d bytes, %d left\n", a.ReadBudgetPerDay, *a.ReadBudgetRemaining)
	} else {
		fmt.Printf("daily budget: %d bytes\n", a.ReadBudgetPerDay)
	}
	fmt.Println("the budget is a rolling 24 hours and the reads above count from local midnight, so the two are not expected to add up")
	if a.ReadRateLimit == 0 {
		fmt.Println("read rate limit: none")
	} else {
		fmt.Printf("read rate limit: %d bytes per second\n", a.ReadRateLimit)
	}
	for _, m := range a.Modes {
		atMost, atLeast := "", ""
		if m.BytesPerDayIsUpperBound {
			atMost = "at most "
		}
		if m.LongestUndetectedIsLowerBound {
			atLeast = "at least "
		}
		fmt.Printf("%s: %s%d bytes a day, a flipped bit can go unnoticed %s%s, a changed file is found within %s\n",
			m.Priority, atMost, m.BytesPerDay, atLeast, m.LongestUndetected, m.MetadataChangeFoundWithin)
	}
}
