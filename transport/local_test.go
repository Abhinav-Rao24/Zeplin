package transport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Abhinav-Rao24/Zeplin/config"
	"github.com/Abhinav-Rao24/Zeplin/dsp"
	"github.com/Abhinav-Rao24/Zeplin/lessons"
)

func newTestServer(t *testing.T) (*httptest.Server, *lessons.Orchestrator) {
	t.Helper()
	orch := lessons.NewOrchestrator(nil, nil, nil)
	t.Cleanup(orch.Close)
	api := NewLocalAPI(orch, nil, config.FeatureAvailability{})
	mux := http.NewServeMux()
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, orch
}

func postJSON(t *testing.T, url string, body any) (*http.Response, []byte) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("post %s: %v", url, err)
	}
	out, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, out
}

func TestLocalAPIChordsAndCurriculum(t *testing.T) {
	srv, _ := newTestServer(t)

	resp, body := postJSON(t, srv.URL+"/api/chords", nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET-only route answered %d to POST", resp.StatusCode)
	}

	chordsResp, err := http.Get(srv.URL + "/api/chords")
	if err != nil {
		t.Fatalf("get chords: %v", err)
	}
	defer chordsResp.Body.Close()
	var chords struct {
		Count  int         `json:"count"`
		Chords []chordView `json:"chords"`
	}
	if err := json.NewDecoder(chordsResp.Body).Decode(&chords); err != nil {
		t.Fatalf("decode chords: %v", err)
	}
	if chords.Count != 8 {
		t.Fatalf("expected the 8 open chords, got %d", chords.Count)
	}
	for _, c := range chords.Chords {
		if len(c.Frets) != 6 {
			t.Errorf("%s has %d fret entries", c.ID, len(c.Frets))
		}
		if len(c.Notes) == 0 {
			t.Errorf("%s has no sounding notes", c.ID)
		}
		if len(c.Fingers) != 6 {
			t.Errorf("%s has %d finger entries", c.ID, len(c.Fingers))
		}
	}

	curResp, err := http.Get(srv.URL + "/api/curriculum")
	if err != nil {
		t.Fatalf("get curriculum: %v", err)
	}
	defer curResp.Body.Close()
	var cur struct {
		Count int `json:"count"`
	}
	_ = json.NewDecoder(curResp.Body).Decode(&cur)
	if cur.Count != len(lessons.V1Curriculum) {
		t.Errorf("expected %d steps, got %d", len(lessons.V1Curriculum), cur.Count)
	}
	_ = body
}

func TestLocalAPISessionLifecycle(t *testing.T) {
	srv, _ := newTestServer(t)

	resp, body := postJSON(t, srv.URL+"/api/session", map[string]string{"student": "student-1"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session start: %d %s", resp.StatusCode, body)
	}
	var started struct {
		SessionID string            `json:"session_id"`
		State     dsp.UIStateUpdate `json:"state"`
	}
	if err := json.Unmarshal(body, &started); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	if started.State.Step == nil || started.State.Step.Total != len(lessons.V1Curriculum) {
		t.Fatalf("session start must describe the curriculum, got %+v", started.State.Step)
	}
	if started.State.TargetChord != "E_Minor" {
		t.Errorf("first step target should be E_Minor, got %q", started.State.TargetChord)
	}

	// A strum that lands on the wrong chord should come back with a coaching line.
	resp, body = postJSON(t, srv.URL+"/api/session/student-1/strum", dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		EventID:       "evt_test_1",
		Event:         "chord_detected",
		DetectedChord: "G_Major",
		Confidence:    0.93,
		BassNote:      "G2",
		OnsetMs:       1200,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("strum: %d %s", resp.StatusCode, body)
	}
	var afterStrum dsp.UIStateUpdate
	if err := json.Unmarshal(body, &afterStrum); err != nil {
		t.Fatalf("decode strum: %v", err)
	}
	if afterStrum.Coach == nil || afterStrum.Coach.Text == "" {
		t.Fatalf("a clear wrong chord should produce a coaching line, got %+v", afterStrum.Coach)
	}
	if !strings.Contains(strings.ToLower(afterStrum.Coach.Text), "e minor") {
		t.Errorf("the cue should name the chord to aim for, got %q", afterStrum.Coach.Text)
	}
	if afterStrum.Stats == nil || afterStrum.Stats.Strums != 1 {
		t.Errorf("stats should count the strum, got %+v", afterStrum.Stats)
	}
	if afterStrum.Latency == nil || afterStrum.Latency.Samples != 1 {
		t.Errorf("latency should record the decision, got %+v", afterStrum.Latency)
	}

	// Switching target is reflected in the snapshot.
	resp, body = postJSON(t, srv.URL+"/api/session/student-1/target", map[string]string{"chord": "C_Major"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("target: %d %s", resp.StatusCode, body)
	}
	var switched dsp.UIStateUpdate
	_ = json.Unmarshal(body, &switched)
	if switched.TargetChord != "C_Major" {
		t.Errorf("target should be C_Major, got %q", switched.TargetChord)
	}
	if len(switched.TargetFrets) != 6 || switched.TargetFrets[0] != -1 {
		t.Errorf("C major should carry its shape with a muted low E, got %v", switched.TargetFrets)
	}

	// Unknown chord is a client error, not a silent no-op.
	resp, _ = postJSON(t, srv.URL+"/api/session/student-1/target", map[string]string{"chord": "H_Thirteenth"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown chord should be rejected, got %d", resp.StatusCode)
	}

	// Advancing moves to the next curriculum step.
	resp, body = postJSON(t, srv.URL+"/api/session/student-1/next", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("next: %d %s", resp.StatusCode, body)
	}
	var advanced dsp.UIStateUpdate
	_ = json.Unmarshal(body, &advanced)
	if advanced.Step == nil || advanced.Step.Index != 1 {
		t.Errorf("expected step index 1 after advancing, got %+v", advanced.Step)
	}
}

func TestLocalAPIRejectsBadPayloads(t *testing.T) {
	srv, _ := newTestServer(t)

	resp, err := http.Post(srv.URL+"/api/session/s1/strum", "application/json", strings.NewReader("{not json"))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed strum should be 400, got %d", resp.StatusCode)
	}

	resp, err = http.Get(srv.URL + "/api/session/s1/strum")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET on a POST route should be 405, got %d", resp.StatusCode)
	}

	resp, err = http.Get(srv.URL + "/api/session/s1/nonsense")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown action should be 404, got %d", resp.StatusCode)
	}
}

func TestLocalAPIMetricsAndCoachCatalog(t *testing.T) {
	srv, _ := newTestServer(t)

	for i := 0; i < 3; i++ {
		postJSON(t, srv.URL+"/api/session/s2/strum", dsp.ChordEvent{
			Version:       dsp.ChordEventVersion,
			DetectedChord: "D_Major",
			Confidence:    0.88,
			BassNote:      "D3",
			OnsetMs:       int64(1000 + i*500),
		})
	}
	resp, err := http.Get(srv.URL + "/api/metrics")
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	defer resp.Body.Close()
	var metrics struct {
		Latency struct {
			Samples int     `json:"samples"`
			P95     float64 `json:"p95_decision_ms"`
		} `json:"latency"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&metrics); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	if metrics.Latency.Samples != 3 {
		t.Errorf("expected 3 latency samples, got %d", metrics.Latency.Samples)
	}
	if metrics.Latency.P95 < 0 {
		t.Errorf("p95 should be non-negative, got %v", metrics.Latency.P95)
	}

	resp2, err := http.Get(srv.URL + "/api/coach/cues")
	if err != nil {
		t.Fatalf("cues: %v", err)
	}
	defer resp2.Body.Close()
	var cues struct {
		Cues []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"cues"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&cues); err != nil {
		t.Fatalf("decode cues: %v", err)
	}
	if len(cues.Cues) < 20 {
		t.Errorf("expected the full cue catalog, got %d", len(cues.Cues))
	}
}

func TestLocalAPISSEStreamsState(t *testing.T) {
	srv, _ := newTestServer(t)

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(srv.URL + "/api/session/s3/events")
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected an event stream, got %q", ct)
	}
	// The stream primes with the current state immediately.
	buf := make([]byte, 2048)
	n, err := resp.Body.Read(buf)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}
	if !strings.Contains(string(buf[:n]), "lesson_state_update") {
		t.Errorf("first frame should carry the lesson state, got %q", string(buf[:n]))
	}
}

// A loud, confident strum in local mode must reach the browser as a barge_in
// frame, so the on-device voice stops even though no server-side audio exists.
func TestLocalModeBargeInBroadcasts(t *testing.T) {
	srv, orch := newTestServer(t)

	client := srv.Client()
	resp, err := client.Get(srv.URL + "/api/session/student-barge/events")
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	defer resp.Body.Close()

	if r, _ := postJSON(t, srv.URL+"/api/session/student-barge/strum", dsp.ChordEvent{
		Version:       dsp.ChordEventVersion,
		DetectedChord: "E_Minor",
		Confidence:    0.94,
		RmsDBFS:       -18,
		BassNote:      "E2",
		OnsetMs:       900,
	}); r.StatusCode != http.StatusOK {
		t.Fatalf("strum: %d", r.StatusCode)
	}

	// Drain SSE frames until the barge_in frame shows up.
	reader := bufio.NewReader(resp.Body)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read stream: %v", err)
		}
		if strings.Contains(line, `"barge_in"`) {
			if !strings.Contains(line, "dropped_lines") {
				t.Errorf("barge_in frame should report dropped_lines: %s", line)
			}
			return
		}
	}
	t.Fatalf("no barge_in frame arrived")
	_ = orch
}
