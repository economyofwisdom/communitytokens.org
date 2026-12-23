package badges

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Sticker is one modality sticker from stickers.json: a live 88×31 capability badge derived from
// the endpoints a box's agent advertises (chat, images, speech/transcriptions, videos), rather
// than awarded in the box_badges table.
type Sticker struct {
	ID           string   `json:"id"`
	Modality     string   `json:"modality"`
	Label        string   `json:"label"`
	Lines        []string `json:"lines"`
	Alt          string   `json:"alt"`
	Description  string   `json:"description"`
	Capabilities []string `json:"capabilities"`
}

//go:embed stickers.json
var stickersManifestJSON []byte

var stickersManifest = mustParseStickers(stickersManifestJSON)

// knownStickerCapabilities are the capabilities an agent reports. Embeddings has no sticker yet,
// but a box that reports it alone is no text-chat box.
var knownStickerCapabilities = map[string]bool{
	"chat":           true,
	"images":         true,
	"speech":         true,
	"transcriptions": true,
	"videos":         true,
	"embeddings":     true,
}

// Stickers returns every modality sticker in manifest order.
func Stickers() []Sticker {
	out := make([]Sticker, len(stickersManifest))
	for i, s := range stickersManifest {
		out[i] = s.clone()
	}
	return out
}

// GetSticker returns the modality sticker with the given id, and whether there is one.
func GetSticker(id string) (Sticker, bool) {
	for _, s := range stickersManifest {
		if s.ID == id {
			return s.clone(), true
		}
	}
	return Sticker{}, false
}

// StickersForCapabilities returns the modality stickers matching a box's advertised capabilities,
// in canonical manifest order (text, images, audio, video). An older agent that advertises no
// capabilities defaults to chat (text).
func StickersForCapabilities(caps []string) []Sticker {
	have := map[string]bool{}
	for _, c := range caps {
		c = strings.ToLower(strings.TrimSpace(c))
		if knownStickerCapabilities[c] {
			have[c] = true
		}
	}
	if len(have) == 0 {
		have["chat"] = true
	}
	out := make([]Sticker, 0, len(stickersManifest))
	for _, s := range stickersManifest {
		for _, capName := range s.Capabilities {
			if have[capName] {
				out = append(out, s.clone())
				break
			}
		}
	}
	return out
}

func (s Sticker) clone() Sticker {
	s.Lines = slices.Clone(s.Lines)
	s.Capabilities = slices.Clone(s.Capabilities)
	return s
}

func mustParseStickers(data []byte) []Sticker {
	all, err := parseStickers(data)
	if err != nil {
		panic("stickers.json: " + err.Error())
	}
	return all
}

func parseStickers(data []byte) ([]Sticker, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var all []Sticker
	if err := dec.Decode(&all); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("data follows the list")
	}
	if len(all) == 0 {
		return nil, errors.New("the list is empty")
	}
	seenID := map[string]bool{}
	seenModality := map[string]bool{}
	for _, s := range all {
		switch {
		case !idPattern.MatchString(s.ID) || seenID[s.ID]:
			return nil, fmt.Errorf("id %q is malformed or repeated", s.ID)
		case !idPattern.MatchString(s.Modality) || seenModality[s.Modality]:
			return nil, fmt.Errorf("%s: modality %q is malformed or repeated", s.ID, s.Modality)
		case strings.TrimSpace(s.Label) == "" || strings.TrimSpace(s.Alt) == "" || strings.TrimSpace(s.Description) == "":
			return nil, fmt.Errorf("%s: label, alt and description are required", s.ID)
		case len(s.Lines) < 1 || len(s.Lines) > 2 || slices.Contains(s.Lines, ""):
			return nil, fmt.Errorf("%s: lines %q must hold one or two non-empty lines", s.ID, s.Lines)
		case len(s.Capabilities) == 0:
			return nil, fmt.Errorf("%s: at least one capability is required", s.ID)
		}
		for _, capName := range s.Capabilities {
			if !knownStickerCapabilities[capName] {
				return nil, fmt.Errorf("%s: unknown capability %q", s.ID, capName)
			}
		}
		seenID[s.ID] = true
		seenModality[s.Modality] = true
	}
	return all, nil
}
