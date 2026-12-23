package gateway

import (
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// speedJSON is a model's counted speed on a card.
type speedJSON struct {
	Name   string   `json:"name"`
	Median *float64 `json:"median_tokens_per_second"`
	Calls  int      `json:"median_calls"`
}

// insertCall writes one call of model on box at the clock's time: its status, completion tokens,
// the milliseconds to its first token and its duration. The clock then moves a second on, so the
// calls keep their order.
func (e *gwEnv) insertCall(fc *fakeClock, box, model string, status int, completion, ttft *int, durationMS int) {
	e.t.Helper()
	u := store.Usage{ID: newID(), TS: fc.Now(), Box: box, KeyID: "k1", Model: model, Status: status,
		PromptTokens: intp(10), CompletionTokens: completion, TTFTMS: ttft, DurationMS: durationMS, Test: isTest(box)}
	if err := e.st.InsertUsage(e.t.Context(), u); err != nil {
		e.t.Fatal(err)
	}
	fc.Advance(time.Second)
}

// TestBoxModelSpeedMedian: /api/boxes and /api/boxes/{name} give each model the median decode
// speed of its last 50 served calls on the box that carry a completion count and a first-token
// time, with the number of calls behind it. A call without a usage report, a failed call and an
// unstreamed call count for nothing; below 5 calls the speed is null; a test box counts none.
func TestBoxModelSpeedMedian(t *testing.T) {
	fc := newFakeClock()
	e := newGatewayEnv(t, fc)
	card := testCard("tower")
	card.Hardware = proto.Hardware{Chip: "AMD Ryzen 9 7950X", MemoryGB: 64, GPU: "2× NVIDIA GeForce RTX 3090 (24 GB)", OS: "Linux 6.8", Arch: "amd64"}
	card.Models = []proto.Model{{Name: "qwen-fast"}, {Name: "qwen-busy"}, {Name: "qwen-rare"}, {Name: "qwen-none"}}
	e.enroll("tower", card, "")
	e.enroll("test-e2e", card, "")

	ttft := intp(500)
	// qwen-fast: five counted calls, each 1 s after its first token, at 10, 20, 30, 40 and 50 tok/s.
	for _, n := range []int{30, 10, 50, 20, 40} {
		e.insertCall(fc, "tower", "qwen-fast", 200, intp(n), ttft, 1500)
	}
	e.insertCall(fc, "tower", "qwen-fast", 200, nil, ttft, 1500)             // no usage report
	e.insertCall(fc, "tower", "qwen-fast", 502, intp(900), ttft, 1500)       // failed
	e.insertCall(fc, "tower", "qwen-fast", 200, intp(900), nil, 1500)        // not streamed: no first-token time
	e.insertCall(fc, "tower", "qwen-fast", 200, intp(900), intp(1500), 1500) // no time after the first token
	// qwen-busy: 60 older calls at 1 tok/s, then 49 at 80 tok/s and 1 at 85; only the last 50 count.
	for range 60 {
		e.insertCall(fc, "tower", "qwen-busy", 200, intp(1), ttft, 1500)
	}
	for range 49 {
		e.insertCall(fc, "tower", "qwen-busy", 200, intp(80), ttft, 1500)
	}
	e.insertCall(fc, "tower", "qwen-busy", 200, intp(170), ttft, 2500)
	// qwen-rare: four counted calls, one short of the minimum.
	for range 4 {
		e.insertCall(fc, "tower", "qwen-rare", 200, intp(70), ttft, 1500)
	}
	// The test box serves qwen-fast too, and counts none of it.
	for range 5 {
		e.insertCall(fc, "test-e2e", "qwen-fast", 200, intp(30), ttft, 1500)
	}

	fp := func(v float64) *float64 { return &v }
	want := map[string]speedJSON{
		"qwen-fast": {Median: fp(30), Calls: 5},
		"qwen-busy": {Median: fp(80), Calls: 50},
		"qwen-rare": {Median: nil, Calls: 4},
		"qwen-none": {Median: nil, Calls: 0},
	}
	check := func(where, box string, models []speedJSON, want map[string]speedJSON) {
		t.Helper()
		if len(models) != len(want) {
			t.Fatalf("%s: %s has %d models, want %d: %+v", where, box, len(models), len(want), models)
		}
		for _, m := range models {
			w := want[m.Name]
			if m.Calls != w.Calls || (m.Median == nil) != (w.Median == nil) || (m.Median != nil && *m.Median != *w.Median) {
				t.Errorf("%s: %s %s: median %v over %d calls, want %v over %d", where, box, m.Name, fmtSpeed(m.Median), m.Calls,
					fmtSpeed(w.Median), w.Calls)
			}
		}
	}
	none := map[string]speedJSON{"qwen-fast": {}, "qwen-busy": {}, "qwen-rare": {}, "qwen-none": {}}

	var list []struct {
		Name   string      `json:"name"`
		Models []speedJSON `json:"models"`
	}
	e.do("GET", "/api/boxes?include_test=1", nil).want(t, 200).decode(t, &list)
	if len(list) != 2 {
		t.Fatalf("cards %+v", list)
	}
	for _, c := range list {
		if c.Name == "tower" {
			check("/api/boxes", c.Name, c.Models, want)
		} else {
			check("/api/boxes", c.Name, c.Models, none)
		}
	}
	for box, w := range map[string]map[string]speedJSON{"tower": want, "test-e2e": none} {
		var one struct {
			Models []speedJSON `json:"models"`
		}
		e.do("GET", "/api/boxes/"+box, nil).want(t, 200).decode(t, &one)
		check("/api/boxes/"+box, box, one.Models, w)
	}
}

func fmtSpeed(v *float64) any {
	if v == nil {
		return "null"
	}
	return *v
}
