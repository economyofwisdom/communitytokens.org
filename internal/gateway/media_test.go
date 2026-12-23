package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
	"time"

	"github.com/past5/communitytokens.org/internal/proto"
	"github.com/past5/communitytokens.org/internal/store"
)

func TestShapeImageRequest(t *testing.T) {
	shared := []proto.Model{{Name: "z-image-turbo"}}

	t.Run("valid request kept intact", func(t *testing.T) {
		body := `{"model":"z-image-turbo","prompt":"sunset over mountains","n":3,"size":"1024x1024","steps":8}`
		out, model, err := ShapeImageRequest([]byte(body), shared)
		if err != nil {
			t.Fatal(err)
		}
		if model != "z-image-turbo" {
			t.Fatalf("model %q", model)
		}
		if string(out) != body {
			t.Fatalf("body changed:\n got %s\nwant %s", out, body)
		}
	})

	t.Run("n bounds and null", func(t *testing.T) {
		for _, body := range []string{
			`{"model":"z-image-turbo","prompt":"x"}`,
			`{"model":"z-image-turbo","prompt":"x","n":1}`,
			`{"model":"z-image-turbo","prompt":"x","n":4}`,
			`{"model":"z-image-turbo","prompt":"x","n":null}`,
		} {
			if _, _, err := ShapeImageRequest([]byte(body), shared); err != nil {
				t.Errorf("%s: unexpected error %v", body, err)
			}
		}
		for body, want := range map[string]string{
			`{"model":"z-image-turbo","prompt":"x","n":0}`:   "n must be a whole number from 1 to 4",
			`{"model":"z-image-turbo","prompt":"x","n":5}`:   "n must be a whole number from 1 to 4",
			`{"model":"z-image-turbo","prompt":"x","n":-1}`:  "n must be a whole number from 1 to 4",
			`{"model":"z-image-turbo","prompt":"x","n":1.5}`: "n must be a whole number from 1 to 4",
			`{"model":"z-image-turbo","prompt":"x","n":"2"}`: "n must be a whole number from 1 to 4",
			`{"model":"z-image-turbo","prompt":"x","N":2}`:   `key "N" must be spelled "n"`,
			`{"model":"other","prompt":"x"}`:                 "model not shared: other",
			`{"prompt":"x"}`:                                 "model is required",
			`{"model":"z-image-turbo","Model":"other"}`:      `request must name the model once, as "model"`,
			`["not-an-object"]`:                              "request body must be a JSON object",
		} {
			if _, _, err := ShapeImageRequest([]byte(body), shared); err == nil || err.Error() != want {
				t.Errorf("%s: got %v, want %q", body, err, want)
			}
		}
	})

	t.Run("too large", func(t *testing.T) {
		big := bytes.Repeat([]byte("a"), MaxBody+1)
		if _, _, err := ShapeImageRequest(big, shared); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("got %v, want ErrTooLarge", err)
		}
	})
}

func TestShapeSpeechRequest(t *testing.T) {
	shared := []proto.Model{{Name: "kokoro-82m"}}

	body := `{"model":"kokoro-82m","input":"Hello Vancouver","voice":"af_heart","response_format":"mp3","speed":1.0}`
	out, model, err := ShapeSpeechRequest([]byte(body), shared)
	if err != nil {
		t.Fatal(err)
	}
	if model != "kokoro-82m" || string(out) != body {
		t.Fatalf("got (%q, %s)", model, out)
	}

	for bad, want := range map[string]string{
		`{"model":"other","input":"hi"}`:         "model not shared: other",
		`{"input":"hi"}`:                         "model is required",
		`{"model":"kokoro-82m","MODEL":"other"}`: `request must name the model once, as "model"`,
		`not json`:                               "request body must be a JSON object",
	} {
		if _, _, err := ShapeSpeechRequest([]byte(bad), shared); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", bad, err, want)
		}
	}

	big := bytes.Repeat([]byte("a"), MaxBody+1)
	if _, _, err := ShapeSpeechRequest(big, shared); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
}

func TestCheckTranscriptionRequest(t *testing.T) {
	shared := []proto.Model{{Name: "whisper-large-v3"}}
	ct, body := makeTranscriptionForm(t, "whisper-large-v3", []byte("RIFF\x00\x01\x02audio"))

	model, err := CheckTranscriptionRequest(ct, body, shared)
	if err != nil || model != "whisper-large-v3" {
		t.Fatalf("got (%q, %v)", model, err)
	}

	ctOther, bodyOther := makeTranscriptionForm(t, "other-model", []byte("RIFFaudio"))
	if _, err := CheckTranscriptionRequest(ctOther, bodyOther, shared); err == nil || err.Error() != "model not shared: other-model" {
		t.Fatalf("unshared: got %v", err)
	}

	big := make([]byte, MaxAudioBody+1)
	if _, err := CheckTranscriptionRequest(ct, big, shared); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large: got %v, want ErrTooLarge", err)
	}
}

func makeTranscriptionForm(t *testing.T, model string, audio []byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if model != "" {
		if err := w.WriteField("model", model); err != nil {
			t.Fatal(err)
		}
	}
	if audio != nil {
		p, err := w.CreateFormFile("file", "clip.wav")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Write(audio); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), buf.Bytes()
}

func (e *env) postPath(box, path, key, contentType string, body []byte) (result, http.Header) {
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, e.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("X-CT-Box", box)
	req.Header.Set("Authorization", "Bearer "+key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return result{err: err}, nil
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return result{status: resp.StatusCode, body: string(b), err: err}, resp.Header
}

// TestMediaRelayAndContentTypes verifies end-to-end proxy handling for image generation,
// text-to-speech, and audio transcription: validation, per-endpoint safe response content types,
// binary payload preservation, size limits, and ledger recording.
func TestMediaRelayAndContentTypes(t *testing.T) {
	e := newEnv(t, nil)
	const box = "test-media"
	e.addBox(box, "tok")
	e.addKey("k1", "ctk_one", "", false)
	e.proxy.PerMinute = 100
	e.proxy.PerDay = 100
	a := e.connect(box, "tok", true,
		proto.Model{Name: "z-image-turbo"},
		proto.Model{Name: "kokoro-82m"},
		proto.Model{Name: "whisper-large-v3"},
	)

	type callOut struct {
		r result
		h http.Header
	}
	doCall := func(path, reqCT string, reqBody []byte, respCT string, respBody []byte) (proto.Frame, callOut) {
		t.Helper()
		ch := make(chan callOut, 1)
		go func() {
			r, h := e.postPath(box, path, "ctk_one", reqCT, reqBody)
			ch <- callOut{r: r, h: h}
		}()
		f := a.nextReq()
		head := proto.Frame{T: "head", ID: f.ID, Status: http.StatusOK}
		if respCT != "" {
			head.Header = map[string]string{"Content-Type": respCT}
		}
		a.send(head, proto.Frame{T: "body", ID: f.ID, Body: respBody}, proto.Frame{T: "end", ID: f.ID})
		select {
		case out := <-ch:
			return f, out
		case <-time.After(5 * time.Second):
			t.Fatalf("no response for %s", path)
			return proto.Frame{}, callOut{}
		}
	}

	// 1. Images: JSON, SSE progress streams, and safe raster types allowed; HTML and SVG forced to application/json.
	imgReq := []byte(`{"model":"z-image-turbo","prompt":"sunset","n":3}`)
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff}
	sseBytes := []byte("data: {\"type\":\"image_generation.progress\",\"step\":1,\"total_steps\":2}\n\ndata: {\"type\":\"image_generation.completed\",\"b64_json\":\"AA==\"}\n\ndata: [DONE]\n\n")
	for _, tc := range []struct {
		sent, served string
		body         []byte
	}{
		{"application/json", "application/json", []byte(`{"created":1,"data":[{"b64_json":"AA=="}]}`)},
		{"text/event-stream", "text/event-stream", sseBytes},
		{"image/png", "image/png", pngBytes},
		{"image/jpeg", "image/jpeg", []byte{0xff, 0xd8, 0xff, 0xd9}},
		{"image/webp", "image/webp", []byte("RIFF\x00\x00\x00\x00WEBP")},
		{"image/svg+xml", "application/json", []byte("<svg><script>alert(1)</script></svg>")},
		{"text/html; charset=utf-8", "application/json", []byte("<html>nope</html>")},
	} {
		f, out := doCall("/v1/images/generations", "application/json", imgReq, tc.sent, tc.body)
		if f.Method != http.MethodPost || f.Path != "/v1/images/generations" || !bytes.Equal(f.Body, imgReq) {
			t.Fatalf("images relayed %+v", f)
		}
		if out.r.status != 200 || !bytes.Equal([]byte(out.r.body), tc.body) {
			t.Fatalf("images %q: status %d len %d", tc.sent, out.r.status, len(out.r.body))
		}
		if got := out.h.Get("Content-Type"); got != tc.served {
			t.Errorf("images sent %q: served %q, want %q", tc.sent, got, tc.served)
		}
		if out.h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("images sent %q: missing nosniff", tc.sent)
		}
	}

	// 2. Speech: audio binary formats allowed; HTML forced to application/json.
	ttsReq := []byte(`{"model":"kokoro-82m","input":"Hello meetup","voice":"af_heart"}`)
	wavBytes := []byte{'R', 'I', 'F', 'F', 0x00, 0x01, 0xff, 'W', 'A', 'V', 'E'}
	for _, tc := range []struct {
		sent, served string
		body         []byte
	}{
		{"audio/mpeg", "audio/mpeg", []byte{0xff, 0xfb, 0x90, 0x00}},
		{"audio/wav", "audio/wav", wavBytes},
		{"audio/ogg", "audio/ogg", []byte("OggS\x00")},
		{"audio/flac", "audio/flac", []byte("fLaC\x00")},
		{"audio/pcm", "audio/pcm", []byte{0x01, 0x02, 0x00, 0xff}},
		{"application/octet-stream", "application/octet-stream", wavBytes},
		{"text/html", "application/json", []byte("<html>nope</html>")},
	} {
		f, out := doCall("/v1/audio/speech", "application/json", ttsReq, tc.sent, tc.body)
		if f.Method != http.MethodPost || f.Path != "/v1/audio/speech" || !bytes.Equal(f.Body, ttsReq) {
			t.Fatalf("speech relayed %+v", f)
		}
		if out.r.status != 200 || !bytes.Equal([]byte(out.r.body), tc.body) {
			t.Fatalf("speech %q: status %d", tc.sent, out.r.status)
		}
		if got := out.h.Get("Content-Type"); got != tc.served {
			t.Errorf("speech sent %q: served %q, want %q", tc.sent, got, tc.served)
		}
	}

	// 3. Transcriptions: multipart forwarded intact, supports clips larger than MaxBody (2 MiB).
	largeAudio := bytes.Repeat([]byte{0x11, 0x22, 0x00, 0xfe}, (2<<20)/4)
	formCT, formBody := makeTranscriptionForm(t, "whisper-large-v3", largeAudio)
	for _, tc := range []struct {
		sent, served string
		body         []byte
	}{
		{"application/json", "application/json", []byte(`{"text":"welcome to vancouver"}`)},
		{"text/plain; charset=utf-8", "text/plain; charset=utf-8", []byte("welcome to vancouver\n")},
		{"text/vtt; charset=utf-8", "text/vtt; charset=utf-8", []byte("WEBVTT\n\n00:00.000 --> 00:02.000\nwelcome\n")},
		{"application/x-subrip; charset=utf-8", "application/x-subrip; charset=utf-8", []byte("1\n00:00:00,000 --> 00:00:02,000\nwelcome\n")},
		{"text/srt", "text/srt", []byte("1\n00:00:00,000 --> 00:00:02,000\nwelcome\n")},
		{"text/html", "application/json", []byte("<html>nope</html>")},
	} {
		f, out := doCall("/v1/audio/transcriptions", formCT, formBody, tc.sent, tc.body)
		if f.Method != http.MethodPost || f.Path != "/v1/audio/transcriptions" {
			t.Fatalf("transcriptions relayed %+v", f)
		}
		if f.Header["Content-Type"] != formCT {
			t.Fatalf("boundary lost: got %q want %q", f.Header["Content-Type"], formCT)
		}
		if !bytes.Equal(f.Body, formBody) {
			t.Fatalf("multipart body altered: got %d bytes want %d", len(f.Body), len(formBody))
		}
		if out.r.status != 200 || !bytes.Equal([]byte(out.r.body), tc.body) {
			t.Fatalf("transcriptions %q: status %d", tc.sent, out.r.status)
		}
		if got := out.h.Get("Content-Type"); got != tc.served {
			t.Errorf("transcriptions sent %q: served %q, want %q", tc.sent, got, tc.served)
		}
	}

	// 4. Ledger recorded every media call with its model and NULL tokens.
	const wantRows = 7 + 7 + 6
	var rows []store.Usage
	waitFor(t, "media ledger rows", func() bool {
		rows, _ = e.st.ListUsage(t.Context(), box)
		return len(rows) == wantRows
	})
	seenModels := map[string]int{}
	for _, row := range rows {
		seenModels[row.Model]++
		if row.Status != 200 {
			t.Errorf("row %+v: want status 200", row)
		}
		if row.PromptTokens != nil || row.CompletionTokens != nil {
			t.Errorf("row %+v: want nil token counts when engine sent no usage", row)
		}
	}
	if seenModels["z-image-turbo"] != 7 || seenModels["kokoro-82m"] != 7 || seenModels["whisper-large-v3"] != 6 {
		t.Fatalf("ledger model counts %v", seenModels)
	}

	// 5. Validation errors, size limit, and disallowed methods never reach the agent.
	r, _ := e.postPath(box, "/v1/images/generations", "ctk_one", "application/json", []byte(`{"model":"z-image-turbo","n":9}`))
	expectError(t, r, 400, "n must be a whole number from 1 to 4")

	r, _ = e.postPath(box, "/v1/audio/speech", "ctk_one", "application/json", []byte(`{"model":"unshared","input":"hi"}`))
	expectError(t, r, 400, "model not shared: unshared")

	r, _ = e.postPath(box, "/v1/audio/transcriptions", "ctk_one", "application/json", []byte(`{"model":"whisper-large-v3"}`))
	expectError(t, r, 400, "request must be multipart/form-data with a boundary")

	tooBigAudio := make([]byte, MaxAudioBody+1)
	r, _ = e.postPath(box, "/v1/audio/transcriptions", "ctk_one", formCT, tooBigAudio)
	expectError(t, r, 413, "request too large")

	for _, path := range []string{"/v1/images/generations", "/v1/audio/speech", "/v1/audio/transcriptions"} {
		expectError(t, e.get(box, path, "ctk_one"), 404, "not found")
	}
	r, _ = e.postPath(box, "/v1/rerank", "ctk_one", "application/json", []byte(`{"model":"z-image-turbo"}`))
	expectError(t, r, 404, "not found")

	// Verify none of the rejected requests reached the agent.
	select {
	case f := <-a.reqs:
		t.Fatalf("rejected call reached agent: %+v", f)
	case <-time.After(100 * time.Millisecond):
	}

	// Confirm the JSON helper unmarshals cleanly (keeps encoding/json import used if needed).
	var check map[string]any
	if err := json.Unmarshal(imgReq, &check); err != nil {
		t.Fatal(err)
	}
}
