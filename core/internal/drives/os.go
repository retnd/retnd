package drives

import (
	"os"
	"path/filepath"
	"sort"
)

type OSSysfs struct{ Root string }

func (s OSSysfs) ReadLink(name string) (string, error) {
	return os.Readlink(filepath.Join(s.Root, name))
}

func (s OSSysfs) ReadFile(name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(s.Root, name))
	return string(b), err
}

func (s OSSysfs) ReadDir(name string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Root, name))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

func (s OSSysfs) Exists(name string) bool {
	_, err := os.Stat(filepath.Join(s.Root, name))
	return err == nil
}

func LocateOnThisHost(sysRoot, mountInfoPath string) func(string) Location {
	return func(p string) Location {
		data, err := os.ReadFile(mountInfoPath)
		if err != nil {
			return Location{Path: p, Unavailable: "this host's mount table cannot be read"}
		}
		return Resolver{Sys: OSSysfs{Root: sysRoot}, Mounts: ParseMountInfo(string(data))}.Locate(p)
	}
}

func DiskstatsOnThisHost(path string) func() (string, error) {
	return func() (string, error) {
		b, err := os.ReadFile(path)
		return string(b), err
	}
}
