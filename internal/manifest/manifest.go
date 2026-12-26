// Package manifest defines the GGUF deployment manifest — a JSON sidecar
// (`.ggufbill.json`) that travels with a `.gguf` and declares everything an
// operator needs to reproduce a llama.cpp deployment and pass a 等保
// (classified-protection) audit: model identity, runtime config, hardware
// target, known quirks, and audit provenance.
//
// The manifest is the product's new primitive — an SBOM-analogue for model
// deployment, not a wrapper over llama.cpp CLI flags. The Go struct is the
// single source of truth; schemas/manifest.v0.1.json is its reflection via
// invopop/jsonschema.
package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/invopop/jsonschema"
)

// SchemaURL is the canonical location of the manifest JSON Schema. Every
// written sidecar carries it in its "$schema" field so any reader can locate
// the spec without guessing the format.
const SchemaURL = "https://ggufbill.org/v0.1/manifest.schema.json"

// Version is the manifest format version emitted by this package.
const Version = "0.1"

// Manifest is the top-level deployment-manifest object.
type Manifest struct {
	SchemaRef       string   `json:"$schema" jsonschema:"description=Canonical JSON Schema location for this manifest format"`
	ManifestVersion string   `json:"manifest_version" jsonschema:"description=Manifest format version"`
	Model           Model    `json:"model" jsonschema:"description=Model identity read from the GGUF header"`
	Runtime         Runtime  `json:"runtime" jsonschema:"description=llama.cpp runtime configuration the operator validated"`
	Hardware        Hardware `json:"hardware" jsonschema:"description=Target GPU hardware the deployment was tuned for"`
	Quirks          Quirks   `json:"quirks" jsonschema:"description=Known behavioral quirks of this quant on this config"`
	Audit           Audit    `json:"audit" jsonschema:"description=等保 / procurement audit provenance"`
}

// Model holds the identity fields read directly from the GGUF header.
type Model struct {
	Name    string  `json:"name" jsonschema:"description=Model name from general.name"`
	Arch    string  `json:"arch" jsonschema:"description=Model architecture from general.architecture"`
	Quant   string  `json:"quant" jsonschema:"description=Quantization variant e.g. Q4_K_M"`
	ParamsB float64 `json:"params_b" jsonschema:"description=Parameter count in billions"`
	File    string  `json:"file" jsonschema:"description=Portable GGUF filename basename without directory"`
	SHA256  string  `json:"sha256" jsonschema:"description=SHA-256 of the whole .gguf file"`
}

// Runtime holds the llama.cpp serving configuration the operator validated.
type Runtime struct {
	Engine        string   `json:"engine" jsonschema:"description=Inference engine, e.g. llama.cpp"`
	EngineBuild   string   `json:"engine_build" jsonschema:"description=Engine build identifier e.g. b10181"`
	ContextLength int64    `json:"context_length" jsonschema:"description=Serving context length in tokens"`
	KVCacheDType  string   `json:"kv_cache_dtype" jsonschema:"description=KV cache dtype e.g. Q8_0 or f16"`
	GPULayers     int      `json:"gpu_layers" jsonschema:"description=Layers offloaded to GPU (-1 = all)"`
	ExtraFlags    []string `json:"extra_flags,omitempty" jsonschema:"description=Additional validated engine flags"`
}

// Hardware holds the target GPU hardware the deployment was tuned for.
type Hardware struct {
	MinVRAMGB  int      `json:"min_vram_gb" jsonschema:"description=Minimum VRAM per GPU in GB"`
	TargetGPUs []string `json:"target_gpus" jsonschema:"description=GPU models the config was validated on"`
	GPUCount   int      `json:"gpu_count" jsonschema:"description=Number of GPUs in the deployment"`
	Notes      string   `json:"notes,omitempty" jsonschema:"description=Free-form hardware notes"`
}

// Quirks captures known behavioral quirks of this quant on this config.
type Quirks struct {
	ToolCalling     bool     `json:"tool_calling" jsonschema:"description=Whether tool calling is reliable on this config"`
	KnownBreakages  []string `json:"known_breakages,omitempty" jsonschema:"description=Known failure modes on this quant/config"`
}

// Audit holds the 等保 / procurement audit provenance for the deployment.
type Audit struct {
	EmittedAt       time.Time `json:"emitted_at" jsonschema:"description=When the manifest was emitted (RFC3339)"`
	EmittedBy       string    `json:"emitted_by" jsonschema:"description=ggufbill version that emitted the manifest"`
	Operator        string    `json:"operator" jsonschema:"description=Operator accountable for this deployment"`
	ProcurementRef  string    `json:"procurement_ref,omitempty" jsonschema:"description=Procurement / asset reference for sign-off"`
	DengbaoLevel    string    `json:"等保_level,omitempty" jsonschema:"description=等保 (classified protection) level claimed for this deployment"`
}

// Schema returns the JSON Schema for the manifest, generated from the Go
// structs via invopop/jsonschema. It is the single source of truth for the
// committed schemas/manifest.v0.1.json and for runtime validation (m2).
func Schema() *jsonschema.Schema {
	r := new(jsonschema.Reflector)
	r.DoNotReference = true
	s := r.Reflect(&Manifest{})
	s.ID = jsonschema.ID(SchemaURL)
	s.Title = "GGUF Deployment Manifest"
	s.Description = "A portable sidecar (.ggufbill.json) that travels with a .gguf and declares the llama.cpp runtime, hardware target, known quirks, and 等保 audit provenance needed to reproduce and audit a deployment."
	return s
}

// JSON encodes the manifest as indented JSON with a trailing newline.
func (m *Manifest) JSON() ([]byte, error) {
	if m == nil {
		return nil, errors.New("manifest: nil")
	}
	if m.SchemaRef == "" {
		m.SchemaRef = SchemaURL
	}
	if m.ManifestVersion == "" {
		m.ManifestVersion = Version
	}
	if m.Hardware.TargetGPUs == nil {
		// The schema requires target_gpus to be an array; a nil slice would
		// marshal as JSON null. Normalize a copy so every emitted manifest is
		// schema-valid without mutating the caller's struct.
		cp := *m
		cp.Hardware.TargetGPUs = []string{}
		m = &cp
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// Parse decodes manifest JSON and enforces the manifest schema generated from
// the Go structs (Schema()): required fields must be present and unknown
// properties are rejected, rather than silently stripped by encoding/json.
func Parse(data []byte) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("manifest: unexpected trailing JSON data")
	}
	if err := validateSchemaValue(Schema(), raw, ""); err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// validateSchemaValue checks a decoded JSON value against the subset of JSON
// Schema that manifest.Schema() reflects: object properties, required keys,
// additionalProperties: false, arrays, and scalar types.
func validateSchemaValue(s *jsonschema.Schema, v any, path string) error {
	where := path
	if where == "" {
		where = "manifest"
	}
	if v == nil {
		return fmt.Errorf("manifest: %s must not be null", where)
	}
	switch s.Type {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("manifest: %s must be an object", where)
		}
		for _, req := range s.Required {
			if _, ok := obj[req]; !ok {
				return fmt.Errorf("manifest: %s is required", joinPath(path, req))
			}
		}
		for key := range obj {
			prop, ok := propertySchema(s, key)
			if !ok {
				if s.AdditionalProperties == jsonschema.FalseSchema {
					return fmt.Errorf("manifest: unknown field %s", joinPath(path, key))
				}
				continue
			}
			if err := validateSchemaValue(prop, obj[key], joinPath(path, key)); err != nil {
				return err
			}
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return fmt.Errorf("manifest: %s must be an array", where)
		}
		if s.Items != nil {
			for i, item := range arr {
				if err := validateSchemaValue(s.Items, item, fmt.Sprintf("%s[%d]", where, i)); err != nil {
					return err
				}
			}
		}
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Errorf("manifest: %s must be a string", where)
		}
	case "number":
		if _, ok := v.(json.Number); !ok {
			return fmt.Errorf("manifest: %s must be a number", where)
		}
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("manifest: %s must be an integer", where)
		}
		if _, err := strconv.ParseInt(n.String(), 10, 64); err != nil {
			return fmt.Errorf("manifest: %s must be an integer", where)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("manifest: %s must be a boolean", where)
		}
	}
	return nil
}

func propertySchema(s *jsonschema.Schema, key string) (*jsonschema.Schema, bool) {
	if s.Properties == nil {
		return nil, false
	}
	return s.Properties.Get(key)
}

func joinPath(path, field string) string {
	if path == "" {
		return field
	}
	return path + "." + field
}

// Validate performs a structural check that the manifest carries the fields a
// reader or auditor depends on. Parse enforces key presence and rejects unknown
// properties against Schema(); Validate covers the required values and their
// semantics (non-empty strings, digest shape, bare model filename, timestamps).
func (m *Manifest) Validate() error {
	if m == nil {
		return errors.New("manifest: nil")
	}
	if m.SchemaRef == "" {
		return errors.New("manifest: $schema is required")
	}
	if m.ManifestVersion == "" {
		return errors.New("manifest: manifest_version is required")
	}
	if m.Model.Name == "" || m.Model.Arch == "" || m.Model.Quant == "" ||
		m.Model.File == "" || m.Model.SHA256 == "" {
		return errors.New("manifest: model block incomplete (name, arch, quant, file, sha256 all required)")
	}
	// model.file is the name an operator looks for next to the sidecar;
	// inspect joins it to the manifest's directory, so a path would let a
	// received manifest point at a file outside that directory.
	if m.Model.File == "." || m.Model.File == ".." || strings.ContainsAny(m.Model.File, `/\`) {
		return errors.New("manifest: model.file must be a bare filename, not a path")
	}
	// Every consumer treats sha256 as the file's byte identity (inspect
	// re-computes it, audit prints it as the manifest fingerprint), so a
	// truncated or non-hex value must not pass as a digest.
	if !isSHA256Hex(m.Model.SHA256) {
		return errors.New("manifest: model.sha256 must be 64 lowercase hex characters")
	}
	if m.Runtime.Engine == "" {
		return errors.New("manifest: runtime.engine is required")
	}
	if m.Runtime.EngineBuild == "" {
		return errors.New("manifest: runtime.engine_build is required")
	}
	if m.Runtime.ContextLength <= 0 {
		return errors.New("manifest: runtime.context_length must be positive")
	}
	// Without an explicit KV cache dtype the synthesizer cannot tell f16 from
	// an undeclared value, so the required field must be present.
	if m.Runtime.KVCacheDType == "" {
		return errors.New("manifest: runtime.kv_cache_dtype is required")
	}
	if m.Audit.Operator == "" {
		return errors.New("manifest: audit.operator is required")
	}
	if m.Audit.EmittedBy == "" {
		return errors.New("manifest: audit.emitted_by is required")
	}
	if m.Audit.EmittedAt.IsZero() {
		return errors.New("manifest: audit.emitted_at is required")
	}
	return nil
}

// isSHA256Hex reports whether s is a lowercase hex sha256 digest as produced by
// hex.EncodeToString(sha256.Sum256(...)).
func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
