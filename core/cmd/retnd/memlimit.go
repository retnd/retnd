package main

import (
	"context"

	"github.com/retnd/retnd/core/internal/obs"
)

type memoryLimit struct {
	Limit       int64
	Source      string
	MemoryBytes int64
	Entries     int64
}

var startMemoryLimit memoryLimit

func applySoftMemoryLimit(_ string, _ func(string) string, _ func(int64) int64) memoryLimit {
	return memoryLimit{Source: "none"}
}

func logMemoryLimit(_ context.Context, _ *obs.Logger, _ memoryLimit) {}
