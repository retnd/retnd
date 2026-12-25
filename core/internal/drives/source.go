package drives

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/procseam"
)

const smartctlTimeout = 60 * time.Second

type Setting struct {
	Path     string
	Type     string
	RatedTBW *float64
}

type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type Source interface {
	Name() string
	Read(ctx context.Context, s Setting) (Reading, time.Time, error)
}

func SmartctlArgs(path, deviceType string) []string {
	args := []string{"--json", "--info", "--health", "--attributes", "--nocheck=standby"}
	if deviceType != "" {
		args = append(args, "--device="+deviceType)
	}
	return append(args, path)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smartctlTimeout)
	defer cancel()
	var stdout bytes.Buffer
	cmd := procseam.CommandContext(ctx, name, args...)
	cmd.Stdout = &stdout
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && stdout.Len() > 0 {
		return stdout.Bytes(), nil
	}
	return stdout.Bytes(), err
}

type SmartctlSource struct {
	Binary string
	Runner Runner
	Now    func() time.Time
}

func (s SmartctlSource) Name() string { return "smartctl" }

func (s SmartctlSource) Read(ctx context.Context, set Setting) (Reading, time.Time, error) {
	out, err := s.Runner.Run(ctx, s.Binary, SmartctlArgs(set.Path, set.Type)...)
	if len(out) == 0 {
		if err == nil {
			err = errors.New("no output")
		}
		return Reading{}, time.Time{}, fmt.Errorf("drives: smartctl %s: %w", set.Path, err)
	}
	r, perr := ParseSmartctl(out)
	if perr != nil {
		return Reading{}, time.Time{}, perr
	}
	return r, s.Now(), nil
}

func FindSmartctl(configured string, lookPath func(string) (string, error), stat func(string) (os.FileInfo, error)) (string, bool) {
	if configured != "" {
		info, err := stat(configured)
		return configured, err == nil && !info.IsDir()
	}
	p, err := lookPath("smartctl")
	return p, err == nil
}

type ReportFileSource struct {
	Path     string
	ReadFile func(string) ([]byte, error)
	Stat     func(string) (os.FileInfo, error)
}

func (s ReportFileSource) Name() string { return "report_file" }

func (s ReportFileSource) Read(ctx context.Context, set Setting) (Reading, time.Time, error) {
	raw, err := s.ReadFile(s.Path)
	if err != nil {
		return Reading{}, time.Time{}, fmt.Errorf("drives: report file: %w", err)
	}
	docs, err := splitReport(raw)
	if err != nil {
		return Reading{}, time.Time{}, err
	}
	info, err := s.Stat(s.Path)
	if err != nil {
		return Reading{}, time.Time{}, fmt.Errorf("drives: report file: %w", err)
	}
	for _, doc := range docs {
		r, perr := ParseSmartctl(doc)
		if perr != nil {
			continue
		}
		if r.Device == set.Path && sameDeviceType(set.Type, r.DeviceType) {
			return r, info.ModTime(), nil
		}
	}
	return Reading{}, time.Time{}, fmt.Errorf("drives: report file has no entry for %s", set.Path)
}

func splitReport(raw []byte) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("drives: report file is empty")
	}
	if trimmed[0] == '[' {
		var docs []json.RawMessage
		if err := json.Unmarshal(trimmed, &docs); err != nil {
			return nil, fmt.Errorf("drives: report file is not a JSON array of smartctl documents: %w", err)
		}
		return docs, nil
	}
	var wrapped struct {
		Devices []json.RawMessage `json:"devices"`
	}
	if err := json.Unmarshal(trimmed, &wrapped); err != nil {
		return nil, fmt.Errorf("drives: report file is not JSON: %w", err)
	}
	if wrapped.Devices == nil {
		return []json.RawMessage{json.RawMessage(trimmed)}, nil
	}
	return wrapped.Devices, nil
}

func sameDeviceType(configured, reported string) bool {
	if configured == "" {
		return true
	}
	tail := func(t string) string { return t[strings.LastIndex(t, "+")+1:] }
	return tail(configured) == tail(reported)
}

func ControllerPath(namespacePath string) string {
	name := strings.TrimPrefix(namespacePath, "/dev/")
	if !strings.HasPrefix(name, "nvme") {
		return namespacePath
	}
	for i := len("nvme"); i < len(name); i++ {
		if name[i] == 'n' && i > len("nvme") {
			return "/dev/" + name[:i]
		}
	}
	return namespacePath
}
