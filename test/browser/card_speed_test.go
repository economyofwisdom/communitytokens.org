// A box's card names its GPU and each model's counted speed, in headless Chrome against the
// gateway whose ledger holds the calls. Only with CT_BROWSER=1:
//
//	CT_BROWSER=1 go test -v -count=1 -run CardGPUAndSpeed ./test/browser/
package browser

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

// TestCardGPUAndSpeed: the card's hardware line names the GPU and its memory as the agent
// reported them, each model line gives the median speed the gateway counted with the calls behind
// it, and a model with fewer than 5 counted calls shows a dash.
func TestCardGPUAndSpeed(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	const name = "gpu-tower"
	enrollCardOverHTTP(t, s, name, "", proto.Card{Hostname: "other-" + name,
		Hardware: proto.Hardware{Chip: "AMD Ryzen 9 7950X 16-Core Processor", MemoryGB: 64,
			GPU: "2× NVIDIA GeForce RTX 3090 (24 GB)", OS: "Linux 6.8.0", Arch: "amd64"},
		Engine: proto.EngineInfo{Name: "llama.cpp"},
		Models: []proto.Model{{Name: "qwen3.6:27b", Parameters: "27B", Quantization: "Q4_K_M", ContextLength: 32768, ContextLabel: "served"},
			{Name: "gemma4:12b", Parameters: "12B", Quantization: "Q8_0"}}})
	// Seven streamed calls of qwen3.6:27b, each 2 s after its first token: 60 to 120 completion
	// tokens, so 30 to 60 tok/s and a median of 45. gemma4:12b has 2, short of the 5 a median needs.
	at := time.Now().Add(time.Minute)
	insert := func(model string, completion int) {
		t.Helper()
		prompt, ttft := 20, 400
		at = at.Add(time.Second)
		u := store.Usage{ID: "u" + strconv.FormatInt(at.UnixNano(), 36), TS: at, Box: name, KeyID: "k1", Model: model,
			PromptTokens: &prompt, CompletionTokens: &completion, TTFTMS: &ttft, DurationMS: 2400, Status: 200}
		if err := s.st.InsertUsage(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{60, 70, 80, 90, 100, 110, 120} {
		insert("qwen3.6:27b", n)
	}
	insert("gemma4:12b", 100)
	insert("gemma4:12b", 100)

	d := newTab(t, viewport{name: "card-speed-1512x860", width: 1512, height: 860, scale: 1})
	d.do("open the dashboard", chromedp.Navigate(s.origin+"/dashboard"))
	const card = "#box-" + name
	d.wait("the card's models", `document.querySelectorAll("`+card+` .models li").length === 2`, 3*live)
	d.do("scroll to the card", chromedp.Evaluate[chromedp.Void](`document.querySelector("`+card+`").scrollIntoView({block: "start", behavior: "instant"})`))
	d.snap("card", card)
	if got, want := d.text(card+" [data-f=hardware]"),
		"AMD Ryzen 9 7950X 16-Core Processor, 64 GB memory, 2× NVIDIA GeForce RTX 3090 (24 GB), Linux"; got != want {
		t.Errorf("hardware line %q, want %q", got, want)
	}
	lines := eval[[]string](d, "the model lines", `[...document.querySelectorAll("`+card+` .models li")].map((li) => li.textContent)`)
	want := []string{"qwen3.6:27b (27B, Q4_K_M, context 32,768, served) · median 45 tok/s over 7 calls",
		"gemma4:12b (12B, Q8_0) · median – tok/s"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("model lines %q, want %q", lines, want)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, pr := range d.problems {
		t.Error(pr)
	}
}
