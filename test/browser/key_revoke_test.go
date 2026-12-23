package browser

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/agent"
)

// TestMessengerRevokesKey (#254, ADR 0045): in headless Chrome, a 24-hour session in /messenger
// sends a prompt; Revoke key arms on the first press and revokes on the second, which clears the
// stored session and returns to the quick-start card. The key's next send is refused: pasted back,
// it gets 401 "key revoked", and the messenger says so and forgets it.
//
//	CT_BROWSER=1 go test -v -count=1 -run TestMessengerRevokesKey ./test/browser/
func TestMessengerRevokesKey(t *testing.T) {
	if os.Getenv("CT_BROWSER") != "1" {
		t.Skip("set CT_BROWSER=1 to run the browser test: it starts headless Chrome")
	}
	s := startChatSite(t)
	eng := startChatEngine(t)
	env := chatEnroll(t, s, eng.url, &chatBuffer{})
	runCtx, stopAgent := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		if err := agent.Run(runCtx, env); err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	t.Cleanup(func() {
		stopAgent()
		<-ran
	})

	p := newChatTab(t, chatViewport{name: "375x812", width: 375, height: 812, scale: 2, mobile: true})
	p.open(s.origin + "/messenger")
	p.wait("messenger ready", `document.fonts.status === "loaded" &&
		document.querySelector("#status").textContent === "Connected to the Vancouver Community Gateway"`, 15*time.Second)
	if !p.check("revoke hidden before a key", `document.querySelector("#key-revoke").hidden`) {
		t.Error("Revoke key shows with no key")
	}
	p.click("#quick-start-btn")
	p.wait("session active", `document.querySelector("#quick-start").hidden && !document.querySelector("#key-held").hidden &&
		!document.querySelector("#key-revoke").hidden && localStorage.length === 1`, 10*time.Second)
	key := p.eval("the stored session key", `JSON.parse(localStorage.getItem("ct.messenger.session.v1")).key`)
	p.send("A prompt before the revoke", true)
	p.waitAnswered(1, 15*time.Second)

	// The first press arms Revoke key and ends nothing.
	p.click("#key-revoke")
	if got := p.text("#key-revoke"); got != "Press again to revoke" {
		t.Errorf("armed revoke reads %q", got)
	}
	if !p.check("still active after one press", `!document.querySelector("#key-held").hidden && localStorage.length === 1`) {
		t.Fatal("one press of Revoke key ended the session")
	}
	p.click("#key-revoke")
	p.wait("revoked and forgotten", `!document.querySelector("#quick-start").hidden && document.querySelector("#key-held").hidden &&
		localStorage.length === 0 && document.querySelector("#key-note").textContent.includes("Key revoked")`, 10*time.Second)

	// The gateway refuses the key from now on.
	req, _ := http.NewRequestWithContext(t.Context(), "GET", s.server+"/api/vouches/mine", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the revoked key got %d from /api/vouches/mine, want 401", resp.StatusCode)
	}

	// Pasted back, the key's next send is refused, and the messenger names the reason.
	p.click("#quick-start-paste")
	p.wait("paste key field visible", `getComputedStyle(document.querySelector("#key-ask")).display !== "none"`, 5*time.Second)
	p.typeInto("#key", key)
	p.click("#key-use")
	p.wait("pasted key active", `!document.querySelector("#key-held").hidden`, 5*time.Second)
	p.expect("/v1/chat/completions", http.StatusUnauthorized)
	p.send("A prompt after the revoke", true)
	p.wait("revoked key refused", `document.querySelector("#key-held").hidden &&
		document.querySelector("#key-note").textContent.includes("This key was revoked")`, 10*time.Second)

	checkChatPage(t, p)
	p.collectCSP()
	for _, v := range p.csp {
		p.fail("CSP violation: %s", v)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, u := range p.urls {
		if strings.Contains(u, "ctk_") || strings.Contains(u, "#k=") {
			t.Errorf("key appeared in request URL %s", u)
		}
	}
	for _, pr := range p.problems {
		t.Error(pr)
	}
}
