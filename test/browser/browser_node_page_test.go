package browser

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strconv"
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

// TestBrowserNodeListensWhileItReadsAPrompt: the CPU engine lets the page take the gateway's frames
// while it reads a long prompt, so a cancel stops it there and a ping gets its pong.
func TestBrowserNodeListensWhileItReadsAPrompt(t *testing.T) {
	p := openNodePage(t, "tab-prompt")
	defer p.finish(p.s)
	p.pickFiles(tinyLlama())
	p.load("local-bin-wasm")
	p.typeInto("#bn-share-key", p.ownerKey)
	tabID := p.share()
	// The tiny model calls Math.cos twice for each token, so each token takes 100 ms.
	p.js("slow the CPU engine", `(() => {
		const cos = Math.cos;
		window.cosCalls = 0;
		Math.cos = (x) => {
			window.cosCalls++;
			for (const end = performance.now() + 50; performance.now() < end;);
			return cos(x);
		};
	})()`)
	const letters = 50
	ctx, leave := context.WithTimeout(t.Context(), time.Second)
	defer leave()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.s.origin+"/api/browser-nodes/"+tabID+"/v1/chat/completions",
		strings.NewReader(strings.Replace(chatHi, "hi", strings.Repeat("b", letters), 1)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+p.ownerKey)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("the call ended with status %d before its caller left", resp.StatusCode)
	}
	p.contains("#bn-log", "Served call: stopped before its end")
	if read := eval[int](p.tab, "the tokens read", `window.cosCalls / 2`); read >= letters {
		t.Errorf("the engine read %d tokens before it stopped, want fewer than the prompt's %d", read, letters)
	}
}

// TestBrowserNodeSharesAgainAfterStop: Share this tab works again after Stop sharing.
func TestBrowserNodeSharesAgainAfterStop(t *testing.T) {
	p := openNodePage(t, "tab-again")
	defer p.finish(p.s)
	p.load("browser-ai")
	p.typeInto("#bn-share-key", p.ownerKey)
	first := p.share()
	p.click("#bn-share-stop")
	p.contains("#bn-share-pill", "LOCAL ONLY")
	if eval[bool](p.tab, "the Share button", `document.getElementById("bn-share-start").disabled`) {
		t.Fatal("Share this tab is disabled after Stop sharing")
	}
	if second := p.share(); second == first {
		t.Errorf("the second share is still tab %s", first)
	}
}

// TestBrowserNodeStopsSharingToLoad: loading another model ends the share first and says so, with a
// call under way too. The next share offers the new model. After a failed load the page has no
// model, and Share this tab waits for one.
func TestBrowserNodeStopsSharingToLoad(t *testing.T) {
	p := openNodePage(t, "tab-load")
	defer p.finish(p.s)
	p.load(webLLMModel)
	p.typeInto("#bn-share-key", p.ownerKey)
	tabID := p.share()
	p.js("answer without end", `window.stubEndless = true`)
	resp := p.call(t.Context(), tabID, strings.Replace(chatHi, "{", `{"stream":true,`, 1))
	defer func() { _ = resp.Body.Close() }()
	body := bufio.NewReader(resp.Body)
	if _, err := body.ReadString('\n'); err != nil {
		t.Fatal(err)
	}

	p.startLoad("browser-ai")
	p.contains("#bn-share-status", "Stopped sharing")
	p.contains("#bn-share-pill", "LOCAL ONLY")
	p.contains("#bn-load-status", "Ready: browser-ondevice-ai")
	p.waitPool("no tab", func(tabs []poolTab) bool { return len(tabs) == 0 })
	if rest, _ := io.ReadAll(body); !strings.HasSuffix(string(rest), `data: {"error":{"message":"browser tab disconnected"}}`+"\n\n") {
		t.Errorf("the call under way ended %q", rest[max(0, len(rest)-120):])
	}

	p.js("answer to the end", `window.stubEndless = false`)
	tabID = p.share()
	if tabs := p.pool(); len(tabs) != 1 || tabs[0].Model != "browser-ondevice-ai" {
		t.Errorf("the pool is %+v, want one tab with browser-ondevice-ai", tabs)
	}
	if got := p.answer(tabID, chatHi); got != "Built-in answer." {
		t.Errorf("the new model answered %q", got)
	}

	p.click("#bn-share-stop")
	p.load(webLLMModel)
	p.share()
	p.js("fail the next load", `window.stubLoadFails = true`)
	p.startLoad(webLLMModel)
	p.contains("#bn-load-status", "stub load failed")
	p.contains("#bn-share-pill", "LOCAL ONLY")
	p.waitPool("no tab", func(tabs []poolTab) bool { return len(tabs) == 0 })
	if !eval[bool](p.tab, "the buttons", `["bn-share-start", "bn-test-run"].every((id) => document.getElementById(id).disabled)`) {
		t.Error("Share this tab or Run locally is enabled with no model loaded")
	}
}

// byteLlama is a llama2.c model, with its tokenizer, that answers with the two UTF-8 bytes of é, a
// token each, in turn at temperature 0 until the call's cap.
func byteLlama() (weights, tokenizer []byte) {
	const dim, hidden, layers, heads, vocab, seq = 4, 4, 1, 1, 300, 64
	const lead, tail = 10, 11 // the tokens <0xC3> and <0xA9>
	put := func(vs ...float32) {
		for _, v := range vs {
			weights = binary.LittleEndian.AppendUint32(weights, math.Float32bits(v))
		}
	}
	for _, n := range []int32{dim, hidden, layers, heads, heads, -vocab, seq} { // below 0: an output matrix of its own
		weights = binary.LittleEndian.AppendUint32(weights, uint32(n)) //nolint:gosec // G115: the header holds the number's bits
	}
	for i := range vocab { // each token's vector: one for lead, one for tail, one for the rest
		switch i {
		case lead:
			put(1, 0, 0, 0)
		case tail:
			put(0, 1, 0, 0)
		default:
			put(0, 0, 1, 0)
		}
	}
	put(make([]float32, 2*dim+4*dim*dim+3*dim*hidden)...) // the layer adds nothing
	put(1, 1, 1, 1)                                       // the last norm keeps the vector's direction
	put(make([]float32, seq*dim)...)
	for i := range vocab { // tail follows lead, and lead follows anything else
		switch i {
		case lead:
			put(0, 1, 1, 0)
		case tail:
			put(1, 0, 0, 0)
		default:
			put(0, 0, 0, 0)
		}
	}
	tokenizer = binary.LittleEndian.AppendUint32(nil, 8)
	for i := range vocab {
		piece := "<t" + strconv.Itoa(i) + ">"
		switch i {
		case lead:
			piece = "<0xC3>"
		case tail:
			piece = "<0xA9>"
		}
		tokenizer = binary.LittleEndian.AppendUint32(tokenizer, math.Float32bits(0))
		tokenizer = binary.LittleEndian.AppendUint32(tokenizer, uint32(len(piece))) //nolint:gosec // G115: a piece is at most six bytes
		tokenizer = append(tokenizer, piece...)
	}
	return weights, tokenizer
}

// TestBrowserNodeDecodesUTF8: the CPU engine joins a character's bytes when they come as separate
// tokens. A character the cap cuts short shows as one replacement mark.
func TestBrowserNodeDecodesUTF8(t *testing.T) {
	p := openNodePage(t, "tab-utf8")
	defer p.finish(p.s)
	p.pickFiles(byteLlama())
	p.load("local-bin-wasm")
	p.typeInto("#bn-share-key", p.ownerKey)
	tabID := p.share()
	for _, tc := range []struct {
		maxTokens int // the engine writes one token more
		want      string
	}{{5, "ééé"}, {4, "éé\uFFFD"}} {
		if got := p.answer(tabID, strings.Replace(chatHi, "{", `{"max_tokens":`+strconv.Itoa(tc.maxTokens)+`,`, 1)); got != tc.want {
			t.Errorf("max_tokens %d: the answer is %q, want %q", tc.maxTokens, got, tc.want)
		}
	}
}
