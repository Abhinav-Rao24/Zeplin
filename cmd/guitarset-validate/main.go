package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	srcSampleRate = 44100
	dstSampleRate = 48000
	fftSize       = 2048
	hopSize       = 1024
)

var openStringFreqs = [6]float64{82.41, 110.00, 146.83, 196.00, 246.94, 329.63}
var openStringMIDI = [6]int{40, 45, 50, 55, 59, 64}
var stringNames = [6]string{"low E", "A", "D", "G", "B", "high e"}

// Current hand-picked thresholds from lessons/orchestrator.go (not modified in this pass)
const (
	curMinActiveStringEnergy  = 0.01
	curMutedRelativeRatio     = 0.12
	curMutedAbsThreshold      = 0.015
	curBuzzHarmonicRatio      = 0.25
	curBuzzBroadbandThreshold = 0.08
)

var openChordFingerings = map[string][6]int{
	"C_Major": {-1, 3, 2, 0, 1, 0},
	"G_Major": {3, 2, 0, 0, 3, 3},
	"D_Major": {-1, -1, 0, 2, 3, 2},
	"E_Minor": {0, 2, 2, 0, 0, 0},
	"A_Minor": {-1, 0, 2, 2, 1, 0},
	"E_Major": {0, 2, 2, 1, 0, 0},
	"A_Major": {-1, 0, 2, 2, 2, 0},
	"D_Minor": {-1, -1, 0, 2, 3, 1},
}

var chordOrder = []string{
	"C_Major", "G_Major", "D_Major", "E_Minor",
	"A_Minor", "E_Major", "A_Major", "D_Minor",
}

var jamsChordMap = map[string]string{
	"C:maj": "C_Major", "C:maj/1": "C_Major",
	"G:maj": "G_Major", "G:maj/1": "G_Major",
	"D:maj": "D_Major", "D:maj/1": "D_Major",
	"E:min": "E_Minor", "E:min/1": "E_Minor",
	"A:min": "A_Minor", "A:min/1": "A_Minor",
	"E:maj": "E_Major", "E:maj/1": "E_Major",
	"A:maj": "A_Major", "A:maj/1": "A_Major",
	"D:min": "D_Minor", "D:min/1": "D_Minor",
}

type noteEvent struct {
	Time     float64 `json:"time"`
	Duration float64 `json:"duration"`
	Value    float64 `json:"value"`
}

type chordSegment struct {
	Time     float64 `json:"time"`
	Duration float64 `json:"duration"`
	Value    string  `json:"value"`
}

type stringBaseline struct {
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

type chordBaseline struct {
	Chord   string            `json:"chord"`
	Strings [6]stringBaseline `json:"strings"`
}

type baselineTable struct {
	Source   string                   `json:"source"`
	Excerpts int                      `json:"excerpts"`
	Chords   map[string]chordBaseline `json:"chords"`
}

type chordRelSample struct {
	chord string
	str   int
	rel   float64
}

type jamsAnnotation struct {
	Namespace string          `json:"namespace"`
	Data      json.RawMessage `json:"data"`
	Metadata  struct {
		DataSource string `json:"data_source"`
	} `json:"annotation_metadata"`
}

type jamsFile struct {
	Annotations []jamsAnnotation `json:"annotations"`
}

func main() {
	baseDir := filepath.Join("data", "guitarset")
	annZip, err := zip.OpenReader(filepath.Join(baseDir, "annotation.zip"))
	if err != nil {
		log.Fatalf("open annotation.zip: %v", err)
	}
	defer annZip.Close()

	monoZip, err := zip.OpenReader(filepath.Join(baseDir, "audio_mono-mic.zip"))
	if err != nil {
		log.Fatalf("open audio_mono-mic.zip: %v", err)
	}
	defer monoZip.Close()

	hexZip, err := zip.OpenReader(filepath.Join(baseDir, "audio_hex-pickup_debleeded.zip"))
	if err != nil {
		log.Fatalf("open audio_hex-pickup_debleeded.zip: %v", err)
	}
	defer hexZip.Close()

	monoIndex := indexZip(monoZip.File)
	hexIndex := indexZip(hexZip.File)

	// Accumulators
	var corrMono [6][]float64
	var corrHex [6][]float64

	var singleTotal [6]int
	var singleRank1 [6]int
	var singleEnergies [6][]float64
	var singleBuzzRatios [6][]float64
	var singleBroadband [6][]float64

	var bStringQuietestCount int
	var bStringFalseMutedCount int
	var bStringMultiEnergies []float64
	var bStringMultiRelRatios []float64

	// Learned baseline accumulators: chord -> string -> []relEnergy
	chordRelDist := make(map[string][6][]float64)
	for _, c := range chordOrder {
		chordRelDist[c] = [6][]float64{}
	}
	var bQuietChordSamples []chordRelSample
	var omittedStringSamples []chordRelSample

	// Harmonic decay (150-300ms vs 20-150ms) accumulators
	var ringingDecay []float64
	var deadDecay []float64

	var allLagSamples []int
	excerptsProcessed := 0

	for _, f := range annZip.File {
		if !strings.HasSuffix(f.Name, "_comp.jams") {
			continue
		}
		stem := strings.TrimSuffix(filepath.Base(f.Name), ".jams")
		monoFile := monoIndex[stem+"_mic.wav"]
		hexFile := hexIndex[stem+"_hex_cln.wav"]
		if monoFile == nil || hexFile == nil {
			continue
		}

		notesByString, chordSegs, err := parseJAMS(f)
		if err != nil {
			log.Printf("skip %s: %v", stem, err)
			continue
		}

		monoRaw, srM, chM, err := readWAVZip(monoFile)
		if err != nil || chM != 1 || srM != srcSampleRate {
			continue
		}
		hexRaw, srH, chH, err := readWAVZip(hexFile)
		if err != nil || chH != 6 || srH != srcSampleRate {
			continue
		}

		mono48 := resampleMono(monoRaw, srcSampleRate, dstSampleRate)
		hex48 := resampleHex(hexRaw, srcSampleRate, dstSampleRate)

		lag := estimateCrossCorrLag(mono48, hex48, 2400)
		allLagSamples = append(allLagSamples, lag)

		nSamples := len(mono48)
		for s := 0; s < 6; s++ {
			if len(hex48[s]) < nSamples {
				nSamples = len(hex48[s])
			}
		}

		for center := fftSize / 2; center+fftSize/2 < nSamples; center += hopSize {
			monoStart := center - fftSize/2 + lag
			hexStart := center - fftSize/2
			if monoStart < 0 || monoStart+fftSize > len(mono48) {
				continue
			}

			tSec := float64(center) / float64(dstSampleRate)

			var activeStrings []int
			var frets [6]int
			var tuningSum float64
			for s := 0; s < 6; s++ {
				frets[s] = -1
				for _, n := range notesByString[s] {
					if tSec >= n.Time && tSec <= n.Time+n.Duration {
						fret := int(math.Round(n.Value)) - openStringMIDI[s]
						if fret < 0 {
							fret = 0
						}
						frets[s] = fret
						tuningSum += (n.Value - math.Round(n.Value)) * 100.0
						activeStrings = append(activeStrings, s)
						break
					}
				}
			}
			if len(activeStrings) == 0 {
				continue
			}

			win := mono48[monoStart : monoStart+fftSize]
			if toDBFS(computeRMS(win)) < -45.0 {
				continue
			}

			// Hex channel energies in aligned window
			var hexE [6]float64
			var hexTotal float64
			for s := 0; s < 6; s++ {
				var sumSq float64
				hWin := hex48[s][hexStart : hexStart+fftSize]
				for _, v := range hWin {
					sumSq += v * v
				}
				hexE[s] = sumSq
				hexTotal += sumSq
			}
			if hexTotal < 1e-10 {
				continue
			}
			var hexNorm [6]float64
			for s := 0; s < 6; s++ {
				hexNorm[s] = hexE[s] / hexTotal
			}

			tuningOffset := tuningSum / float64(len(activeStrings))
			mag := magnitudeSpectrum(win)

			// For single-string rank test, evaluate all 6 strings using active fret for active
			// string and fret=0 for inactive strings (same as worklet when target frets unknown or open).
			// For multi-string / correlation, use the shape's frets (and fret=0 for open).
			var evalFrets [6]int
			for s := 0; s < 6; s++ {
				if frets[s] >= 0 {
					evalFrets[s] = frets[s]
				} else {
					evalFrets[s] = 0
				}
			}
			bandE, buzzR, bbE := computePerStringMetrics(mag, evalFrets, tuningOffset)

			// 1. Correlation samples on active strings
			for _, s := range activeStrings {
				corrMono[s] = append(corrMono[s], bandE[s])
				corrHex[s] = append(corrHex[s], hexNorm[s])
			}

			// 2 & 3. Single-string frames
			if len(activeStrings) == 1 {
				s := activeStrings[0]
				if hexNorm[s] > 0.50 { // clean single-string frame in hex too
					singleTotal[s]++
					bestIdx := 0
					for k := 1; k < 6; k++ {
						if bandE[k] > bandE[bestIdx] {
							bestIdx = k
						}
					}
					if bestIdx == s {
						singleRank1[s]++
					}
					singleEnergies[s] = append(singleEnergies[s], bandE[s])
					singleBuzzRatios[s] = append(singleBuzzRatios[s], buzzR[s])
					singleBroadband[s] = append(singleBroadband[s], bbE[s])
				}
			}

			// 4. B-string test on strums (>=3 active strings) where B (index 4) is quietest real string
			if len(activeStrings) >= 3 && frets[4] >= 0 && hexNorm[4] > 0.01 {
				bIsQuietest := true
				for _, s := range activeStrings {
					if s != 4 && hexNorm[s] < hexNorm[4] {
						bIsQuietest = false
						break
					}
				}
				if bIsQuietest {
					bStringQuietestCount++
					bStringMultiEnergies = append(bStringMultiEnergies, bandE[4])
					var maxActive float64
					for _, s := range activeStrings {
						if bandE[s] > maxActive {
							maxActive = bandE[s]
						}
					}
					if maxActive > 0 {
						bStringMultiRelRatios = append(bStringMultiRelRatios, bandE[4]/maxActive)
					}
					if maxActive >= curMinActiveStringEnergy &&
						bandE[4] < curMutedRelativeRatio*maxActive &&
						bandE[4] < curMutedAbsThreshold {
						bStringFalseMutedCount++
					}
				}
			}

			// 5. Learned baseline collection for the 8 open chords
			activeChord := ""
			for _, cs := range chordSegs {
				if tSec >= cs.Time && tSec <= cs.Time+cs.Duration {
					if mapped, ok := jamsChordMap[cs.Value]; ok {
						activeChord = mapped
					}
					break
				}
			}
			if activeChord != "" {
				fingering := openChordFingerings[activeChord]
				soundingActive := 0
				var totalChordBandE float64
				for s := 0; s < 6; s++ {
					if fingering[s] >= 0 {
						totalChordBandE += bandE[s]
						if frets[s] >= 0 && hexNorm[s] > 0.01 {
							soundingActive++
						}
					}
				}
				if soundingActive >= 3 && totalChordBandE >= curMinActiveStringEnergy {
					dist := chordRelDist[activeChord]
					for s := 0; s < 6; s++ {
						if fingering[s] < 0 {
							continue
						}
						rel := bandE[s] / totalChordBandE
						if frets[s] >= 0 && hexNorm[s] > 0.01 {
							dist[s] = append(dist[s], rel)
						} else if frets[s] < 0 && hexNorm[s] < 0.005 {
							omittedStringSamples = append(omittedStringSamples, chordRelSample{
								chord: activeChord,
								str:   s,
								rel:   rel,
							})
						}
					}
					chordRelDist[activeChord] = dist

					// Check if B string (index 4) is a sounding string of this chord and quietest in hex
					if fingering[4] >= 0 && frets[4] >= 0 && hexNorm[4] > 0.01 {
						bQuietest := true
						for _, s := range activeStrings {
							if s != 4 && hexNorm[s] < hexNorm[4] {
								bQuietest = false
								break
							}
						}
						if bQuietest {
							bQuietChordSamples = append(bQuietChordSamples, chordRelSample{
								chord: activeChord,
								str:   4,
								rel:   bandE[4] / totalChordBandE,
							})
						}
					}
				}
			}
		}

		// 6. Harmonic decay over 150-300 ms after note onset
		for s := 0; s < 6; s++ {
			for _, n := range notesByString[s] {
				fret := int(math.Round(n.Value)) - openStringMIDI[s]
				if fret < 0 {
					fret = 0
				}
				tuningCents := (n.Value - math.Round(n.Value)) * 100.0
				hEarly, hexEarly, cntEarly := windowHarmonicAndHex(mono48, hex48[s], lag, s, fret, tuningCents, n.Time+0.02, n.Time+0.15)
				hLate, hexLate, cntLate := windowHarmonicAndHex(mono48, hex48[s], lag, s, fret, tuningCents, n.Time+0.15, n.Time+0.30)
				if cntEarly == 0 || cntLate == 0 || hexEarly < 1e-6 || hEarly < 1e-6 {
					continue
				}
				monoRatio := hLate / hEarly
				hexRatio := hexLate / hexEarly
				if n.Duration >= 0.40 && hexRatio >= 0.25 {
					ringingDecay = append(ringingDecay, monoRatio)
				} else if n.Duration <= 0.18 || hexRatio < 0.10 {
					deadDecay = append(deadDecay, monoRatio)
				}
			}
		}

		excerptsProcessed++
		if excerptsProcessed%30 == 0 {
			fmt.Printf("Processed %d/180 comping excerpts...\n", excerptsProcessed)
		}
	}

	baseline := buildBaselineTable(excerptsProcessed, chordRelDist)
	baselineBytes, err := json.MarshalIndent(baseline, "", "  ")
	if err != nil {
		log.Fatalf("marshal baseline: %v", err)
	}
	baselinePath := filepath.Join("lessons", "chord_string_baseline.json")
	if err := os.WriteFile(baselinePath, append(baselineBytes, '\n'), 0644); err != nil {
		log.Fatalf("write %s: %v", baselinePath, err)
	}
	fmt.Printf("Wrote %s\n", baselinePath)

	report := buildMarkdownReport(
		excerptsProcessed,
		allLagSamples,
		corrMono, corrHex,
		singleTotal, singleRank1,
		singleEnergies, singleBuzzRatios, singleBroadband,
		bStringQuietestCount, bStringFalseMutedCount,
		bStringMultiEnergies, bStringMultiRelRatios,
		baseline, bQuietChordSamples, omittedStringSamples,
		ringingDecay, deadDecay,
	)

	if err := os.MkdirAll("docs", 0755); err != nil {
		log.Fatalf("mkdir docs: %v", err)
	}
	outPath := filepath.Join("docs", "guitarset-validation.md")
	if err := os.WriteFile(outPath, []byte(report), 0644); err != nil {
		log.Fatalf("write report: %v", err)
	}
	fmt.Printf("Wrote %s (%d excerpts processed)\n", outPath, excerptsProcessed)
}

func buildBaselineTable(excerpts int, chordRelDist map[string][6][]float64) baselineTable {
	tbl := baselineTable{
		Source:   "GuitarSet Zenodo 3371780 (180 comping excerpts)",
		Excerpts: excerpts,
		Chords:   make(map[string]chordBaseline, len(chordOrder)),
	}
	for _, chord := range chordOrder {
		fingering := openChordFingerings[chord]
		cb := chordBaseline{Chord: chord}
		dist := chordRelDist[chord]
		for s := 0; s < 6; s++ {
			sb := stringBaseline{
				String:   s,
				Sounding: fingering[s] >= 0,
			}
			if sb.Sounding && len(dist[s]) > 0 {
				vals := append([]float64(nil), dist[s]...)
				sort.Float64s(vals)
				sb.N = len(vals)
				sb.P5 = percentile(vals, 0.05)
				sb.P10 = percentile(vals, 0.10)
				sb.P25 = percentile(vals, 0.25)
				sb.P50 = percentile(vals, 0.50)
				sb.P75 = percentile(vals, 0.75)
				sb.P90 = percentile(vals, 0.90)
				sb.P95 = percentile(vals, 0.95)
			}
			cb.Strings[s] = sb
		}
		tbl.Chords[chord] = cb
	}
	return tbl
}

func buildMarkdownReport(
	excerpts int,
	lags []int,
	corrMono, corrHex [6][]float64,
	singleTotal, singleRank1 [6]int,
	singleE, singleBuzz, singleBB [6][]float64,
	bQuietCount, bFalseMuted int,
	bMultiE, bMultiRel []float64,
	baseline baselineTable,
	bQuietChordSamples []chordRelSample,
	omittedSamples []chordRelSample,
	ringingDecay, deadDecay []float64,
) string {
	var sb strings.Builder
	sb.WriteString("# GuitarSet Band Math Validation\n\n")
	sb.WriteString(fmt.Sprintf("Measured across **%d comping excerpts** from Zenodo record `3371780` (`audio_mono-mic.zip`, `audio_hex-pickup_debleeded.zip`, `annotation.zip`), resampled from 44.1 kHz to 48 kHz and processed with the exact `FFT_SIZE = 2048` Hann-windowed spectrum and `computePerStringMetrics` math from `frontend/public/worklet/guitar-dsp-processor.js`.\n\n", excerpts))

	lagSorted := append([]int(nil), lags...)
	sort.Ints(lagSorted)
	if len(lagSorted) > 0 {
		medLag := lagSorted[len(lagSorted)/2]
		sb.WriteString(fmt.Sprintf("- **Transducer alignment:** Cross-correlation lag median = `%d` samples (`%.2f ms` at 48 kHz).\n\n", medLag, float64(medLag)*1000.0/float64(dstSampleRate)))
	}

	// 1. Per-string correlation
	sb.WriteString("## 1. Per-String Correlation (Aligned Mono Band Energy vs. Hex Channel)\n\n")
	sb.WriteString("| String | Samples | Pearson r |\n|---|---|---|\n")
	for s := 0; s < 6; s++ {
		r := pearson(corrMono[s], corrHex[s])
		sb.WriteString(fmt.Sprintf("| %s | %d | %.4f |\n", stringNames[s], len(corrMono[s]), r))
	}
	sb.WriteString("\n")

	// 2. Single-string rank-1 accuracy
	sb.WriteString("## 2. Single-String Rank-1 Accuracy\n\n")
	sb.WriteString("On annotation frames where exactly one string sounded:\n\n")
	sb.WriteString("| String | Frames | Ranked #1 | Accuracy |\n|---|---|---|---|\n")
	totF, totR1 := 0, 0
	for s := 0; s < 6; s++ {
		totF += singleTotal[s]
		totR1 += singleRank1[s]
		acc := 0.0
		if singleTotal[s] > 0 {
			acc = float64(singleRank1[s]) / float64(singleTotal[s]) * 100.0
		}
		sb.WriteString(fmt.Sprintf("| %s | %d | %d | %.2f%% |\n", stringNames[s], singleTotal[s], singleRank1[s], acc))
	}
	totAcc := 0.0
	if totF > 0 {
		totAcc = float64(totR1) / float64(totF) * 100.0
	}
	sb.WriteString(fmt.Sprintf("| **Overall** | **%d** | **%d** | **%.2f%%** |\n\n", totF, totR1, totAcc))

	// 3. Distribution of clean single-string energies per string
	sb.WriteString("## 3. Clean Single-String Fundamental Band Energy Percentiles\n\n")
	sb.WriteString("| String | N | p5 | p10 | p25 | p50 (median) | p75 | p90 | p95 |\n|---|---|---|---|---|---|---|---|---|\n")
	var allSingleP5 []float64
	var allSingleBuzzP5 []float64
	var allSingleBBP95 []float64
	for s := 0; s < 6; s++ {
		vals := append([]float64(nil), singleE[s]...)
		sort.Float64s(vals)
		p5 := percentile(vals, 0.05)
		allSingleP5 = append(allSingleP5, p5)
		sb.WriteString(fmt.Sprintf("| %s | %d | %.4f | %.4f | %.4f | %.4f | %.4f | %.4f | %.4f |\n",
			stringNames[s], len(vals),
			p5, percentile(vals, 0.10), percentile(vals, 0.25),
			percentile(vals, 0.50), percentile(vals, 0.75),
			percentile(vals, 0.90), percentile(vals, 0.95)))

		bz := append([]float64(nil), singleBuzz[s]...)
		sort.Float64s(bz)
		if len(bz) > 0 {
			allSingleBuzzP5 = append(allSingleBuzzP5, percentile(bz, 0.05))
		}
		bb := append([]float64(nil), singleBB[s]...)
		sort.Float64s(bb)
		if len(bb) > 0 {
			allSingleBBP95 = append(allSingleBBP95, percentile(bb, 0.95))
		}
	}
	sb.WriteString("\n")

	// 4. B-string test
	sb.WriteString("## 4. The B-String Test (Multi-String Strums Where B Is Quietest Real String)\n\n")
	bFalseRate := 0.0
	if bQuietCount > 0 {
		bFalseRate = float64(bFalseMuted) / float64(bQuietCount) * 100.0
	}
	sort.Float64s(bMultiE)
	sort.Float64s(bMultiRel)
	sb.WriteString(fmt.Sprintf("- **Multi-string strum frames with B quietest active string:** %d\n", bQuietCount))
	sb.WriteString(fmt.Sprintf("- **Wrongly flagged muted by current thresholds:** %d (**%.2f%%** false-positive rate)\n", bFalseMuted, bFalseRate))
	if len(bMultiE) > 0 {
		sb.WriteString(fmt.Sprintf("- **B-string absolute band energy (p5 / p50):** `%.4f` / `%.4f`\n", percentile(bMultiE, 0.05), percentile(bMultiE, 0.50)))
	}
	if len(bMultiRel) > 0 {
		sb.WriteString(fmt.Sprintf("- **B-string relative energy vs. loudest string (p5 / p50):** `%.4f` / `%.4f`\n", percentile(bMultiRel, 0.05), percentile(bMultiRel, 0.50)))
	}
	sb.WriteString("\n")

	// 5. Side-by-side threshold table
	sort.Float64s(allSingleP5)
	minP5 := 0.0
	if len(allSingleP5) > 0 {
		minP5 = allSingleP5[0]
	}
	medP5 := percentile(allSingleP5, 0.50)

	propMutedAbs := minP5
	if len(bMultiE) > 0 && percentile(bMultiE, 0.05) < propMutedAbs {
		propMutedAbs = percentile(bMultiE, 0.05)
	}
	propMutedRel := curMutedRelativeRatio
	if len(bMultiRel) > 0 {
		propMutedRel = percentile(bMultiRel, 0.05)
	}
	sort.Float64s(allSingleBuzzP5)
	propBuzzRatio := curBuzzHarmonicRatio
	if len(allSingleBuzzP5) > 0 {
		propBuzzRatio = allSingleBuzzP5[0]
	}
	sort.Float64s(allSingleBBP95)
	propBB := curBuzzBroadbandThreshold
	if len(allSingleBBP95) > 0 {
		propBB = percentile(allSingleBBP95, 0.50)
	}

	sb.WriteString("## 5. Current vs. Proposed Threshold Table (Not Applied Yet)\n\n")
	sb.WriteString("| Threshold Constant | Current (Hand-Picked) | Proposed (GuitarSet Derived) | Basis |\n")
	sb.WriteString("|---|---|---|---|\n")
	sb.WriteString(fmt.Sprintf("| `MinActiveStringEnergy` | `%.4f` | `%.4f` | Median 5th percentile of clean single-string energy |\n", curMinActiveStringEnergy, medP5))
	sb.WriteString(fmt.Sprintf("| `MutedAbsEnergyThreshold` | `%.4f` | `%.4f` | Min(5th pct single-string energy, 5th pct quietest-B strum energy) |\n", curMutedAbsThreshold, propMutedAbs))
	sb.WriteString(fmt.Sprintf("| `MutedRelativeEnergyRatio` | `%.4f` | `%.4f` | 5th percentile of `B_energy / max_active_energy` on clean quiet-B strums |\n", curMutedRelativeRatio, propMutedRel))
	sb.WriteString(fmt.Sprintf("| `BuzzHarmonicRatioThreshold` | `%.4f` | `%.4f` | Minimum 5th percentile harmonic-to-broadband ratio across clean single strings |\n", curBuzzHarmonicRatio, propBuzzRatio))
	sb.WriteString(fmt.Sprintf("| `BuzzBroadbandThreshold` | `%.4f` | `%.4f` | Median 95th percentile broadband energy across clean single strings |\n\n", curBuzzBroadbandThreshold, propBB))

	// 6. Learned Baseline Evaluation (B-string FPR & Muted TPR)
	sb.WriteString("## 6. Learned Per-Chord String Baseline Evaluation (PROMPT 8)\n\n")
	bBaselineFalse := 0
	for _, sample := range bQuietChordSamples {
		p5 := baseline.Chords[sample.chord].Strings[sample.str].P5
		if sample.rel < p5 {
			bBaselineFalse++
		}
	}
	bBaselineFPR := 0.0
	if len(bQuietChordSamples) > 0 {
		bBaselineFPR = float64(bBaselineFalse) / float64(len(bQuietChordSamples)) * 100.0
	}

	omittedCaught := 0
	for _, sample := range omittedSamples {
		p5 := baseline.Chords[sample.chord].Strings[sample.str].P5
		if sample.rel < p5 {
			omittedCaught++
		}
	}
	omittedTPR := 0.0
	if len(omittedSamples) > 0 {
		omittedTPR = float64(omittedCaught) / float64(len(omittedSamples)) * 100.0
	}

	sb.WriteString(fmt.Sprintf("- **B-string quietest frames within the 8 open chords:** %d\n", len(bQuietChordSamples)))
	sb.WriteString(fmt.Sprintf("- **B-string wrongly flagged muted by learned p5 baseline:** %d (**%.2f%%** false-positive rate, vs. **%.2f%%** with old rule)\n", bBaselineFalse, bBaselineFPR, bFalseRate))
	sb.WriteString(fmt.Sprintf("- **Genuinely omitted/muted sounding strings in the 8 chords:** %d frames\n", len(omittedSamples)))
	sb.WriteString(fmt.Sprintf("- **Genuinely omitted/muted strings caught below p5 baseline:** %d (**%.2f%%** true-positive rate)\n\n", omittedCaught, omittedTPR))

	sb.WriteString("### Per-Chord Sounding String p5 / p50 Relative Energy Baseline\n\n")
	sb.WriteString("| Chord | low E (p5/p50) | A (p5/p50) | D (p5/p50) | G (p5/p50) | B (p5/p50) | high e (p5/p50) |\n")
	sb.WriteString("|---|---|---|---|---|---|---|\n")
	for _, chord := range chordOrder {
		cb := baseline.Chords[chord]
		var cols [6]string
		for s := 0; s < 6; s++ {
			st := cb.Strings[s]
			if !st.Sounding {
				cols[s] = "—"
			} else {
				cols[s] = fmt.Sprintf("%.4f / %.4f (n=%d)", st.P5, st.P50, st.N)
			}
		}
		sb.WriteString(fmt.Sprintf("| `%s` | %s | %s | %s | %s | %s | %s |\n",
			chord, cols[0], cols[1], cols[2], cols[3], cols[4], cols[5]))
	}
	sb.WriteString("\n")

	// 7. Harmonic decay feature (150-300 ms after onset)
	sb.WriteString("## 7. Per-String Harmonic Decay Feature (150–300 ms vs. 20–150 ms After Onset)\n\n")
	sort.Float64s(ringingDecay)
	sort.Float64s(deadDecay)
	auc := computeAUROC(ringingDecay, deadDecay)
	sb.WriteString(fmt.Sprintf("- **Ringing notes** (`dur >= 400ms` & `hex_decay >= 0.25`, N=%d): mono decay ratio p10=`%.4f`, p25=`%.4f`, p50=`%.4f`, p75=`%.4f`, p90=`%.4f`\n",
		len(ringingDecay), percentile(ringingDecay, 0.10), percentile(ringingDecay, 0.25), percentile(ringingDecay, 0.50), percentile(ringingDecay, 0.75), percentile(ringingDecay, 0.90)))
	sb.WriteString(fmt.Sprintf("- **Fast-decaying / dead notes** (`dur <= 180ms` or `hex_decay < 0.10`, N=%d): mono decay ratio p10=`%.4f`, p25=`%.4f`, p50=`%.4f`, p75=`%.4f`, p90=`%.4f`\n",
		len(deadDecay), percentile(deadDecay, 0.10), percentile(deadDecay, 0.25), percentile(deadDecay, 0.50), percentile(deadDecay, 0.75), percentile(deadDecay, 0.90)))
	sb.WriteString(fmt.Sprintf("- **ROC AUC (ringing vs. dead/short on mono mic):** `%.4f`\n", auc))

	return sb.String()
}

func indexZip(files []*zip.File) map[string]*zip.File {
	m := make(map[string]*zip.File, len(files))
	for _, f := range files {
		m[filepath.Base(f.Name)] = f
	}
	return m
}

func parseJAMS(f *zip.File) ([6][]noteEvent, []chordSegment, error) {
	var out [6][]noteEvent
	var chords []chordSegment
	rc, err := f.Open()
	if err != nil {
		return out, nil, err
	}
	defer rc.Close()
	var jf jamsFile
	if err := json.NewDecoder(rc).Decode(&jf); err != nil {
		return out, nil, err
	}
	for _, a := range jf.Annotations {
		switch a.Namespace {
		case "note_midi":
			var idx int
			if _, err := fmt.Sscanf(a.Metadata.DataSource, "%d", &idx); err != nil || idx < 0 || idx >= 6 {
				continue
			}
			var notes []noteEvent
			if err := json.Unmarshal(a.Data, &notes); err == nil {
				out[idx] = notes
			}
		case "chord":
			var segs []chordSegment
			if err := json.Unmarshal(a.Data, &segs); err == nil {
				chords = append(chords, segs...)
			}
		}
	}
	return out, chords, nil
}

func readWAVZip(f *zip.File) ([]int16, int, int, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, 0, 0, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	if err != nil {
		return nil, 0, 0, err
	}
	if len(raw) < 44 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, 0, 0, fmt.Errorf("invalid WAV header")
	}
	pos := 12
	var channels, sampleRate int
	var pcmData []byte
	for pos+8 <= len(raw) {
		chunkID := string(raw[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if pos+chunkSize > len(raw) {
			break
		}
		if chunkID == "fmt " && chunkSize >= 16 {
			channels = int(binary.LittleEndian.Uint16(raw[pos+2 : pos+4]))
			sampleRate = int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		} else if chunkID == "data" {
			pcmData = raw[pos : pos+chunkSize]
			break
		}
		pos += chunkSize
		if chunkSize%2 == 1 {
			pos++
		}
	}
	if len(pcmData) == 0 || channels == 0 || sampleRate == 0 {
		return nil, 0, 0, fmt.Errorf("missing fmt/data chunk")
	}
	samples := make([]int16, len(pcmData)/2)
	_ = binary.Read(bytes.NewReader(pcmData), binary.LittleEndian, samples)
	return samples, sampleRate, channels, nil
}

func resampleMono(in []int16, srcSR, dstSR int) []float64 {
	outLen := int(int64(len(in)) * int64(dstSR) / int64(srcSR))
	out := make([]float64, outLen)
	ratio := float64(srcSR) / float64(dstSR)
	for i := 0; i < outLen; i++ {
		pos := float64(i) * ratio
		idx := int(pos)
		frac := pos - float64(idx)
		s0 := float64(in[idx]) / 32768.0
		s1 := s0
		if idx+1 < len(in) {
			s1 = float64(in[idx+1]) / 32768.0
		}
		out[i] = s0 + frac*(s1-s0)
	}
	return out
}

func resampleHex(in []int16, srcSR, dstSR int) [6][]float64 {
	frames := len(in) / 6
	outLen := int(int64(frames) * int64(dstSR) / int64(srcSR))
	var out [6][]float64
	for s := 0; s < 6; s++ {
		out[s] = make([]float64, outLen)
	}
	ratio := float64(srcSR) / float64(dstSR)
	for i := 0; i < outLen; i++ {
		pos := float64(i) * ratio
		idx := int(pos)
		frac := pos - float64(idx)
		for s := 0; s < 6; s++ {
			v0 := float64(in[idx*6+s]) / 32768.0
			v1 := v0
			if idx+1 < frames {
				v1 = float64(in[(idx+1)*6+s]) / 32768.0
			}
			out[s][i] = v0 + frac*(v1-v0)
		}
	}
	return out
}

func estimateCrossCorrLag(mono []float64, hex [6][]float64, maxLag int) int {
	n := 240000 // first 5 seconds
	if len(mono) < n {
		n = len(mono)
	}
	for s := 0; s < 6; s++ {
		if len(hex[s]) < n {
			n = len(hex[s])
		}
	}
	hexSum := make([]float64, n)
	for i := 0; i < n; i++ {
		hexSum[i] = hex[0][i] + hex[1][i] + hex[2][i] + hex[3][i] + hex[4][i] + hex[5][i]
	}

	bestLag := 0
	bestCorr := -1.0
	for lag := -maxLag; lag <= maxLag; lag += 4 {
		var dot float64
		start := maxLag
		end := n - maxLag
		for i := start; i < end; i += 4 {
			dot += math.Abs(mono[i+lag]) * math.Abs(hexSum[i])
		}
		if dot > bestCorr {
			bestCorr = dot
			bestLag = lag
		}
	}
	return bestLag
}

func computeRMS(samples []float64) float64 {
	var sum float64
	for _, s := range samples {
		sum += s * s
	}
	return math.Sqrt(sum / float64(len(samples)))
}

func toDBFS(rms float64) float64 {
	if rms < 1e-10 {
		return -120
	}
	return 20 * math.Log10(rms)
}

func fft(re, im []float64) {
	N := len(re)
	for i, j := 1, 0; i < N; i++ {
		bit := N >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for length := 2; length <= N; length <<= 1 {
		ang := -2 * math.Pi / float64(length)
		wRe, wIm := math.Cos(ang), math.Sin(ang)
		for i := 0; i < N; i += length {
			curRe, curIm := 1.0, 0.0
			half := length >> 1
			for j := 0; j < half; j++ {
				uRe, uIm := re[i+j], im[i+j]
				vRe := re[i+j+half]*curRe - im[i+j+half]*curIm
				vIm := re[i+j+half]*curIm + im[i+j+half]*curRe
				re[i+j] = uRe + vRe
				im[i+j] = uIm + vIm
				re[i+j+half] = uRe - vRe
				im[i+j+half] = uIm - vIm
				curRe, curIm = curRe*wRe-curIm*wIm, curRe*wIm+curIm*wRe
			}
		}
	}
}

func magnitudeSpectrum(samples []float64) []float64 {
	re := make([]float64, fftSize)
	im := make([]float64, fftSize)
	for i := 0; i < fftSize; i++ {
		w := 0.5 * (1.0 - math.Cos((2.0*math.Pi*float64(i))/float64(fftSize-1)))
		re[i] = samples[i] * w
	}
	fft(re, im)
	mag := make([]float64, fftSize>>1)
	for i := 0; i < len(mag); i++ {
		mag[i] = math.Hypot(re[i], im[i])
	}
	return mag
}

// Exact mirror of computePerStringMetrics in frontend/public/worklet/guitar-dsp-processor.js
func computePerStringMetrics(mag []float64, targetFrets [6]int, tuningOffsetCents float64) (bandE, buzzR, bbE [6]float64) {
	binHz := float64(dstSampleRate) / float64(fftSize)
	minTotalBin := int(math.Ceil(70.0 / binHz))
	maxTotalBin := int(math.Floor(4000.0 / binHz))
	if maxTotalBin >= len(mag) {
		maxTotalBin = len(mag) - 1
	}

	var totalEnergy float64
	for i := minTotalBin; i <= maxTotalBin; i++ {
		totalEnergy += mag[i] * mag[i]
	}
	denomTotal := totalEnergy + 1e-12
	tuningFactor := math.Pow(2, tuningOffsetCents/1200.0)

	for s := 0; s < 6; s++ {
		fret := targetFrets[s]
		if fret < 0 {
			continue
		}
		f0 := openStringFreqs[s] * math.Pow(2, float64(fret)/12.0) * tuningFactor

		centerBin := int(math.Round(f0 / binHz))
		halfSpan := int(math.Round((f0 * 0.06) / binHz))
		if halfSpan < 1 {
			halfSpan = 1
		}
		loF0 := centerBin - halfSpan
		if loF0 < 1 {
			loF0 = 1
		}
		hiF0 := centerBin + halfSpan
		if hiF0 >= len(mag) {
			hiF0 = len(mag) - 1
		}
		var fundEnergy float64
		for i := loF0; i <= hiF0; i++ {
			fundEnergy += mag[i] * mag[i]
		}

		bbLo := int(math.Floor((f0 * 0.85) / binHz))
		if bbLo < 1 {
			bbLo = 1
		}
		bbHi := int(math.Ceil((f0 * 4.5) / binHz))
		if bbHi > maxTotalBin {
			bbHi = maxTotalBin
		}
		var broadbandEnergy float64
		for i := bbLo; i <= bbHi; i++ {
			broadbandEnergy += mag[i] * mag[i]
		}

		var harmonicEnergy float64
		for h := 1; h <= 4; h++ {
			fh := f0 * float64(h)
			if fh > 4000 {
				break
			}
			hCenter := int(math.Round(fh / binHz))
			hSpan := int(math.Round((fh * 0.05) / binHz))
			if hSpan < 1 {
				hSpan = 1
			}
			hLo := hCenter - hSpan
			if hLo < bbLo {
				hLo = bbLo
			}
			hHi := hCenter + hSpan
			if hHi > bbHi {
				hHi = bbHi
			}
			for i := hLo; i <= hHi; i++ {
				harmonicEnergy += mag[i] * mag[i]
			}
		}
		if harmonicEnergy > broadbandEnergy {
			harmonicEnergy = broadbandEnergy
		}

		bandE[s] = fundEnergy / denomTotal
		buzzR[s] = harmonicEnergy / (broadbandEnergy + 1e-12)
		bbE[s] = broadbandEnergy / denomTotal
	}
	return bandE, buzzR, bbE
}

func pearson(x, y []float64) float64 {
	n := len(x)
	if n == 0 || len(y) != n {
		return 0
	}
	var sx, sy float64
	for i := 0; i < n; i++ {
		sx += x[i]
		sy += y[i]
	}
	mx := sx / float64(n)
	my := sy / float64(n)
	var num, dx2, dy2 float64
	for i := 0; i < n; i++ {
		dx := x[i] - mx
		dy := y[i] - my
		num += dx * dy
		dx2 += dx * dx
		dy2 += dy * dy
	}
	den := math.Sqrt(dx2 * dy2)
	if den < 1e-12 {
		return 0
	}
	return num / den
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := p * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

func windowHarmonicAndHex(mono []float64, hex []float64, lag, strIdx, fret int, tuningCents, startSec, endSec float64) (monoHarm, hexMeanSq float64, count int) {
	binHz := float64(dstSampleRate) / float64(fftSize)
	f0 := openStringFreqs[strIdx] * math.Pow(2, float64(fret)/12.0) * math.Pow(2, tuningCents/1200.0)

	startCenter := int(math.Round(startSec * float64(dstSampleRate)))
	endCenter := int(math.Round(endSec * float64(dstSampleRate)))
	for c := startCenter; c <= endCenter; c += hopSize {
		mStart := c - fftSize/2 + lag
		hStart := c - fftSize/2
		if mStart < 0 || mStart+fftSize > len(mono) || hStart < 0 || hStart+fftSize > len(hex) {
			continue
		}
		mag := magnitudeSpectrum(mono[mStart : mStart+fftSize])
		var hEnergy float64
		for h := 1; h <= 4; h++ {
			fh := f0 * float64(h)
			if fh > 4000 {
				break
			}
			hCenter := int(math.Round(fh / binHz))
			hSpan := int(math.Round((fh * 0.05) / binHz))
			if hSpan < 1 {
				hSpan = 1
			}
			for i := hCenter - hSpan; i <= hCenter+hSpan; i++ {
				if i >= 1 && i < len(mag) {
					hEnergy += mag[i] * mag[i]
				}
			}
		}
		var hSumSq float64
		for _, v := range hex[hStart : hStart+fftSize] {
			hSumSq += v * v
		}
		monoHarm += hEnergy
		hexMeanSq += hSumSq / float64(fftSize)
		count++
	}
	if count > 0 {
		monoHarm /= float64(count)
		hexMeanSq /= float64(count)
	}
	return monoHarm, hexMeanSq, count
}

func computeAUROC(posSorted, neg []float64) float64 {
	if len(posSorted) == 0 || len(neg) == 0 {
		return 0.5
	}
	nPos := len(posSorted)
	var wins float64
	for _, n := range neg {
		// first index where posSorted[idx] > n
		gtIdx := sort.Search(nPos, func(i int) bool { return posSorted[i] > n })
		// first index where posSorted[idx] >= n
		geIdx := sort.Search(nPos, func(i int) bool { return posSorted[i] >= n })
		wins += float64(nPos-gtIdx) + 0.5*float64(gtIdx-geIdx)
	}
	return wins / (float64(nPos) * float64(len(neg)))
}
