package drives

import (
	"path"
	"sort"
	"strconv"
	"strings"
)

type Sysfs interface {
	ReadLink(name string) (string, error)
	ReadFile(name string) (string, error)
	ReadDir(name string) ([]string, error)
	Exists(name string) bool
}

type Mount struct {
	Point  string
	Dev    string
	FSType string
	Source string
}

type Device struct {
	Name       string
	Path       string
	Rotational bool
	Vendor     string
	Model      string
	SizeBytes  uint64
	Virtual    bool
}

type Location struct {
	Path        string
	Drives      []Device
	Layers      []string
	Unavailable string
}

type Resolver struct {
	Sys    Sysfs
	Mounts []Mount
}

var networkFilesystems = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true,
	"9p": true, "ceph": true, "glusterfs": true, "afs": true, "lustre": true,
}

var memoryFilesystems = map[string]bool{
	"tmpfs": true, "ramfs": true, "overlay": true, "proc": true, "sysfs": true, "devtmpfs": true,
}

func ParseMountInfo(data string) []Mount {
	var mounts []Mount
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if sep < 6 || len(fields) < sep+3 {
			continue
		}
		mounts = append(mounts, Mount{
			Point:  unescapeMount(fields[4]),
			Dev:    fields[2],
			FSType: fields[sep+1],
			Source: fields[sep+2],
		})
	}
	return mounts
}

func unescapeMount(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (r Resolver) mountFor(p string) (Mount, bool) {
	var best Mount
	found := false
	for _, m := range r.Mounts {
		if p != m.Point && !strings.HasPrefix(p, strings.TrimSuffix(m.Point, "/")+"/") {
			continue
		}
		if !found || len(m.Point) >= len(best.Point) {
			best, found = m, true
		}
	}
	return best, found
}

func (r Resolver) Locate(p string) Location {
	loc := Location{Path: p}
	m, ok := r.mountFor(path.Clean(p))
	if !ok {
		loc.Unavailable = "no mount found for the path"
		return loc
	}
	if networkFilesystems[m.FSType] || strings.HasPrefix(m.FSType, "fuse.") && !strings.HasPrefix(m.Source, "/dev/") {
		loc.Unavailable = "network share"
		return loc
	}
	if memoryFilesystems[m.FSType] {
		loc.Unavailable = "not a block device (" + m.FSType + ")"
		return loc
	}
	name, ok := r.blockName(m)
	if !ok {
		loc.Unavailable = "the filesystem's block device cannot be resolved"
		return loc
	}
	leaves := map[string]bool{}
	layers := map[string]bool{}
	r.walk(name, leaves, layers, 0)
	if len(leaves) == 0 {
		loc.Unavailable = "no physical drive found under " + name
		return loc
	}
	for n := range leaves {
		loc.Drives = append(loc.Drives, r.device(n))
	}
	sort.Slice(loc.Drives, func(i, j int) bool { return loc.Drives[i].Name < loc.Drives[j].Name })
	for n := range layers {
		loc.Layers = append(loc.Layers, n)
	}
	sort.Strings(loc.Layers)
	return loc
}

func (r Resolver) blockName(m Mount) (string, bool) {
	if target, err := r.Sys.ReadLink("dev/block/" + m.Dev); err == nil {
		return path.Base(target), true
	}
	if strings.HasPrefix(m.Source, "/dev/") {
		name := strings.TrimPrefix(m.Source, "/dev/")
		if r.Sys.Exists("class/block/" + name) {
			return name, true
		}
	}
	if mapped := strings.TrimPrefix(m.Source, "/dev/mapper/"); mapped != m.Source {
		entries, _ := r.Sys.ReadDir("class/block")
		for _, e := range entries {
			if v, err := r.Sys.ReadFile("class/block/" + e + "/dm/name"); err == nil && strings.TrimSpace(v) == mapped {
				return e, true
			}
		}
	}
	return "", false
}

const maxLayerDepth = 16

func (r Resolver) walk(name string, leaves, layers map[string]bool, depth int) {
	if depth > maxLayerDepth {
		return
	}
	if r.Sys.Exists("class/block/" + name + "/partition") {
		layers[name] = true
		if target, err := r.Sys.ReadLink("class/block/" + name); err == nil {
			r.walk(path.Base(path.Dir(target)), leaves, layers, depth+1)
		}
		return
	}
	slaves, err := r.Sys.ReadDir("class/block/" + name + "/slaves")
	if err == nil && len(slaves) > 0 {
		layers[name] = true
		for _, s := range slaves {
			r.walk(s, leaves, layers, depth+1)
		}
		return
	}
	leaves[name] = true
}

func (r Resolver) device(name string) Device {
	base := "class/block/" + name + "/"
	d := Device{Name: name, Path: "/dev/" + name}
	if v, err := r.Sys.ReadFile(base + "queue/rotational"); err == nil {
		d.Rotational = strings.TrimSpace(v) == "1"
	}
	if v, err := r.Sys.ReadFile(base + "device/vendor"); err == nil {
		d.Vendor = strings.TrimSpace(v)
	}
	if v, err := r.Sys.ReadFile(base + "device/model"); err == nil {
		d.Model = strings.TrimSpace(v)
	}
	if v, err := r.Sys.ReadFile(base + "size"); err == nil {
		if sectors, perr := strconv.ParseUint(strings.TrimSpace(v), 10, 64); perr == nil {
			d.SizeBytes = sectors * 512
		}
	}
	d.Virtual = virtualDeviceName(name) || IsVirtualIdentity(d.Vendor, d.Model)
	return d
}

func virtualDeviceName(name string) bool {
	for _, p := range []string{"vd", "xvd", "nbd", "loop", "zram", "ram"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
