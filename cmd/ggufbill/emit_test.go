package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SuperMarioYL/ggufbill/internal/manifest"
)

// newTestPrompter builds a prompter over fully buffered input (answers "pasted"
// in one chunk) with output discarded, mirroring how a terminal paste delivers
// every line before the first question is answered.
func newTestPrompter(input string) *prompter {
	return &prompter{in: bufio.NewReader(strings.NewReader(input)), out: io.Discard}
}

// TestPrompterConsumesPastedLines guards the v0.1.0 defect where every prompt
// built a fresh bufio.Reader over stdin: a pasted multi-line answer was
// buffered by the first reader and discarded, so later questions silently fell
// back to their defaults. One shared reader must consume all lines in order.
func TestPrompterConsumesPastedLines(t *testing.T) {
	p := newTestPrompter("4096\nQ8_0\nops\n")
	if got := p.askInt64("Serving context length (tokens)", 8192); got != 4096 {
		t.Errorf("context = %d, want 4096 (first pasted line)", got)
	}
	if got := p.ask("KV cache dtype (e.g. Q8_0, f16)", "f16"); got != "Q8_0" {
		t.Errorf("kv = %q, want Q8_0 (second pasted line)", got)
	}
	if got := p.ask("Operator name", "operator"); got != "ops" {
		t.Errorf("operator = %q, want ops (third pasted line)", got)
	}
}

// TestPrompterDefaultsOnEmptyAndEOF keeps the fallback contract: an empty line
// accepts the shown default, an unparseable or non-positive number keeps the
// default, and exhausted input (EOF) also yields the default instead of
// blocking or returning garbage.
func TestPrompterDefaultsOnEmptyAndEOF(t *testing.T) {
	p := newTestPrompter("\nnot-a-number\n")
	if got := p.ask("KV cache dtype (e.g. Q8_0, f16)", "f16"); got != "f16" {
		t.Errorf("empty line = %q, want default f16", got)
	}
	if got := p.askInt64("Serving context length (tokens)", 4096); got != 4096 {
		t.Errorf("unparseable number = %d, want default 4096", got)
	}
	if got := p.ask("Operator name", "ops"); got != "ops" {
		t.Errorf("EOF = %q, want default ops", got)
	}
}

// TestEmitRefusesToOverwriteExistingSidecar guards the v0.4.0 fix: emit used to
// replace any existing sidecar with that run's flag defaults, silently
// destroying the operator-validated fields (extra flags, quirks, procurement
// ref, 等保 level) they had edited in place. The second emit must fail and leave
// the file untouched.
func TestEmitRefusesToOverwriteExistingSidecar(t *testing.T) {
	dir := t.TempDir()
	model := copyFixtureTo(t, dir, "qwen3-27b-q4_k_m.gguf")
	out := filepath.Join(dir, "custom.ggufbill.json")
	args := []string{model, "--context", "4096", "--kv", "Q8_0", "--operator", "ops-a",
		"--non-interactive", "--output", out}
	if err := runEmit(args); err != nil {
		t.Fatalf("first emit: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"tool_calling": false`, `"tool_calling": true`, 1)
	if edited == string(raw) {
		t.Fatalf("fixture sidecar has no tool_calling field to edit:\n%s", raw)
	}
	if err := os.WriteFile(out, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	second := []string{model, "--context", "8192", "--kv", "Q4_0", "--operator", "ops-b",
		"--non-interactive", "--output", out}
	err = runEmit(second)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v, want a refusal naming --force", err)
	}
	after, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != edited {
		t.Errorf("existing sidecar was modified despite the refusal:\n%s", after)
	}
}

// TestEmitForceOverwritesExistingSidecar keeps the escape hatch: --force
// restores the old overwrite behavior for deliberate re-emits.
func TestEmitForceOverwritesExistingSidecar(t *testing.T) {
	dir := t.TempDir()
	model := copyFixtureTo(t, dir, "qwen3-27b-q4_k_m.gguf")
	out := filepath.Join(dir, "custom.ggufbill.json")
	args := []string{model, "--context", "4096", "--kv", "Q8_0", "--operator", "ops-a",
		"--non-interactive", "--output", out}
	if err := runEmit(args); err != nil {
		t.Fatalf("first emit: %v", err)
	}
	forced := []string{model, "--context", "8192", "--kv", "Q4_0", "--operator", "ops-b",
		"--non-interactive", "--output", out, "--force"}
	if err := runEmit(forced); err != nil {
		t.Fatalf("forced emit: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"context_length": 8192`, `"kv_cache_dtype": "Q4_0"`, `"operator": "ops-b"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("forced emit did not rewrite %s:\n%s", want, raw)
		}
	}
}

// TestEmitTargetGPUsEmptyArray guards the v0.5.0 fix: with no --gpu flag the
// nil slice marshaled as "target_gpus": null, which the committed schema
// requires to be an array.
func TestEmitTargetGPUsEmptyArray(t *testing.T) {
	dir := t.TempDir()
	model := copyFixtureTo(t, dir, "qwen3-27b-q4_k_m.gguf")
	out := filepath.Join(dir, "no-gpu.ggufbill.json")
	if err := runEmit([]string{model, "--context", "4096", "--kv", "f16", "--operator", "ops",
		"--non-interactive", "--output", out}); err != nil {
		t.Fatalf("emit without --gpu: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"target_gpus": null`) {
		t.Fatalf("emit without --gpu wrote target_gpus: null:\n%s", raw)
	}
	if !strings.Contains(string(raw), `"target_gpus": []`) {
		t.Errorf("emit without --gpu did not write target_gpus: []:\n%s", raw)
	}
	m, err := manifest.Parse(raw)
	if err != nil {
		t.Fatalf("emitted manifest is schema-invalid: %v", err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("emitted manifest fails validation: %v", err)
	}

	outGPU := filepath.Join(dir, "gpu.ggufbill.json")
	if err := runEmit([]string{model, "--context", "4096", "--kv", "f16", "--operator", "ops",
		"--gpu", "RTX-3060-12GB", "--non-interactive", "--output", outGPU}); err != nil {
		t.Fatalf("emit with --gpu: %v", err)
	}
	rawGPU, err := os.ReadFile(outGPU)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawGPU), `"RTX-3060-12GB"`) {
		t.Errorf("emit with --gpu lost the GPU entry:\n%s", rawGPU)
	}
	if _, err := manifest.Parse(rawGPU); err != nil {
		t.Fatalf("emitted --gpu manifest is schema-invalid: %v", err)
	}
}

// TestFailedEmitWritePreservesExistingSidecar guards the v0.5.0 fix: emit
// wrote with os.WriteFile, so a partial write under --force truncated the
// operator's hand-edited sidecar and left invalid JSON. The atomic writer must
// leave the existing bytes untouched and remove its temp file.
func TestFailedEmitWritePreservesExistingSidecar(t *testing.T) {
	dir := t.TempDir()
	model := copyFixtureTo(t, dir, "qwen3-27b-q4_k_m.gguf")
	out := filepath.Join(dir, "custom.ggufbill.json")
	if err := runEmit([]string{model, "--context", "4096", "--kv", "f16", "--operator", "ops-a",
		"--non-interactive", "--output", out}); err != nil {
		t.Fatalf("first emit: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"tool_calling": false`, `"tool_calling": true`, 1)
	if err := os.WriteFile(out, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	err = writeFileAtomic(out, false, func(w io.Writer) error {
		if _, werr := w.Write([]byte(`{"partial": `)); werr != nil {
			return werr
		}
		return errors.New("simulated disk full")
	})
	if err == nil {
		t.Fatal("partial write: expected error, got nil")
	}
	after, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != edited {
		t.Errorf("existing sidecar changed after a failed write:\ngot:\n%s\nwant:\n%s", after, edited)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".ggufbill-") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}

	// A normal --force emit still replaces the sidecar with complete JSON.
	if err := runEmit([]string{model, "--context", "8192", "--kv", "Q4_0", "--operator", "ops-b",
		"--non-interactive", "--output", out, "--force"}); err != nil {
		t.Fatalf("forced emit after failed write: %v", err)
	}
	replaced, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manifest.Parse(replaced); err != nil {
		t.Errorf("forced emit left invalid JSON: %v\n%s", err, replaced)
	}
}

// TestEmitDevNullStdinIsNonInteractive guards the v0.5.0 fix: isStdinTTY only
// checked for a character device, so /dev/null was treated as interactive and
// emit accepted defaults for the never-provided required fields.
func TestEmitDevNullStdinIsNonInteractive(t *testing.T) {
	dir := t.TempDir()
	model := copyFixtureTo(t, dir, "qwen3-27b-q4_k_m.gguf")
	out := filepath.Join(dir, "out.ggufbill.json")
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()
	oldStdin := os.Stdin
	os.Stdin = devNull
	defer func() { os.Stdin = oldStdin }()

	err = runEmit([]string{model, "--output", out})
	if err == nil || !strings.Contains(err.Error(), "--context is required") {
		t.Fatalf("err = %v, want --context is required for /dev/null stdin", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Errorf("emit wrote %s despite the missing required flags", out)
	}
}
