//go:build !kopiabench

package e2eproduction_test

import "testing"

func epicWWorkloads() []epicWWorkload {
	return []epicWWorkload{
		{name: "wide", entries: 606, filesPerGroup: 100, groupDepth: 1, fileBytes: 4 << 10},
		{name: "wide-source-dropped", entries: 303, filesPerGroup: 100, groupDepth: 1, fileBytes: 4 << 10, dropSource: true},
		{name: "mostly-directories", entries: 200, filesPerGroup: 1, groupDepth: 9, fileBytes: 4 << 10},
	}
}

func measurePhase(_ *testing.T, _ string, fn func()) { fn() }

func finishEpicWRecord(_ *testing.T, _ epicWResult) {}

const epicWRestoreStride = 1
