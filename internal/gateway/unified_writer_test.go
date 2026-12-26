package gateway

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

const attrOfSev = `"communitytokens":{"node":"sev","model":"m","node_kind":"dedicated"}`

// smallHold stands in for maxAttrHold, so a test can go past it with little text.
const smallHold = 4 << 10

// attrWriter is a unified writer for a 200 answer of contentType, over a recorder.
func attrWriter(contentType string) (*unifiedResponseWriter, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", contentType)
	return newUnifiedResponseWriter(rec, "sev", "m", nodeKindDedicated), rec
}

// writeIn writes s to u in pieces of size bytes and returns the most bytes u held back at any time.
func writeIn(t *testing.T, u *unifiedResponseWriter, rec *httptest.ResponseRecorder, s string, size int) int {
	t.Helper()
	most, sent, before := 0, 0, rec.Body.Len()
	for len(s) > 0 {
		piece := s[:min(size, len(s))]
		s = s[len(piece):]
		if n, err := u.Write([]byte(piece)); err != nil || n != len(piece) {
			t.Fatalf("Write = %d, %v, want %d", n, err, len(piece))
		}
		sent += len(piece)
		most = max(most, sent-(rec.Body.Len()-before))
	}
	return most
}

// TestUnifiedWriterHoldIsBounded: the writer holds at most hold bytes of an answer. A line
// or a run of white space past that reaches the consumer whole, in order and without attribution,
// and the stream's next line has attribution again.
func TestUnifiedWriterHoldIsBounded(t *testing.T) {
	const size = smallHold / 8
	long := `data: {"b64_json":"` + strings.Repeat("abcdefg", 3*smallHold/7) + `"}`
	spaces := strings.Repeat(" ", 3*smallHold)
	for _, tc := range []struct{ name, contentType, in, want string }{
		{"stream line", "text/event-stream",
			long + "\n\ndata: {\"n\":1}\n\n", long + "\n\ndata: {" + attrOfSev + ",\"n\":1}\n\n"},
		{"unfinished stream line", "text/event-stream", long, long},
		{"space before a JSON answer", "application/json", spaces + `{"n":1}`, spaces + `{"n":1}`},
		{"space inside a JSON answer", "application/json", "{" + spaces + `"n":1}`, "{" + spaces + `"n":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, rec := attrWriter(tc.contentType)
			u.hold = smallHold
			if most := writeIn(t, u, rec, tc.in, size); most > smallHold {
				t.Errorf("held %d bytes, want at most %d", most, smallHold)
			}
			u.flushTail()
			if !bytes.Equal(rec.Body.Bytes(), []byte(tc.want)) {
				t.Errorf("the consumer got %d bytes that differ from the %d wanted", rec.Body.Len(), len(tc.want))
			}
		})
	}
}

// TestUnifiedWriterLongLineKeepsAttribution: a line of exactly maxAttrHold bytes, such as one
// with a picture in it, has attribution.
func TestUnifiedWriterLongLineKeepsAttribution(t *testing.T) {
	head, tail := `data: {`, `"b64_json":"`
	fill := strings.Repeat("a", maxAttrHold-len(head)-len(tail)-len(`"}`)) + `"}`
	u, rec := attrWriter("text/event-stream")
	if most := writeIn(t, u, rec, head+tail+fill+"\n\n", 32<<10); u.hold != 8<<20 || most > u.hold {
		t.Errorf("held %d bytes with a hold of %d, want at most 8 MiB", most, u.hold)
	}
	if want := head + attrOfSev + "," + tail + fill + "\n\n"; !bytes.Equal(rec.Body.Bytes(), []byte(want)) {
		t.Errorf("the consumer got %d bytes that differ from the %d wanted", rec.Body.Len(), len(want))
	}
}

// TestUnifiedWriterPieces: a stream reads the same whatever pieces it arrives in.
func TestUnifiedWriterPieces(t *testing.T) {
	const in = "event: x\r\ndata: {\"n\":1}\r\n\r\n: note\ndata:{ }\n\ndata: {\"n\":2}\n\ndata: [DONE]\n\ndata: {\"n\":3}"
	const want = "event: x\r\ndata: {" + attrOfSev + ",\"n\":1}\r\n\r\n: note\ndata: {" + attrOfSev + "}\n\ndata: {" +
		attrOfSev + ",\"n\":2}\n\ndata: [DONE]\n\ndata: {" + attrOfSev + ",\"n\":3}"
	for size := 1; size <= len(in); size++ {
		u, rec := attrWriter("text/event-stream")
		writeIn(t, u, rec, in, size)
		u.flushTail()
		if got := rec.Body.String(); got != want {
			t.Fatalf("in pieces of %d:\n%q\nwant\n%q", size, got, want)
		}
	}
}

// TestUnifiedWriterJSONPieces: a JSON answer whose start is longer than hold goes out
// unchanged, and one whose start is as long as that has attribution, whatever pieces it arrives in.
func TestUnifiedWriterJSONPieces(t *testing.T) {
	for _, start := range []int{smallHold, smallHold + 1} {
		spaces := strings.Repeat(" ", start-1)
		for _, tc := range []struct{ name, head, rest string }{
			{"space before the object", spaces + "{", `"n":1}`},
			{"space inside the object", "{" + spaces, `"n":1}`},
		} {
			want := tc.head + tc.rest
			if start <= smallHold {
				want = tc.head + attrOfSev + "," + tc.rest
			}
			for _, cut := range []int{1, start - 1, start, start + 1} {
				u, rec := attrWriter("application/json")
				u.hold = smallHold
				in := tc.head + tc.rest
				for _, piece := range []string{in[:cut], in[cut:]} {
					if n, err := u.Write([]byte(piece)); err != nil || n != len(piece) {
						t.Fatalf("Write = %d, %v, want %d", n, err, len(piece))
					}
				}
				u.flushTail()
				if !bytes.Equal(rec.Body.Bytes(), []byte(want)) {
					t.Errorf("%s, a start of %d bytes cut at %d: the consumer got %d bytes that differ from the %d wanted",
						tc.name, start, cut, rec.Body.Len(), len(want))
				}
			}
		}
	}
}

func BenchmarkUnifiedWriterLongLine(b *testing.B) {
	p := bytes.Repeat([]byte("a"), 64)
	for b.Loop() {
		u, _ := attrWriter("text/event-stream")
		for range (2 << 20) / len(p) {
			_, _ = u.Write(p)
		}
	}
}
