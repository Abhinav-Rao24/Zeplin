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

type noteEvent struct {
	Time     float64 `json:"time"`
	Duration float64 `json:"duration"`
	Value    float64 `json:"value"`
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

		notesByString, err := parseJAMSNotes(f)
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
		}

		excerptsProcessed++
		if excerptsProcessed%30 == 0 {
			fmt.Printf("Processed %d/180 comping excerpts...\n", excerptsProcessed)
		}
	}

	report := buildMarkdownReport(
		excerptsProcessed,
		allLagSamples,
		corrMono, corrHex,
		singleTotal, singleRank1,
		singleEnergies, singleBuzzRatios, singleBroadband,
		bStringQuietestCount, bStringFalseMutedCount,
		bStringMultiEnergies, bStringMultiRelRatios,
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

func buildMarkdownReport(
	excerpts int,
	lags []int,
	corrMono, corrHex [6][]float64,
	singleTotal, singleRank1 [6]int,
	singleE, singleBuzz, singleBB [6][]float64,
	bQuietCount, bFalseMuted int,
	bMultiE, bMultiRel []float64,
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
	sb.WriteString(fmt.Sprintf("| `BuzzBroadbandThreshold` | `%.4f` | `%.4f` | Median 95th percentile broadband energy across clean single strings |\n", curBuzzBroadbandThreshold, propBB))

	return sb.String()
}

func indexZip(files []*zip.File) map[string]*zip.File {
	m := make(map[string]*zip.File, len(files))
	for _, f := range files {
		m[filepath.Base(f.Name)] = f
	}
	return m
}

func parseJAMSNotes(f *zip.File) ([6][]noteEvent, error) {
	var out [6][]noteEvent
	rc, err := f.Open()
	if err != nil {
		return out, err
	}
	defer rc.Close()
	var jf jamsFile
	if err := json.NewDecoder(rc).Decode(&jf); err != nil {
		return out, err
	}
	for _, a := range jf.Annotations {
		if a.Namespace != "note_midi" {
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(a.Metadata.DataSource, "%d", &idx); err != nil || idx < 0 || idx >= 6 {
			continue
		}
		var notes []noteEvent
		if err := json.Unmarshal(a.Data, &notes); err == nil {
			out[idx] = notes
		}
	}
	return out, nil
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
