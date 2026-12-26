// Package llamacpp synthesizes the exact `llama-server` command line that
// reproduces a manifest's deployment on a fresh box.
//
// `ggufbill inspect` wires this: it reads a manifest, re-verifies the GGUF
// sha256 against the model file next to the sidecar, and prints the command
// produced here plus a deployment summary.
package llamacpp

import (
	"errors"
	"fmt"
	"strings"

	"github.com/SuperMarioYL/ggufbill/internal/manifest"
)

// Synthesize builds the exact `llama-server` invocation that reproduces the
// manifest's runtime configuration:
//
//	model.file       -> -m (modelPath: the path verified on disk by inspect,
//	                    POSIX single-quoted when it has unsafe characters)
//	context_length   -> -c
//	gpu_layers       -> -ngl (-1 = offload all layers)
//	kv_cache_dtype   -> -ctk <dtype> -ctv <dtype>, omitted for f16 (the
//	                    llama.cpp default) so the reproduced command stays
//	                    minimal; the field itself is required
//	extra_flags      -> appended verbatim (operator-validated at emit time)
func Synthesize(m *manifest.Manifest, modelPath string) (string, error) {
	if m == nil {
		return "", errors.New("llamacpp: nil manifest")
	}
	if modelPath == "" {
		return "", errors.New("llamacpp: model path is required")
	}
	dt := m.Runtime.KVCacheDType
	if dt == "" {
		// An undeclared dtype must not be silently treated as llama.cpp's f16
		// default; omit -ctk/-ctv only for an explicit f16.
		return "", errors.New("llamacpp: manifest runtime.kv_cache_dtype is required")
	}
	var b strings.Builder
	b.WriteString("llama-server")
	fmt.Fprintf(&b, " -m %s", shellQuote(modelPath))
	fmt.Fprintf(&b, " -c %d", m.Runtime.ContextLength)
	fmt.Fprintf(&b, " -ngl %d", m.Runtime.GPULayers)
	if !strings.EqualFold(dt, "f16") {
		fmt.Fprintf(&b, " -ctk %s -ctv %s", dt, dt)
	}
	for _, f := range m.Runtime.ExtraFlags {
		b.WriteString(" ")
		b.WriteString(f)
	}
	return b.String(), nil
}

// shellQuote renders one shell argument. Paths made only of safe characters
// stay unquoted so ordinary commands remain readable; anything else is POSIX
// single-quoted, so $, backticks, quotes, semicolons and whitespace in a
// filename cannot expand, split or inject into the printed command.
func shellQuote(s string) string {
	if isShellSafe(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isShellSafe(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("_./@%+:=,-", c) >= 0:
		default:
			return false
		}
	}
	return true
}
