package llamacpp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SuperMarioYL/ggufbill/internal/manifest"
)

func testManifest() *manifest.Manifest {
	return &manifest.Manifest{
		Model: manifest.Model{
			Name: "Qwen3-27B", Arch: "qwen2", Quant: "Q4_K_M", ParamsB: 27,
			File: "Qwen3-27B-Q4_K_M.gguf", SHA256: "0123456789abcdef",
		},
		Runtime: manifest.Runtime{
			Engine: "llama.cpp", EngineBuild: "b10181", ContextLength: 4096,
			KVCacheDType: "Q8_0", GPULayers: 99, ExtraFlags: []string{"--flash-attn"},
		},
	}
}

func TestSynthesize(t *testing.T) {
	cmd, err := Synthesize(testManifest(), "/models/Qwen3-27B-Q4_K_M.gguf")
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	want := "llama-server -m /models/Qwen3-27B-Q4_K_M.gguf -c 4096 -ngl 99 -ctk Q8_0 -ctv Q8_0 --flash-attn"
	if cmd != want {
		t.Errorf("cmd = %q, want %q", cmd, want)
	}
}

// TestSynthesizeF16OmitsKVFlags keeps the reproduced command minimal: f16 is
// the llama.cpp KV cache default, so no -ctk/-ctv flags are emitted for it.
func TestSynthesizeF16OmitsKVFlags(t *testing.T) {
	m := testManifest()
	m.Runtime.KVCacheDType = "f16"
	cmd, err := Synthesize(m, "/models/m.gguf")
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if strings.Contains(cmd, "-ctk") || strings.Contains(cmd, "-ctv") {
		t.Errorf("cmd = %q, want no -ctk/-ctv for f16", cmd)
	}
}

// TestSynthesizeRequiresKVCacheDType guards the v0.5.0 fix: an empty
// kv_cache_dtype used to omit -ctk/-ctv identically to f16, silently assuming
// llama.cpp's default for an undeclared setting.
func TestSynthesizeRequiresKVCacheDType(t *testing.T) {
	m := testManifest()
	m.Runtime.KVCacheDType = ""
	if _, err := Synthesize(m, "/models/m.gguf"); err == nil || !strings.Contains(err.Error(), "kv_cache_dtype") {
		t.Errorf("err = %v, want a kv_cache_dtype error", err)
	}
}

// TestSynthesizeQuotesSpacedModelPath keeps the invocation exact when the
// model path contains whitespace; the path is POSIX single-quoted.
func TestSynthesizeQuotesSpacedModelPath(t *testing.T) {
	cmd, err := Synthesize(testManifest(), "/models/My Models/m.gguf")
	if err != nil {
		t.Fatalf("Synthesize: %v", err)
	}
	if want := `-m '/models/My Models/m.gguf'`; !strings.Contains(cmd, want) {
		t.Errorf("cmd = %q, want the model path quoted as %q", cmd, want)
	}
}

// TestSynthesizeShellRoundTrip runs the printed command through /bin/sh with a
// stub llama-server and asserts the exact model path reaches -m as one argv
// element, with no command substitution or injected command executed. Guards
// the v0.5.0 fix: quoting was whitespace-gated and used Go strconv.Quote, which
// left $, backticks, quotes, semicolons and parentheses live to a POSIX shell.
func TestSynthesizeShellRoundTrip(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(dir, "argv.txt")
	marker := filepath.Join(dir, "INJECTED")
	stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + strings.ReplaceAll(argsFile, "'", `'\''`) + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, "llama-server"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}

	names := []string{
		"model(1).gguf",
		"$(id).gguf",
		"x;id.gguf",
		"my $m.gguf",
		"a'b.gguf",
		"model space.gguf",
		"plain.gguf",
		"$(touch " + marker + ").gguf",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			modelPath := filepath.Join(dir, name)
			cmd, err := Synthesize(testManifest(), modelPath)
			if err != nil {
				t.Fatalf("Synthesize: %v", err)
			}
			_ = os.Remove(argsFile)
			run := exec.Command("/bin/sh", "-c", cmd)
			run.Dir = dir
			run.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
			if out, err := run.CombinedOutput(); err != nil {
				t.Fatalf("sh -c %q: %v\n%s", cmd, err, out)
			}
			raw, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatalf("stub did not record argv: %v", err)
			}
			got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			want := []string{"-m", modelPath, "-c", "4096", "-ngl", "99", "-ctk", "Q8_0", "-ctv", "Q8_0", "--flash-attn"}
			if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
				t.Errorf("argv = %q, want %q (command: %s)", got, want, cmd)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Errorf("command injection executed touch %s: %s", marker, cmd)
			}
		})
	}
}

func TestSynthesizeRejectsNilManifestAndEmptyPath(t *testing.T) {
	if _, err := Synthesize(nil, "/models/m.gguf"); err == nil {
		t.Error("nil manifest: expected error, got nil")
	}
	if _, err := Synthesize(testManifest(), ""); err == nil {
		t.Error("empty model path: expected error, got nil")
	}
}
