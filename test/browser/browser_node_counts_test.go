package browser

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// stubTabEngines stands in for the engines a tab runs, inside this test alone: Chrome's built-in
// AI, which reports no token counts, and a GPU for WebLLM to find. While window.stubEndless is set
// an answer goes on until the page stops it.
const stubTabEngines = `
Object.defineProperty(window, "LanguageModel", { configurable: true, value: {
	availability: async () => "available",
	create: async () => ({ async *promptStreaming(prompt, options) {
		yield "Built-in ";
		while (window.stubEndless) {
			await new Promise((r) => setTimeout(r, 10));
			if (options && options.signal && options.signal.aborted) throw options.signal.reason;
			yield "word ";
		}
		yield "answer.";
	} }),
} });
Object.defineProperty(navigator, "gpu", { configurable: true, value: {
	requestAdapter: async () => ({ info: { vendor: "stub" } }),
} });`

// stubWebLLM answers in place of the WebLLM library and reports window.stubUsage, or no usage
// while that is unset. Its answer ends early on interruptGenerate and never ends once its engine is
// unloaded, and a load fails while window.stubLoadFails is set.
const stubWebLLM = `
export const prebuiltAppConfig = { model_list: [] };
export class WebWorkerMLCEngineHandler { onmessage() {} }
export async function CreateMLCEngine(id, config) {
	if (window.stubLoadFails) throw new Error("stub load failed");
	config.initProgressCallback({ progress: 1, text: "loaded" });
	let stopped = false, unloaded = false;
	return { async unload() { unloaded = true; }, interruptGenerate() { stopped = true; }, chat: { completions: { async create() {
		return (async function* () {
			stopped = false;
			while (window.stubEndless && !stopped) {
				yield { choices: [{ delta: { content: "word " } }] };
				await new Promise((r) => { if (!unloaded) setTimeout(r, 10); });
			}
			yield { choices: [{ delta: { content: "WebLLM answer." } }] };
			if (window.stubUsage) yield { choices: [], usage: window.stubUsage };
		})();
	} } } };
}
export const CreateWebWorkerMLCEngine = (worker, id, config) => CreateMLCEngine(id, config);`

// tinyLlama is a llama2.c model whose weights are all 0, with its tokenizer: at temperature 0 it
// answers token 0, the letter a, until the call's cap.
func tinyLlama() (weights, tokenizer []byte) {
	const dim, hidden, layers, heads, vocab, seq = 4, 4, 1, 1, 300, 64
	for _, n := range []uint32{dim, hidden, layers, heads, heads, vocab, seq} {
		weights = binary.LittleEndian.AppendUint32(weights, n)
	}
	floats := vocab*dim + 3*dim + 4*dim*dim + 3*dim*hidden + seq*dim
	weights = append(weights, make([]byte, 4*floats)...)
	tokenizer = binary.LittleEndian.AppendUint32(nil, 8)
	for i := range vocab {
		piece := "a"
		if i > 0 {
			piece = "<t" + strconv.Itoa(i) + ">"
		}
		tokenizer = binary.LittleEndian.AppendUint32(tokenizer, math.Float32bits(0))
		tokenizer = binary.LittleEndian.AppendUint32(tokenizer, uint32(len(piece))) //nolint:gosec // G115: a piece is at most six bytes
		tokenizer = append(tokenizer, piece...)
	}
	return weights, tokenizer
}

// nodePage is /browser-node open in headless Chrome with stub engines, on a site with one box.
type nodePage struct {
	*tab
	s        *site
	ownerKey string
}

func openNodePage(t *testing.T, name string) *nodePage {
	t.Helper()
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startSite(t)
	ownerKey := enrollOverHTTPAt(t, s, box, "Vancouver")
	p := &nodePage{tab: newTab(t, viewport{name: name, width: 1440, height: 900, scale: 1}), s: s, ownerKey: ownerKey}

	if err := chromedp.Listen(p.ctx, func(ev any) {
		e, ok := ev.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		go func(id fetch.RequestID) {
			_ = chromedp.Do(p.ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				_, err := cdp.Call(ctx, tg, fetch.FulfillRequest, fetch.FulfillRequestParams{RequestID: id, ResponseCode: 200,
					ResponseHeaders: []*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/javascript; charset=utf-8"}},
					Body:            []byte(stubWebLLM)})
				return err
			}))
		}(e.RequestID)
	}); err != nil {
		t.Fatal(err)
	}
	p.do("stub the engines", chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
		if _, err := cdp.Call(ctx, tg, page.AddScriptToEvaluateOnNewDocument,
			page.AddScriptToEvaluateOnNewDocumentParams{Source: stubTabEngines}); err != nil {
			return err
		}
		_, err := cdp.Call(ctx, tg, fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: "*/vendor/web-llm.js"}}})
		return err
	}))
	p.do("open /browser-node", chromedp.Navigate(s.origin+"/browser-node"))
	p.contains("#cap-builtin", "available")
	p.contains("#cap-webgpu", "stub")
	p.contains("#cap-wasm", "Verified")
	return p
}

func (p *nodePage) contains(sel, want string) {
	p.t.Helper()
	p.wait(sel+" contains "+want, `document.querySelector(`+jsString(sel)+`).textContent.includes(`+jsString(want)+`)`, 10*time.Second)
}

func (p *nodePage) js(what, script string) {
	p.t.Helper()
	p.do(what, chromedp.Evaluate[chromedp.Void](script))
}

// pickFiles puts a llama2.c model and its tokenizer in the page's file fields.
func (p *nodePage) pickFiles(weights, tokenizer []byte) {
	p.t.Helper()
	p.js("pick the local model files", `(() => {
		const pick = (id, name, b64) => {
			const files = new DataTransfer();
			files.items.add(new File([Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))], name));
			document.getElementById(id).files = files.files;
		};
		pick("bn-model-file", "tiny.bin", "`+base64.StdEncoding.EncodeToString(weights)+`");
		pick("bn-tok-file", "tokenizer.bin", "`+base64.StdEncoding.EncodeToString(tokenizer)+`");
	})()`)
}

// startLoad presses Load model for model, and load waits for it to be ready.
func (p *nodePage) startLoad(model string) {
	p.t.Helper()
	p.js("choose "+model, `document.getElementById("bn-load-status").textContent = "";
		document.getElementById("bn-model").value = `+jsString(model)+`;`)
	p.click("#bn-load")
}

func (p *nodePage) load(model string) {
	p.t.Helper()
	p.startLoad(model)
	p.contains("#bn-load-status", "Ready: ")
}

// share presses Share this tab and returns the tab's id.
func (p *nodePage) share() string {
	p.t.Helper()
	p.click("#bn-share-start")
	p.contains("#bn-share-pill", "LIVE · tab-")
	return strings.TrimPrefix(p.text("#bn-share-pill"), "LIVE · ")
}

// call sends the tab a chat call. The caller closes the reply's body.
func (p *nodePage) call(ctx context.Context, tabID, body string) *http.Response {
	p.t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.s.origin+"/api/browser-nodes/"+tabID+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+p.ownerKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	return resp
}

// TestBrowserNodeSendsReportedCountsOnly loads each kind of engine into /browser-node, runs it
// locally, shares the tab and calls it. The page's log, the reply's usage and the ledger row hold
// the counts the engine reported, or the CPU engine counted, and none when it reported none.
func TestBrowserNodeSendsReportedCountsOnly(t *testing.T) {
	p := openNodePage(t, "tab-counts")
	defer p.finish(p.s)
	p.pickFiles(tinyLlama())

	none := regexp.MustCompile(` · (Local test|Served call): done in [\d.]+ s, no token count from the engine$`)
	tabID, seen := "", map[string]bool{}
	for _, c := range []struct {
		name, model, stubUsage string
		usage                  string // the reply's usage, "" when it has none
		prompt, completion     string // the ledger row's counts
		log                    *regexp.Regexp
	}{
		{"built-in AI", "browser-ai", "null", "", "none", "none", none},
		{"WebLLM without a report", webLLMModel, "null", "", "none", "none", none},
		{"WebLLM with a report", webLLMModel, "{ prompt_tokens: 9, completion_tokens: 3 }",
			`{"completion_tokens":3,"prompt_tokens":9,"total_tokens":12}`, "9", "3",
			regexp.MustCompile(` · (Local test: 3 tokens in [\d.]+ s( \([\d.]+ tok/s\))?|Served call: 3 tokens in [\d.]+ s)$`)},
		// The prompt "hi" is the start token, a space and two letters; the answer is six times "a".
		{"CPU engine", "local-bin-wasm", "null", `{"completion_tokens":6,"prompt_tokens":4,"total_tokens":10}`, "4", "6",
			regexp.MustCompile(` · (Local test: \d+ tokens in [\d.]+ s( \([\d.]+ tok/s\))?|Served call: 6 tokens in [\d.]+ s)$`)},
	} {
		p.js("clear the log", `window.stubUsage = `+c.stubUsage+`; document.getElementById("bn-log").replaceChildren();`)
		p.load(c.model)
		checkLog := func(kind string) {
			t.Helper()
			p.contains("#bn-log", kind)
			if got := eval[string](p.tab, "the log", `document.querySelector("#bn-log li").textContent`); !strings.Contains(got, kind) || !c.log.MatchString(got) {
				t.Errorf("%s: log line %q, want %s", c.name, got, c.log)
			}
		}
		p.click("#bn-test-run")
		checkLog("Local test")

		if tabID == "" {
			p.typeInto("#bn-share-key", p.ownerKey)
			tabID = p.share()
		}
		resp := p.call(t.Context(), tabID, `{"messages":[{"role":"user","content":"hi"}],"max_tokens":5,"temperature":0}`)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var reply map[string]json.RawMessage
		if err := json.Unmarshal(body, &reply); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d, body %s", c.name, resp.StatusCode, body)
		}
		if got := string(reply["usage"]); got != c.usage {
			t.Errorf("%s: reply usage = %q, want %q", c.name, got, c.usage)
		}
		checkLog("Served call")

		rows, err := p.s.st.ListUsage(t.Context(), tabID)
		if err != nil || len(rows) != len(seen)+1 {
			t.Fatalf("%s: ledger holds %d rows, err %v, want %d", c.name, len(rows), err, len(seen)+1)
		}
		show := func(n *int) string {
			if n == nil {
				return "none"
			}
			return strconv.Itoa(*n)
		}
		for _, row := range rows { // rows of one second come in any order
			if seen[row.ID] {
				continue
			}
			seen[row.ID] = true
			if show(row.PromptTokens) != c.prompt || show(row.CompletionTokens) != c.completion {
				t.Errorf("%s: ledger counts = %s and %s, want %s and %s", c.name, show(row.PromptTokens), show(row.CompletionTokens), c.prompt, c.completion)
			}
		}
	}
}
