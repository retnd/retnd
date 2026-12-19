package machines

import (
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/tests/dockerlease"
)

type ShipperCopy struct{ From, To string }

type ShipperSpec struct {
	Image   string
	Args    []string
	Env     []string
	Network string
	Copies  []ShipperCopy
}

type Shipper struct{ id string }

const shipperDockerTimeout = 90 * time.Second

func ReceiverURL(t *testing.T, port int) (url, network string) {
	t.Helper()
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return fmt.Sprintf("http://host.docker.internal:%d", port), ""
	}

	self, err := os.Hostname()
	if err != nil {
		t.Fatalf("machines: this container would not say its own name: %v", err)
	}
	if mountinfo, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if id := containerIDFromMountinfo(string(mountinfo)); id != "" {
			self = id
		}
	}
	if mode, _, err := dockerRun(dockerNetworkTimeout, "inspect", "--format", "{{.HostConfig.NetworkMode}}", self); err == nil && strings.TrimSpace(mode) == "host" {
		return fmt.Sprintf("http://host.docker.internal:%d", port), ""
	}
	network = "o12-pipeline-" + shortID(t)
	createNetwork(t, network)
	t.Cleanup(func() {
		_, _, _ = dockerRun(dockerNetworkTimeout, "network", "disconnect", "--force", network, self)
		removeNetwork(t, network)
	})
	if _, stderr, err := dockerRun(dockerNetworkTimeout, "network", "connect", network, self); err != nil {
		t.Fatalf("machines: could not join %s to the network %s: %v\n%s", self, network, err, stderr)
	}
	ip, stderr, err := dockerRun(dockerNetworkTimeout, "inspect", "--format",
		fmt.Sprintf("{{(index .NetworkSettings.Networks %q).IPAddress}}", network), self)
	if err != nil || net.ParseIP(ip) == nil {
		t.Fatalf("machines: %s has no address on the network %s (got %q): %v\n%s", self, network, ip, err, stderr)
	}
	return fmt.Sprintf("http://%s:%d", ip, port), network
}

func containerIDFromMountinfo(mountinfo string) string {
	for _, line := range strings.Split(mountinfo, "\n") {
		_, rest, found := strings.Cut(line, "/containers/")
		if !found {
			continue
		}
		id, _, _ := strings.Cut(rest, "/")
		if raw, err := hex.DecodeString(id); err == nil && len(raw) == 32 {
			return id
		}
	}
	return ""
}

func StartShipper(t *testing.T, spec ShipperSpec) *Shipper {
	t.Helper()
	ensureImageStaged(t, func(string) {}, spec.Image)

	create := []string{"create", dockerlease.LabelFlag, dockerlease.LabelSpec}
	for _, e := range spec.Env {
		create = append(create, "-e", e)
	}
	if spec.Network != "" {
		create = append(create, "--network", spec.Network)
	} else {
		create = append(create, "--add-host=host.docker.internal:host-gateway")
	}
	create = append(create, spec.Image)
	create = append(create, spec.Args...)

	id, stderr, err := dockerRun(shipperDockerTimeout, create...)
	if err != nil || id == "" {
		t.Fatalf("machines: could not create a container from %s: %v\n%s", spec.Image, err, stderr)
	}
	t.Cleanup(func() { _, _, _ = dockerRun(dockerRemoveTimeout, "rm", "-f", id) })

	for _, c := range spec.Copies {
		if _, stderr, err := dockerRun(shipperDockerTimeout, "cp", c.From, id+":"+c.To); err != nil {
			t.Fatalf("machines: could not copy %s into %s of %s: %v\n%s", c.From, c.To, spec.Image, err, stderr)
		}
	}
	if _, stderr, err := dockerRun(shipperDockerTimeout, "start", id); err != nil {
		t.Fatalf("machines: could not start the %s container: %v\n%s", spec.Image, err, stderr)
	}
	return &Shipper{id: id}
}

func (s *Shipper) Logs(t *testing.T) string {
	t.Helper()
	stdout, stderr, err := dockerRun(30*time.Second, "logs", s.id)
	if err != nil {
		return fmt.Sprintf("(its logs could not be read: %v)", err)
	}
	return strings.TrimSpace(stdout + "\n" + stderr)
}
