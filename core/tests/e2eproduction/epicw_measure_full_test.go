//go:build kopiabench

package e2eproduction_test

import "testing"

func epicWWorkloads() []epicWWorkload { return nil }

func measurePhase(_ *testing.T, _ string, fn func()) { fn() }

func finishEpicWRecord(_ *testing.T, _ epicWResult) {}

const epicWRestoreStride = 1
