package recommend

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/past5/communitytokens.org/internal/proto"
)

// catalogFacts is testdata/catalog-facts.json: what the Ollama registry and the Hugging Face API
// answered on ReadOn for every model and artifact the catalog names. The tests compare the
// catalog with it offline. A new catalog entry or command needs its facts read and added there.
type catalogFacts struct {
	ReadOn   string                `json:"read_on"`
	Models   map[string]modelFacts `json:"models"`   // by catalog model id
	Rejected map[string]string     `json:"rejected"` // artifacts checked and found unusable, with the reason
}

type modelFacts struct {
	Card struct {
		Repo    string `json:"repo"`
		Licence string `json:"licence"`
		Params  int64  `json:"params"`
	} `json:"card"`
	Artifacts map[string]struct { // by runner_commands key
		Name          string `json:"name"`
		Source        string `json:"source"`
		DownloadBytes int64  `json:"download_bytes"`
	} `json:"artifacts"`
}

func loadCatalogFacts(t *testing.T) catalogFacts {
	t.Helper()
	b, err := os.ReadFile("testdata/catalog-facts.json")
	if err != nil {
		t.Fatal(err)
	}
	var f catalogFacts
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if f.ReadOn == "" || len(f.Models) == 0 {
		t.Fatalf("catalog facts carry no date or no models: %+v", f)
	}
	return f
}

// commandShapes match the whole command, so words a shell cannot run fail the match. The first
// group is the artifact the runner downloads.
var commandShapes = map[string]*regexp.Regexp{
	"ollama":       regexp.MustCompile(`^ollama pull (\S+)$`),
	"mlx":          regexp.MustCompile(`^mlx_vlm\.server --model (\S+)$`),
	"llama-server": regexp.MustCompile(`^llama-server -hf (\S+) --port 8080$`),
	"vllm":         regexp.MustCompile(`^vllm serve (\S+)(?: --\S+ \S+)*$`),
	"bridge":       regexp.MustCompile(`(?:^|[ (])([\w.-]+/[\w.-]*\w)`),
}

// checkAgainstFacts reports each way a model's licence, commands or download disagree with what
// the registry and Hugging Face answered. budgetGB is the memory the download has to fit in.
func checkAgainstFacts(facts catalogFacts, id, licence string, commands map[string]string, budgetGB int) []string {
	m, ok := facts.Models[id]
	if !ok {
		out := []string{fmt.Sprintf("%s: no facts recorded", id)}
		for runner, cmd := range commands {
			for name, why := range facts.Rejected {
				if strings.Contains(cmd, name) {
					out = append(out, fmt.Sprintf("%s: %s command names %s: %s", id, runner, name, why))
				}
			}
		}
		return out
	}
	var out []string
	// The catalog may add what a licence allows in parentheses after its name.
	name, _, _ := strings.Cut(licence, " (")
	if got := strings.ReplaceAll(strings.ToLower(name), " ", "-"); got != m.Card.Licence {
		out = append(out, fmt.Sprintf("%s: licence %q, the model card of %s says %q", id, licence, m.Card.Repo, m.Card.Licence))
	}
	if len(commands) == 0 {
		out = append(out, id+": no runner command")
	}
	for runner, cmd := range commands {
		shape, ok := commandShapes[runner]
		if !ok {
			out = append(out, fmt.Sprintf("%s: unknown runner %q", id, runner))
			continue
		}
		match := shape.FindStringSubmatch(cmd)
		if match == nil {
			out = append(out, fmt.Sprintf("%s: %s command %q is not a command naming an artifact", id, runner, cmd))
			continue
		}
		a, ok := m.Artifacts[runner]
		if !ok || a.Name != match[1] {
			repo, _, _ := strings.Cut(match[1], ":")
			why := cmp.Or(facts.Rejected[match[1]], facts.Rejected[repo], "no facts recorded for it")
			out = append(out, fmt.Sprintf("%s: %s command names %s: %s", id, runner, match[1], why))
			continue
		}
		if a.DownloadBytes <= 0 || !strings.HasPrefix(a.Source, "https://") {
			out = append(out, fmt.Sprintf("%s: facts for %s lack a size or a source", id, a.Name))
		}
		if a.DownloadBytes > int64(budgetGB)<<30 {
			out = append(out, fmt.Sprintf("%s: %s downloads %.1f GiB, over the %d GB it has to fit in",
				id, a.Name, float64(a.DownloadBytes)/(1<<30), budgetGB))
		}
	}
	return out
}

// TestCatalogMatchesRecordedFacts checks every entry, including those no swept machine ranks high
// enough to show: each command's artifact resolves and fits the entry's minimum memory, the
// licence is the model card's, and the parameter count is within 10% of the published one.
func TestCatalogMatchesRecordedFacts(t *testing.T) {
	facts := loadCatalogFacts(t)
	cat, err := DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cat.Models {
		for _, problem := range checkAgainstFacts(facts, m.ID, m.Licence, m.RunnerCommands, m.MinMemoryGB) {
			t.Error(problem)
		}
		if f, ok := facts.Models[m.ID]; ok {
			published := float64(f.Card.Params) / 1e9
			if math.Abs(m.ParamsTotalB-published) > published/10 {
				t.Errorf("%s: %.3fB parameters, %s has %.3fB", m.ID, m.ParamsTotalB, f.Card.Repo, published)
			}
		}
		delete(facts.Models, m.ID)
	}
	for id := range facts.Models {
		t.Errorf("facts recorded for %s, which the catalog does not hold", id)
	}
}

// sweepMachines covers every backend branch of RecommendBackends across the memory sizes
// producers run: Macs, single and paired NVIDIA cards, AMD cards and unified AMD, Intel, CPU only.
func sweepMachines() map[string]proto.Hardware {
	out := map[string]proto.Hardware{}
	for _, gb := range []int{8, 16, 18, 24, 32, 36, 48, 64, 96, 128, 192, 256, 512} {
		out[fmt.Sprintf("Mac %d GB", gb)] = proto.Hardware{Chip: "Apple M4", GPU: "Apple M4", MemoryGB: gb, OS: "macOS 15.7", Arch: "arm64"}
	}
	for _, gb := range []int{4, 6, 8, 10, 12, 16, 20, 24, 32, 48, 80, 96} {
		for _, os := range []string{"Ubuntu 24.04", "Windows 11"} {
			for n := 1; n <= 2; n++ {
				out[fmt.Sprintf("%s %dx NVIDIA %d GB", os, n, gb)] = proto.Hardware{
					Chip: "AMD Ryzen 9", MemoryGB: 64, GPU: "NVIDIA GeForce RTX", GPUVendor: "nvidia", GPUCount: n, GPUVRAMGB: n * gb, OS: os, Arch: "amd64",
				}
			}
		}
		out[fmt.Sprintf("Linux AMD %d GB", gb)] = proto.Hardware{
			Chip: "AMD Ryzen 9", MemoryGB: 64, GPU: "AMD Radeon", GPUVendor: "amd", GPUCount: 1, GPUVRAMGB: gb, OS: "Ubuntu 24.04", Arch: "amd64",
		}
	}
	for _, gb := range []int{32, 64, 96, 128} {
		out[fmt.Sprintf("Strix Halo %d GB", gb)] = proto.Hardware{Chip: "AMD Ryzen AI Max+ 395 (Strix Halo)", GPU: "AMD Radeon 8060S", MemoryGB: gb, OS: "Ubuntu 24.04", Arch: "amd64"}
	}
	for _, gb := range []int{8, 12, 16} {
		out[fmt.Sprintf("Intel Arc %d GB", gb)] = proto.Hardware{Chip: "Intel Core i7", GPU: "Intel Arc", GPUVendor: "intel", GPUCount: 1, GPUVRAMGB: gb, MemoryGB: 32, OS: "Ubuntu 24.04", Arch: "amd64"}
	}
	for _, gb := range []int{8, 16, 32, 64, 128} {
		out[fmt.Sprintf("CPU only %d GB", gb)] = proto.Hardware{Chip: "Intel Xeon", MemoryGB: gb, OS: "Debian GNU/Linux 12", Arch: "amd64"}
	}
	return out
}

// TestEveryPickHoldsAcrossMachines checks every pick a producer can be shown against the recorded
// facts, with the machine's own usable memory as the budget, and the command the text report
// prints for it: the primary backend's, or the next backend's with a note when it has none.
func TestEveryPickHoldsAcrossMachines(t *testing.T) {
	facts := loadCatalogFacts(t)
	primaryRunner := map[string]string{"Ollama": "ollama", "vLLM": "vllm", "llama.cpp": "llama-server"}
	for name, h := range sweepMachines() {
		t.Run(name, func(t *testing.T) {
			rep, err := Recommend(h, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Modalities) == 0 {
				t.Fatal("no recommendation at all")
			}
			usable := rep.Classification.UsableGPUMemoryGB
			primary, _, _ := strings.Cut(rep.Backends[0].Name, " (")
			text := FormatText(rep)
			for range 20 {
				if again := FormatText(rep); again != text {
					t.Fatalf("the text report changes between runs:\n%s\n%s", text, again)
				}
			}
			for _, m := range rep.Modalities {
				for _, p := range append([]ModelPick{*m.Top}, m.Alternates...) {
					for _, problem := range checkAgainstFacts(facts, p.ID, p.Licence, p.RunnerCommands, usable) {
						t.Errorf("%s: %s", m.Modality, problem)
					}
				}
				runner, note := primaryRunner[primary], ""
				switch m.Modality {
				case "images", "speech", "transcriptions", "videos":
					runner = "bridge"
				default:
					if m.Top.RunnerCommands[runner] == "" {
						note = fmt.Sprintf("      note: the catalog has no %s command for this model\n", rep.Backends[0].Name)
						runner = "ollama"
					}
				}
				want := fmt.Sprintf(", %s)\n      %s: %s\n%s", m.Top.Headroom, runner, m.Top.RunnerCommands[runner], note)
				_, section, _ := strings.Cut(text, "  - "+m.Modality+":")
				if !strings.Contains(section, want) || strings.Index(section, want) > strings.Index(section, "\n") {
					t.Errorf("%s: text report lacks%s\nin:\n%s", m.Modality, want, text)
				}
			}
		})
	}
}

// TestFormatTextCommandPerBackend spells out the line a producer reads on one computer per
// primary backend, the note a command carries, and the fixed fallbacks. Each case offers one
// model, so a refresh that changes the ranking leaves the test alone.
func TestFormatTextCommandPerBackend(t *testing.T) {
	const muse, qwen9b, flux = "aa-muse-glimmer-15-30b", "aa-qwen35-9b-vlm", "aa-flux-schnell"
	only := func(id string, commands map[string]string) *Catalog {
		cat, err := DefaultCatalog()
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(cat.Models, func(m ModelEntry) bool { return m.ID == id })
		if i < 0 {
			t.Fatalf("the catalog holds no %s", id)
		}
		m := cat.Models[i]
		if commands != nil {
			m.RunnerCommands = commands
		}
		cat.Models = []ModelEntry{m}
		return &cat
	}
	mac := proto.Hardware{Chip: "Apple M4 Pro", GPU: "Apple M4 Pro", MemoryGB: 48, OS: "macOS 15.7", Arch: "arm64"}
	cuda := proto.Hardware{MemoryGB: 64, GPU: "NVIDIA GeForce RTX 4090 (24 GB)", OS: "Ubuntu 24.04", Arch: "amd64"}
	pair := proto.Hardware{MemoryGB: 64, GPU: "2× NVIDIA GeForce RTX 3060 Ti (8 GB)", OS: "Ubuntu 24.04", Arch: "amd64"}
	radeon := proto.Hardware{MemoryGB: 64, GPU: "AMD Radeon RX 7900 XTX (24 GB)", OS: "Ubuntu 24.04", Arch: "amd64"}
	cases := []struct {
		name, modality string
		hw             proto.Hardware
		catalog        *Catalog
		want           string
	}{
		{"Ollama on a Mac", "chat", mac, only(muse, nil), "      ollama: ollama pull muse-glimmer-1.5:30b\n"},
		{"vLLM, with what the command needs", "chat", cuda, only(muse, nil), "      vllm: vllm serve meta-models/Muse-Glimmer-1.5-30B-NVFP4\n      note: needs a vLLM build newer than 0.35.0"},
		{"llama.cpp on a Radeon", "chat", radeon, only(muse, nil), "      llama-server: llama-server -hf unsloth/Muse-Glimmer-1.5-30B-GGUF:UD-Q4_K_XL --port 8080\n"},
		{"next backend when the primary has no command", "chat", pair, only(qwen9b, nil), "      ollama: ollama pull qwen3.5:9b\n      note: the catalog has no vLLM (CUDA) command for this model\n"},
		{"bridge where no media backend is listed", "images", radeon, only(flux, nil), "      bridge: Serve Comfy-Org/"},
		{
			"a runner this computer cannot use", "chat", radeon, only(muse, map[string]string{"mlx": "mlx_vlm.server --model a/b"}),
			"      note: the catalog has no command for this model on the backends above\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := Recommend(tc.hw, Options{Modality: tc.modality, Catalog: tc.catalog})
			if err != nil {
				t.Fatal(err)
			}
			text := FormatText(rep)
			if !strings.Contains(text, tc.want) {
				t.Errorf("text report lacks %q:\n%s", tc.want, text)
			}
			if strings.Contains(text, "mlx_vlm") {
				t.Errorf("text report names an MLX command:\n%s", text)
			}
		})
	}
}
