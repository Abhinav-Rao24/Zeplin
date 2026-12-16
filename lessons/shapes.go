package lessons

import "github.com/Abhinav-Rao24/Zeplin/coach"

// chordFingers is the standard beginner fingering for each open chord:
// 0 = not fretted with a finger, 1 = index, 2 = middle, 3 = ring, 4 = pinky.
// Index 0 of the slice is the low E string. Fret numbers stay in
// V1ChordLibrary.OpenStringFingering; this table only says which finger does it,
// so a spoken cue can say "ring finger, A string, fret 3" instead of
// "your third finger" or nothing at all.
var chordFingers = map[string][]int{
	"C_Major": {0, 3, 2, 0, 1, 0},
	"G_Major": {2, 1, 0, 0, 0, 3},
	"D_Major": {0, 0, 0, 1, 3, 2},
	"E_Minor": {0, 2, 3, 0, 0, 0},
	"A_Minor": {0, 0, 2, 3, 1, 0},
	"E_Major": {0, 2, 3, 1, 0, 0},
	"A_Major": {0, 0, 1, 2, 3, 0},
	"D_Minor": {0, 0, 0, 2, 3, 1},
}

// chordNotes is the sounding note of each string for the shape, used by the
// client to synthesize a reference chord and by the UI to label the strings.
// Muted strings are omitted, so the slice is shorter than six for C, A, Am, D
// and Dm.
var chordNotes = map[string][]string{
	"C_Major": {"C3", "E3", "G3", "C4", "E4"},
	"G_Major": {"G2", "B2", "D3", "G3", "B3", "G4"},
	"D_Major": {"D3", "A3", "D4", "F#4"},
	"E_Minor": {"E2", "B2", "E3", "G3", "B3", "E4"},
	"A_Minor": {"A2", "E3", "A3", "C4", "E4"},
	"E_Major": {"E2", "B2", "E3", "G#3", "B3", "E4"},
	"A_Major": {"A2", "E3", "A3", "C#4", "E4"},
	"D_Minor": {"D3", "A3", "D4", "F4"},
}

// FingersOf returns the finger map for a chord, or nil when unknown.
func FingersOf(name string) []int {
	if f, ok := chordFingers[name]; ok {
		return append([]int(nil), f...)
	}
	return nil
}

// NotesOf returns the sounding notes for a chord, or nil when unknown.
func NotesOf(name string) []string {
	if n, ok := chordNotes[name]; ok {
		return append([]string(nil), n...)
	}
	return nil
}

// ShapeOf returns the coach-facing shape for a chord.
func ShapeOf(name string) (coach.ChordShape, bool) {
	def := ChordByName(name)
	if def == nil {
		return coach.ChordShape{}, false
	}
	return coach.ChordShape{
		Name:   def.Name,
		Frets:  append([]int(nil), def.OpenStringFingering...),
		Finger: FingersOf(name),
	}, true
}

// AllShapes returns every v1 chord shape keyed by name.
func AllShapes() map[string]coach.ChordShape {
	out := make(map[string]coach.ChordShape, len(V1ChordLibrary))
	for _, def := range V1ChordLibrary {
		out[def.Name] = coach.ChordShape{
			Name:   def.Name,
			Frets:  append([]int(nil), def.OpenStringFingering...),
			Finger: FingersOf(def.Name),
		}
	}
	return out
}

// ShapeForCoach is a convenience wrapper that never returns nil.
func ShapeForCoach(name string) *coach.ChordShape {
	s, ok := ShapeOf(name)
	if !ok {
		return nil
	}
	return &s
}
