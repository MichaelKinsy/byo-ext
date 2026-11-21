package config

import (
	"testing"

	"github.com/kagent-dev/kagent/go/pkg/tracing"
)

// Verifies that kagent v1.0.1's OTEL content-capture constant and RuntimeTelemetry.WithEnvironment
// override semantics (NO_CONTENT / SPAN_ONLY) work with compiled PiG telemetry configs.
func TestRuntimeTelemetryCaptureOverrideV101(t *testing.T) {
	if tracing.CaptureContentDisabled != "NO_CONTENT" {
		t.Fatalf("CaptureContentDisabled = %q, want NO_CONTENT (kagent v1.0.1)", tracing.CaptureContentDisabled)
	}
	raw := []byte(`{"agent":{"name":"pig","model":{"model":"gpt-5-mini","openai":{}}},"runtime":{"control_plane_url":"http://ctl:8083","telemetry":{"capture_content":true}}}`)
	lookup := func(name string) (string, bool) {
		if name == "OPENAI_API_KEY" {
			return CredentialPlaceholder, true
		}
		return "", false
	}
	compiled, err := Parse(raw, lookup, Options{})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !compiled.Telemetry.CaptureContent {
		t.Fatalf("compiled CaptureContent = false, want true")
	}
	disabled := compiled.Telemetry.WithEnvironment([]string{"OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT=NO_CONTENT"})
	if disabled.CaptureContent {
		t.Fatalf("CaptureContent stayed true after NO_CONTENT override")
	}
	enabled := tracing.RuntimeTelemetry{}.WithEnvironment([]string{"OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT=SPAN_ONLY"})
	if !enabled.CaptureContent {
		t.Fatalf("CaptureContent stayed false after SPAN_ONLY override")
	}
}
