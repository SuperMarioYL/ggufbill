package manifest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSchema(t *testing.T) {
	s := Schema()
	if s == nil {
		t.Fatal("Schema() = nil")
	}
	if string(s.ID) != SchemaURL {
		t.Errorf("ID = %q, want %q", s.ID, SchemaURL)
	}
	if s.Title != "GGUF Deployment Manifest" {
		t.Errorf("Title = %q", s.Title)
	}
	// The 等保_level property must round-trip through the schema.
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "\"等保_level\"") {
		t.Error("schema missing 等保_level property")
	}
	if !strings.Contains(string(out), "\"$schema\"") {
		t.Error("schema missing $schema property")
	}
}

// TestSchemaMatchesCommittedFile pins schemas/manifest.v0.1.json to the Go
// structs: the committed file must equal a fresh manifest.Schema() marshal
// byte-for-byte. The struct is the single source of truth — a manifest struct
// edit must regenerate the committed schema (or this test fails), and a
// hand-edit of the committed schema without a struct change fails too.
func TestSchemaMatchesCommittedFile(t *testing.T) {
	out, err := json.MarshalIndent(Schema(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, '\n')
	committed, err := os.ReadFile("../../schemas/manifest.v0.1.json")
	if err != nil {
		t.Fatalf("read committed schema: %v", err)
	}
	if string(out) != string(committed) {
		t.Error("schemas/manifest.v0.1.json does not match manifest.Schema() — regenerate the committed schema after changing the manifest structs")
	}
}

func TestManifestRoundTrip(t *testing.T) {
	src := &Manifest{
		SchemaRef:       SchemaURL,
		ManifestVersion: Version,
		Model: Model{
			Name: "Qwen3-27B", Arch: "qwen2", Quant: "Q4_K_M",
			ParamsB: 27, File: "qwen3-27b-q4_k_m.gguf",
			SHA256: "8c68c1bac72d868cd5f2946b6c8f1afd6bcbde38bbc63fe6bc12c788f110ad0a",
		},
		Runtime: Runtime{
			Engine: "llama.cpp", EngineBuild: "b10181",
			ContextLength: 32768, KVCacheDType: "Q8_0", GPULayers: -1,
		},
		Hardware: Hardware{MinVRAMGB: 16, TargetGPUs: []string{"RTX-3060-12GB"}, GPUCount: 1},
		Quirks:   Quirks{ToolCalling: true, KnownBreakages: []string{"none"}},
		Audit: Audit{
			EmittedBy: "ggufbill 0.1.0", Operator: "ops",
			ProcurementRef: "ref-1", DengbaoLevel: "等保三级",
		},
	}
	src.Audit.EmittedAt = time.Now().UTC()
	if err := src.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	data, err := src.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\"等保_level\": \"等保三级\"") {
		t.Errorf("JSON missing 等保_level:\n%s", data)
	}
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model.SHA256 != src.Model.SHA256 {
		t.Errorf("round-trip sha256 = %q", got.Model.SHA256)
	}
	if got.Audit.DengbaoLevel != "等保三级" {
		t.Errorf("round-trip 等保_level = %q", got.Audit.DengbaoLevel)
	}
}

func TestValidateRejectsIncomplete(t *testing.T) {
	cases := []struct {
		name string
		m    *Manifest
	}{
		{"empty model", &Manifest{ManifestVersion: Version, Runtime: Runtime{Engine: "llama.cpp", ContextLength: 1}, Audit: Audit{Operator: "o"}}},
		{"no engine", &Manifest{ManifestVersion: Version, Model: Model{Name: "n", Arch: "a", Quant: "q", File: "f", SHA256: "s"}, Runtime: Runtime{ContextLength: 1}, Audit: Audit{Operator: "o"}}},
		{"no operator", &Manifest{ManifestVersion: Version, Model: Model{Name: "n", Arch: "a", Quant: "q", File: "f", SHA256: "s"}, Runtime: Runtime{Engine: "llama.cpp", ContextLength: 1}}},
	}
	for _, c := range cases {
		if err := c.m.Validate(); err == nil {
			t.Errorf("%s: expected validation error, got nil", c.name)
		}
	}
	// A nil manifest must error explicitly.
	if err := (*Manifest)(nil).Validate(); err == nil {
		t.Error("nil manifest should fail validation")
	} else if !strings.Contains(err.Error(), "nil") {
		t.Errorf("nil manifest error should mention nil, got %q", err.Error())
	}
}

// validTestManifest returns a manifest that passes Validate, so a test can
// change exactly one field and observe the failure.
func validTestManifest() *Manifest {
	return &Manifest{
		SchemaRef:       SchemaURL,
		ManifestVersion: Version,
		Model: Model{Name: "Qwen3-27B", Arch: "qwen2", Quant: "Q4_K_M", ParamsB: 27,
			File:   "qwen3-27b-q4_k_m.gguf",
			SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		Runtime:  Runtime{Engine: "llama.cpp", EngineBuild: "b10181", ContextLength: 4096, KVCacheDType: "f16", GPULayers: -1},
		Hardware: Hardware{TargetGPUs: []string{}},
		Audit: Audit{Operator: "ops", EmittedBy: "ggufbill test",
			EmittedAt: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)},
	}
}

// TestValidateRejectsPathInModelFile guards the v0.4.0 fix: model.file is
// documented as a bare filename and emit writes filepath.Base, but Validate
// accepted separators and dot segments, which inspect then joined into a path
// outside the sidecar directory.
func TestValidateRejectsPathInModelFile(t *testing.T) {
	for _, file := range []string{"../../etc/passwd", "sub/model.gguf", `..\model.gguf`, ".", ".."} {
		m := validTestManifest()
		m.Model.File = file
		err := m.Validate()
		if err == nil || !strings.Contains(err.Error(), "model.file") {
			t.Errorf("file %q: err = %v, want a model.file error", file, err)
		}
	}
	m := validTestManifest()
	if err := m.Validate(); err != nil {
		t.Errorf("bare filename rejected: %v", err)
	}
}

// TestValidateRejectsMalformedSHA256 guards the v0.4.0 fix: any non-empty
// string passed as model.sha256, so a truncated or upper-case digest reached
// the audit fingerprint list as if it were the model's byte identity.
func TestValidateRejectsMalformedSHA256(t *testing.T) {
	for _, sha := range []string{
		"abc",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.Repeat("A", 64),
		strings.Repeat("z", 64),
	} {
		m := validTestManifest()
		m.Model.SHA256 = sha
		err := m.Validate()
		if err == nil || !strings.Contains(err.Error(), "model.sha256") {
			t.Errorf("sha256 %q: err = %v, want a model.sha256 error", sha, err)
		}
	}
	m := validTestManifest()
	if err := m.Validate(); err != nil {
		t.Errorf("valid digest rejected: %v", err)
	}
}

// TestJSONNormalizesTargetGPUs guards the v0.5.0 fix: a nil target_gpus slice
// marshaled as JSON null, which the committed schema rejects.
func TestJSONNormalizesTargetGPUs(t *testing.T) {
	m := validTestManifest()
	m.Hardware.TargetGPUs = nil
	data, err := m.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"target_gpus": []`) {
		t.Errorf("JSON = \n%s\nwant target_gpus as an empty array", data)
	}
	if _, err := Parse(data); err != nil {
		t.Errorf("normalized manifest fails schema validation: %v", err)
	}
}

// TestParseEnforcesSchema guards the v0.5.0 fix: Parse used json.Unmarshal and
// ignored unknown properties, and Validate never checked runtime.kv_cache_dtype,
// so a sidecar missing the dtype or carrying a mistyped audit key passed and
// rendered with stripped settings / blank audit cells.
func TestParseEnforcesSchema(t *testing.T) {
	base := validTestManifest()

	// A missing runtime.kv_cache_dtype is rejected by both Parse and Validate.
	data, err := base.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	runtime := doc["runtime"].(map[string]any)
	delete(runtime, "kv_cache_dtype")
	stripped, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(stripped); err == nil || !strings.Contains(err.Error(), "kv_cache_dtype") {
		t.Errorf("Parse missing kv_cache_dtype: err = %v, want a kv_cache_dtype error", err)
	}
	missing := validTestManifest()
	missing.Runtime.KVCacheDType = ""
	if err := missing.Validate(); err == nil || !strings.Contains(err.Error(), "kv_cache_dtype") {
		t.Errorf("Validate missing kv_cache_dtype: err = %v, want a kv_cache_dtype error", err)
	}

	// An unknown audit key is rejected instead of being silently dropped.
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["audit"].(map[string]any)["dengbao_level"] = "三级"
	unknown, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(unknown); err == nil || !strings.Contains(err.Error(), "dengbao_level") {
		t.Errorf("Parse unknown audit key: err = %v, want an unknown-field error", err)
	}
}

// TestCommittedExampleValidates keeps the shipped example manifest in the
// schema contract exercised by inspect and audit.
func TestCommittedExampleValidates(t *testing.T) {
	data, err := os.ReadFile("../../examples/Qwen3-27B-Q4_K_M.ggufbill.json")
	if err != nil {
		t.Fatalf("read example: %v", err)
	}
	m, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse example: %v", err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate example: %v", err)
	}
}
