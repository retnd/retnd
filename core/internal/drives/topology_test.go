package drives

import (
	"errors"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type fakeSys struct {
	files map[string]string
	links map[string]string
}

func newFakeSys() *fakeSys {
	return &fakeSys{files: map[string]string{}, links: map[string]string{}}
}

func (f *fakeSys) ReadLink(name string) (string, error) {
	if v, ok := f.links[name]; ok {
		return v, nil
	}
	return "", errors.New("not a link")
}

func (f *fakeSys) ReadFile(name string) (string, error) {
	if v, ok := f.files[name]; ok {
		return v, nil
	}
	return "", errors.New("no such file")
}

func (f *fakeSys) Exists(name string) bool {
	if _, ok := f.files[name]; ok {
		return true
	}
	if _, ok := f.links[name]; ok {
		return true
	}
	prefix := name + "/"
	for k := range f.files {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	for k := range f.links {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

func (f *fakeSys) ReadDir(name string) ([]string, error) {
	prefix := name + "/"
	seen := map[string]bool{}
	for k := range f.files {
		if strings.HasPrefix(k, prefix) {
			seen[strings.SplitN(strings.TrimPrefix(k, prefix), "/", 2)[0]] = true
		}
	}
	if len(seen) == 0 {
		return nil, errors.New("no such directory")
	}
	var out []string
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

func (f *fakeSys) disk(name, majmin string, rotational bool, vendor, model string, sectors string) {
	f.links["dev/block/"+majmin] = "../../devices/pci0000:00/block/" + name
	f.links["class/block/"+name] = "../../devices/pci0000:00/block/" + name
	r := "0"
	if rotational {
		r = "1"
	}
	f.files["class/block/"+name+"/queue/rotational"] = r + "\n"
	f.files["class/block/"+name+"/size"] = sectors + "\n"
	if vendor != "" {
		f.files["class/block/"+name+"/device/vendor"] = vendor + "\n"
		f.files["class/block/"+name+"/device/model"] = model + "\n"
	}
}

func (f *fakeSys) partition(parent, name, majmin string) {
	f.links["dev/block/"+majmin] = "../../devices/pci0000:00/block/" + parent + "/" + name
	f.links["class/block/"+name] = "../../devices/pci0000:00/block/" + parent + "/" + name
	f.files["class/block/"+name+"/partition"] = "1\n"
}

func (f *fakeSys) stacked(name, majmin string, slaves ...string) {
	f.links["dev/block/"+majmin] = "../../devices/virtual/block/" + name
	f.links["class/block/"+name] = "../../devices/virtual/block/" + name
	for _, s := range slaves {
		f.links["class/block/"+name+"/slaves/"+s] = "../../" + s
		f.files["class/block/"+name+"/slaves/"+s] = ""
	}
}

func driveNames(l Location) []string {
	var out []string
	for _, d := range l.Drives {
		out = append(out, d.Name)
	}
	return out
}

const mountinfo = `22 1 8:1 / /data rw,relatime - ext4 /dev/sda1 rw
23 1 9:0 / /raid rw,relatime - ext4 /dev/md0 rw
24 1 253:0 / /lvm rw,relatime - xfs /dev/mapper/vg-lv rw
25 1 259:2 / /nvme rw,relatime - ext4 /dev/nvme0n1p2 rw
26 1 0:44 / /pool rw,relatime - btrfs /dev/sde1 rw
27 1 0:50 / /share rw,relatime - nfs4 nas:/export rw
28 1 254:1 / /vm rw,relatime - ext4 /dev/vda1 rw
29 1 8:1 / /data/with\040space rw,relatime - ext4 /dev/sda1 rw
30 1 0:55 / /ram rw - tmpfs tmpfs rw
31 1 8:81 / /hyper rw - ext4 /dev/sdz1 rw
`

func testResolver() Resolver {
	s := newFakeSys()
	s.disk("sda", "8:0", false, "ATA", "Samsung SSD 860", "1953525168")
	s.partition("sda", "sda1", "8:1")
	s.disk("sdb", "8:16", true, "ATA", "WDC WD40EFRX", "7814037168")
	s.partition("sdb", "sdb1", "8:17")
	s.disk("sdc", "8:32", true, "ATA", "WDC WD40EFRX", "7814037168")
	s.partition("sdc", "sdc1", "8:33")
	s.stacked("md0", "9:0", "sdb1", "sdc1")
	s.disk("sdd", "8:48", false, "ATA", "CT500MX500SSD1", "976773168")
	s.partition("sdd", "sdd1", "8:49")
	s.stacked("dm-0", "253:0", "sdd1")
	s.disk("nvme0n1", "259:0", false, "", "", "976773168")
	s.partition("nvme0n1", "nvme0n1p2", "259:2")
	s.disk("sde", "8:64", false, "ATA", "ST1000DM010", "1953525168")
	s.partition("sde", "sde1", "8:65")
	s.disk("vda", "254:0", false, "", "", "20971520")
	s.partition("vda", "vda1", "254:1")
	s.disk("sdz", "8:80", false, "QEMU", "QEMU HARDDISK", "20971520")
	s.partition("sdz", "sdz1", "8:81")
	return Resolver{Sys: s, Mounts: ParseMountInfo(mountinfo)}
}

func TestLocateThroughAPartition(t *testing.T) {
	l := testResolver().Locate("/data/set-a/file")
	if !reflect.DeepEqual(driveNames(l), []string{"sda"}) || !reflect.DeepEqual(l.Layers, []string{"sda1"}) {
		t.Fatalf("%+v", l)
	}
	d := l.Drives[0]
	if d.Path != "/dev/sda" || d.Rotational || d.SizeBytes != 1953525168*512 || d.Model != "Samsung SSD 860" || d.Virtual {
		t.Fatalf("%+v", d)
	}
}

func TestLocateThroughMDRaidReachesEveryMember(t *testing.T) {
	l := testResolver().Locate("/raid/x")
	if !reflect.DeepEqual(driveNames(l), []string{"sdb", "sdc"}) {
		t.Fatalf("%+v", l)
	}
	if !reflect.DeepEqual(l.Layers, []string{"md0", "sdb1", "sdc1"}) {
		t.Fatalf("layers: %v", l.Layers)
	}
	if !l.Drives[0].Rotational {
		t.Fatal("rotational flag")
	}
}

func TestLocateThroughLVMAndDeviceMapper(t *testing.T) {
	l := testResolver().Locate("/lvm")
	if !reflect.DeepEqual(driveNames(l), []string{"sdd"}) || !reflect.DeepEqual(l.Layers, []string{"dm-0", "sdd1"}) {
		t.Fatalf("%+v", l)
	}
}

func TestLocateNVMeNamespacePartition(t *testing.T) {
	l := testResolver().Locate("/nvme/backups")
	if !reflect.DeepEqual(driveNames(l), []string{"nvme0n1"}) {
		t.Fatalf("%+v", l)
	}
}

func TestLocateBtrfsFallsBackToTheMountSource(t *testing.T) {
	l := testResolver().Locate("/pool")
	if !reflect.DeepEqual(driveNames(l), []string{"sde"}) {
		t.Fatalf("%+v", l)
	}
}

func TestLocateNetworkShareIsNotAvailable(t *testing.T) {
	l := testResolver().Locate("/share/a")
	if len(l.Drives) != 0 || l.Unavailable != "network share" {
		t.Fatalf("%+v", l)
	}
}

func TestLocateVirtualDisks(t *testing.T) {
	for _, p := range []string{"/vm", "/hyper"} {
		l := testResolver().Locate(p)
		if len(l.Drives) != 1 || !l.Drives[0].Virtual {
			t.Fatalf("%s: %+v", p, l)
		}
	}
}

func TestLocateMemoryFilesystemAndUnmountedPath(t *testing.T) {
	r := testResolver()
	if l := r.Locate("/ram/x"); l.Unavailable == "" || len(l.Drives) != 0 {
		t.Fatalf("%+v", l)
	}
	r.Mounts = nil
	if l := r.Locate("/anything"); l.Unavailable == "" {
		t.Fatalf("%+v", l)
	}
}

func TestLocatePicksTheLongestMountAndReadsEscapedSpaces(t *testing.T) {
	r := testResolver()
	mounts := ParseMountInfo(mountinfo)
	var found bool
	for _, m := range mounts {
		if m.Point == "/data/with space" {
			found = true
		}
	}
	if !found {
		t.Fatalf("octal escape in a mount point: %+v", mounts)
	}
	if l := r.Locate("/data/with space/f"); !reflect.DeepEqual(driveNames(l), []string{"sda"}) {
		t.Fatalf("%+v", l)
	}
	if got, _ := r.mountFor(path.Clean("/data/other")); got.Point != "/data" {
		t.Fatalf("%+v", got)
	}
}

func TestStackedDeviceCycleDoesNotLoop(t *testing.T) {
	s := newFakeSys()
	s.stacked("dm-1", "253:1", "dm-2")
	s.stacked("dm-2", "253:2", "dm-1")
	r := Resolver{Sys: s, Mounts: ParseMountInfo("22 1 253:1 / /loop rw - ext4 /dev/dm-1 rw\n")}
	if l := r.Locate("/loop"); len(l.Drives) != 0 || l.Unavailable == "" {
		t.Fatalf("%+v", l)
	}
}
