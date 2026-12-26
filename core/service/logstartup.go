package service

import (
	"context"
	"io"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/obs"
)

func LogStartup(ctx context.Context, w io.Writer, binaryVersion, commit string) {
	info := app.BuildVersionInfo(binaryVersion, commit)
	l := obs.New(w, obs.LevelFromEnv())
	l.Startup(ctx, info.BinaryVersion, info.Commit, info.GoVersion)
	l.RcloneVersion(ctx, info.RcloneVersion)
}
