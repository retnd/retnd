package main

import (
	"fmt"

	"github.com/retnd/retnd/core/service"
)

func snapshotApplyHeadline(set string, applied service.SnapshotRetentionPreview) string {
	held := 0
	for _, v := range applied.Verdicts {
		if v.Action == "REFUSE" && v.HoldReason != "" {
			held++
		}
	}
	switch {
	case applied.DeleteCount == 0 && held > 0:
		return fmt.Sprintf("%s: plan %s held: nothing was deleted", set, applied.PlanID)
	case held > 0:
		return fmt.Sprintf("%s: applied plan %s: %d deleted, %d held", set, applied.PlanID, applied.DeleteCount, held)
	}
	return fmt.Sprintf("%s: applied plan %s: %d deleted", set, applied.PlanID, applied.DeleteCount)
}
