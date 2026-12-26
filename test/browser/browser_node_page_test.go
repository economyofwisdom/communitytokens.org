package browser

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const webLLMModel = "SmolLM2-360M-Instruct-q4f16_1-MLC"

const chatHi = `{"messages":[{"role":"user","content":"hi"}],"temperature":0}`

// poolTab is a tab as GET /api/browser-nodes lists it.
type poolTab struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	Busy  bool   `json:"busy"`
}

func (p *nodePage) pool() []poolTab {
	p.t.Helper()
	req, err := http.NewRequestWithContext(p.t.Context(), http.MethodGet, p.s.origin+"/api/browser-nodes", nil)
	if err != nil {
		p.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out []poolTab
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		p.t.Fatal(err)
	}
	return out
}

// waitPool waits until the pool is as ok wants it.
func (p *nodePage) waitPool(what string, ok func([]poolTab) bool) {
	p.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; pause(p.t.Context(), 20*time.Millisecond) {
		got := p.pool()
		if ok(got) {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("the pool is %+v, want %s", got, what)
		}
	}
}

// answer is the tab's whole answer to a call, which must be served.
func (p *nodePage) answer(tabID, body string) string {
	p.t.Helper()
	resp := p.call(p.t.Context(), tabID, body)
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var v struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(b, &v); err != nil || resp.StatusCode != http.StatusOK || len(v.Choices) != 1 {
		p.t.Fatalf("the call got %d %s", resp.StatusCode, b)
	}
	return v.Choices[0].Message.Content
}

// TestBrowserNodeStopsACancelledAnswer: when a caller leaves, each kind of engine stops the answer,
// and the tab is free for the next call.
func TestBrowserNodeStopsACancelledAnswer(t *testing.T) {
	p := openNodePage(t, "tab-cancel")
	defer p.finish(p.s)
	p.pickFiles(tinyLlama())
	// The CPU engine lets the page work every fourth token. A longer pause there makes its answer last.
	p.js("slow the CPU engine", `(() => {
		const set = window.setTimeout;
		window.setTimeout = (f, ms, ...rest) => set(f, ms === 0 ? 300 : ms, ...rest);
	})()`)
	p.typeInto("#bn-share-key", p.ownerKey)
	for _, model := range []string{webLLMModel, "browser-ai", "local-bin-wasm"} {
		p.js("answer without end", `window.stubEndless = true; document.getElementById("bn-log").replaceChildren();`)
		p.load(model)
		tabID := p.share()
		ctx, leave := context.WithCancel(t.Context())
		resp := p.call(ctx, tabID, strings.Replace(chatHi, "{", `{"stream":true,`, 1))
		if line, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil || !strings.HasPrefix(line, "data: ") {
			t.Fatalf("%s: the stream began %q, err %v", model, line, err)
		}
		leave()
		_ = resp.Body.Close()
		p.contains("#bn-log", "Served call: stopped before its end")
		p.js("answer to the end", `window.stubEndless = false`)
		p.waitPool("one free tab", func(tabs []poolTab) bool { return len(tabs) == 1 && !tabs[0].Busy })
		if got := p.answer(tabID, chatHi); got == "" {
			t.Errorf("%s: the next call got an empty answer", model)
		}
		p.click("#bn-share-stop")
		p.waitPool("no tab", func(tabs []poolTab) bool { return len(tabs) == 0 })
	}
}
