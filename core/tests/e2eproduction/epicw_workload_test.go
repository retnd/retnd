package e2eproduction_test

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
)

const epicWChangeEvery = 100

var epicWFullNames = []string{"wide-100k", "wide-1m", "mostly-directories-1m"}

type epicWWorkload struct {
	name              string
	entries           int
	filesPerGroup     int
	emptyDirsPerGroup int
	fileBytes         int
}

func (w epicWWorkload) groups() int {
	return w.entries / (1 + w.filesPerGroup + w.emptyDirsPerGroup)
}

func (w epicWWorkload) files() int { return w.groups() * w.filesPerGroup }

func (w epicWWorkload) directories() int { return w.groups() * (1 + w.emptyDirsPerGroup) }

func (w epicWWorkload) logicalBytes() int64 { return int64(w.files()) * int64(w.fileBytes) }

func (w epicWWorkload) filePath(i int) string {
	return fmt.Sprintf("g%06d/f%03d.bin", i/w.filesPerGroup, i%w.filesPerGroup)
}

func (w epicWWorkload) emptyDirPath(group, k int) string {
	return fmt.Sprintf("g%06d/e%03d", group, k)
}

func (w epicWWorkload) isChanged(i int) bool { return i%epicWChangeEvery == 0 }

func (w epicWWorkload) changedFiles() int { return (w.files() + epicWChangeEvery - 1) / epicWChangeEvery }

func (w epicWWorkload) generation(i int) int {
	if w.isChanged(i) {
		return 1
	}

	return 0
}

func epicWPayload(i, generation, size int) []byte {
	var seed [32]byte

	binary.LittleEndian.PutUint64(seed[:8], uint64(i))
	binary.LittleEndian.PutUint64(seed[8:16], uint64(generation))

	payload := make([]byte, size)
	_, _ = rand.NewChaCha8(seed).Read(payload)

	return payload
}
