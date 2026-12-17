package lessons

import (
	_ "embed"
	"encoding/json"
)

//go:embed chord_string_baseline.json
var chordStringBaselineJSON []byte

type stringBaselineEntry struct {
	String   int     `json:"string"`
	Sounding bool    `json:"sounding"`
	N        int     `json:"n"`
	P5       float64 `json:"p5"`
	P10      float64 `json:"p10"`
	P25      float64 `json:"p25"`
	P50      float64 `json:"p50"`
	P75      float64 `json:"p75"`
	P90      float64 `json:"p90"`
	P95      float64 `json:"p95"`
}

type chordBaselineEntry struct {
	Chord   string                 `json:"chord"`
	Strings [6]stringBaselineEntry `json:"strings"`
}

type baselineTableData struct {
	Source   string                        `json:"source"`
	Excerpts int                           `json:"excerpts"`
	Chords   map[string]chordBaselineEntry `json:"chords"`
}

var loadedBaseline = func() baselineTableData {
	var tbl baselineTableData
	if err := json.Unmarshal(chordStringBaselineJSON, &tbl); err != nil {
		panic("lessons: invalid embedded chord_string_baseline.json: " + err.Error())
	}
	return tbl
}()

// chordStringBaselineP5 returns the GuitarSet-derived 5th percentile of relative
// band energy (string_band_energy[i] / sum_sounding_band_energy) for a chord and string.
func chordStringBaselineP5(chordName string, strIdx int) (float64, bool) {
	if strIdx < 0 || strIdx >= 6 {
		return 0, false
	}
	cb, ok := loadedBaseline.Chords[chordName]
	if !ok {
		return 0, false
	}
	sb := cb.Strings[strIdx]
	if !sb.Sounding || sb.N == 0 {
		return 0, false
	}
	return sb.P5, true
}
