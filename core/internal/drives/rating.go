package drives

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const (
	WearRatingThresholdPercent = 5

	RatingSourceSetting = "setting"
	RatingSourceTable   = "table"
	RatingSourceWear    = "wear"

	bytesPerTB = 1e12
)

//go:embed ratings.json
var embeddedRatings []byte

type TableEntry struct {
	Brand             string   `json:"brand"`
	Series            string   `json:"series"`
	Kind              string   `json:"kind"`
	CapacityGB        uint64   `json:"capacity_gb"`
	ModelPatterns     []string `json:"model_patterns"`
	TBWTB             *float64 `json:"tbw_tb"`
	WorkloadTBPerYear *float64 `json:"workload_tb_per_year"`
	SourceURL         string   `json:"source_url"`
	Confidence        string   `json:"confidence"`

	compiled []compiledPattern
}

type compiledPattern struct {
	match   *regexp.Regexp
	exclude *regexp.Regexp
}

func (c compiledPattern) matches(model string) bool {
	return c.match.MatchString(model) && (c.exclude == nil || !c.exclude.MatchString(model))
}

func compilePattern(p string) (compiledPattern, error) {
	start := strings.Index(p, "(?!")
	if start < 0 {
		re, err := regexp.Compile(p)
		return compiledPattern{match: re}, err
	}
	end := strings.Index(p[start:], ")")
	prefix := p[:start]
	if end < 0 || !strings.HasPrefix(prefix, "^") {
		return compiledPattern{}, fmt.Errorf("a negative lookahead is only read after an anchored prefix")
	}
	end += start
	rest := p[end+1:]
	if strings.Contains(rest, "(?!") {
		return compiledPattern{}, fmt.Errorf("only one negative lookahead per pattern is read")
	}
	match, err := regexp.Compile(prefix + rest)
	if err != nil {
		return compiledPattern{}, err
	}
	exclude, err := regexp.Compile(prefix + p[start+3:end])
	if err != nil {
		return compiledPattern{}, err
	}
	return compiledPattern{match: match, exclude: exclude}, nil
}

type Table struct {
	CollectedOn string       `json:"collected_on"`
	Entries     []TableEntry `json:"entries"`
}

func LoadTable(data []byte) (*Table, error) {
	var t Table
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&t); err != nil {
		return nil, fmt.Errorf("drives: ratings table: %w", err)
	}
	for i := range t.Entries {
		e := &t.Entries[i]
		for _, p := range e.ModelPatterns {
			re, err := compilePattern(p)
			if err != nil {
				return nil, fmt.Errorf("drives: ratings table: %s %s: pattern %q: %w", e.Brand, e.Series, p, err)
			}
			e.compiled = append(e.compiled, re)
		}
	}
	return &t, nil
}

var (
	embeddedOnce  sync.Once
	embeddedTable *Table
	embeddedErr   error
)

func EmbeddedTable() (*Table, error) {
	embeddedOnce.Do(func() { embeddedTable, embeddedErr = LoadTable(embeddedRatings) })
	return embeddedTable, embeddedErr
}

func (t *Table) Match(model string, sizeBytes uint64) (TableEntry, bool) {
	var best *TableEntry
	var bestGap uint64
	for i := range t.Entries {
		e := &t.Entries[i]
		matched := false
		for _, re := range e.compiled {
			if re.matches(model) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		gap := capacityGap(e.CapacityGB, sizeBytes)
		if best == nil || gap < bestGap || (gap == bestGap && confidenceRank(e.Confidence) > confidenceRank(best.Confidence)) {
			best, bestGap = e, gap
		}
	}
	if best == nil || sizeBytes > 0 && bestGap*20 > sizeBytes {
		return TableEntry{}, false
	}
	return *best, true
}

func capacityGap(capacityGB, sizeBytes uint64) uint64 {
	if sizeBytes == 0 {
		return 0
	}
	want := capacityGB * bytesPerGB
	if want > sizeBytes {
		return want - sizeBytes
	}
	return sizeBytes - want
}

func confidenceRank(c string) int {
	switch c {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

type Rating struct {
	TBWBytes             uint64
	WorkloadBytesPerYear uint64
	Source               string
	SourceURL            string
	Confidence           string
}

type RatingInput struct {
	SettingTBW      *float64
	Entry           *TableEntry
	WrittenBytes    uint64
	WearUsedPercent *float64
}

func ChooseRating(in RatingInput) (Rating, bool) {
	if in.SettingTBW != nil && *in.SettingTBW > 0 {
		return Rating{TBWBytes: tbBytes(*in.SettingTBW), Source: RatingSourceSetting}, true
	}
	if in.Entry != nil {
		e := in.Entry
		r := Rating{Source: RatingSourceTable, SourceURL: e.SourceURL, Confidence: e.Confidence}
		if e.TBWTB != nil && *e.TBWTB > 0 {
			r.TBWBytes = tbBytes(*e.TBWTB)
		}
		if e.WorkloadTBPerYear != nil && *e.WorkloadTBPerYear > 0 {
			r.WorkloadBytesPerYear = tbBytes(*e.WorkloadTBPerYear)
		}
		if r.TBWBytes > 0 || r.WorkloadBytesPerYear > 0 {
			return r, true
		}
	}
	if in.WearUsedPercent != nil && *in.WearUsedPercent > WearRatingThresholdPercent && in.WrittenBytes > 0 {
		rated := float64(in.WrittenBytes) / (*in.WearUsedPercent / 100)
		return Rating{TBWBytes: uint64(rated), Source: RatingSourceWear}, true
	}
	return Rating{}, false
}

func tbBytes(tb float64) uint64 { return uint64(tb * bytesPerTB) }
