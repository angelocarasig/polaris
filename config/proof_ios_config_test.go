package config

import (
	"strings"
	"testing"
)

func TestProofIOSAbsentIsNil(t *testing.T) {
	if DefaultConfig().Proof.IOS != nil {
		t.Fatal("DefaultConfig().Proof.IOS != nil, want nil")
	}
	for _, payload := range []string{"mode = \"auto\"\n", "[proof]\n"} {
		cfg, err := Parse([]byte(payload))
		if err != nil {
			t.Fatalf("Parse(%q): %v", payload, err)
		}
		if cfg.Proof.IOS != nil {
			t.Fatalf("Parse(%q).Proof.IOS = %#v, want nil", payload, cfg.Proof.IOS)
		}
	}
}

func TestProofIOSParse(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    IOSProofConfig
	}{
		{
			name: "workspace with defaults",
			payload: `
[proof.ios]
workspace = " App.xcworkspace "
scheme = " App "
`,
			want: IOSProofConfig{Workspace: "App.xcworkspace", Scheme: "App", GoldenSimulator: "Golden", Signing: "adhoc", Simulators: 2},
		},
		{
			name: "project with every field",
			payload: `
[proof.ios]
project = "ios/App.xcodeproj"
scheme = "App"
bundle_id = "com.example.app"
golden_simulator = "iPhone 17 Golden"
signing = " None "
simulators = 3
`,
			want: IOSProofConfig{
				Project:         "ios/App.xcodeproj",
				Scheme:          "App",
				BundleID:        "com.example.app",
				GoldenSimulator: "iPhone 17 Golden",
				Signing:         "none",
				Simulators:      3,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, diagnostics, err := parseWithDiagnostics([]byte(tt.payload))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if cfg.Proof.IOS == nil {
				t.Fatal("Proof.IOS = nil, want the parsed section")
			}
			if *cfg.Proof.IOS != tt.want {
				t.Fatalf("Proof.IOS = %#v, want %#v", *cfg.Proof.IOS, tt.want)
			}
			if len(diagnostics) != 0 {
				t.Fatalf("unexpected diagnostics: %#v", diagnostics)
			}
		})
	}
}

// TestProofIOSInvalidWarnsAndDrops checks that an unusable [proof.ios] is a
// warning, not a parse error, so the project still starts without iOS proof.
func TestProofIOSInvalidWarnsAndDrops(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantMsg string
	}{
		{"empty section", "[proof.ios]\n", "set workspace or project"},
		{"blank workspace", "[proof.ios]\nworkspace = \" \"\nscheme = \"App\"\n", "set workspace or project"},
		{"both workspace and project", "[proof.ios]\nworkspace = \"A.xcworkspace\"\nproject = \"A.xcodeproj\"\nscheme = \"App\"\n", "only one of workspace and project"},
		{"missing scheme", "[proof.ios]\nproject = \"A.xcodeproj\"\n", "scheme is required"},
		// Polaris deletes polaris-* simulators that hold no lease.
		{"golden named like a clone", "[proof.ios]\nproject = \"A.xcodeproj\"\nscheme = \"App\"\ngolden_simulator = \"polaris-golden\"\n", "golden_simulator \"polaris-golden\" starts with polaris-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, diagnostics, err := parseWithDiagnostics([]byte(tt.payload))
			if err != nil {
				t.Fatalf("parse: %v, want a warning instead", err)
			}
			if cfg.Proof.IOS != nil {
				t.Fatalf("Proof.IOS = %#v, want nil", cfg.Proof.IOS)
			}
			if len(diagnostics) != 1 {
				t.Fatalf("diagnostics = %#v, want exactly one", diagnostics)
			}
			d := diagnostics[0]
			if d.FieldPath != "proof.ios" || d.Code != DiagnosticCodeProofIOSInvalid ||
				d.Severity != DiagnosticSeverityWarning || !strings.Contains(d.Message, tt.wantMsg) {
				t.Fatalf("diagnostic = %#v, want a proof.ios warning containing %q", d, tt.wantMsg)
			}
			if result := Validate(cfg); !result.CanSpawn() {
				t.Fatalf("Validate fatals = %#v, want none", result.Fatals())
			}
		})
	}
}

func TestProofIOSBlankGoldenNormalized(t *testing.T) {
	payload := "[proof.ios]\nproject = \"A.xcodeproj\"\nscheme = \"App\"\ngolden_simulator = \"\"\n"
	cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Proof.IOS.GoldenSimulator != "Golden" {
		t.Fatalf("GoldenSimulator = %q, want Golden", cfg.Proof.IOS.GoldenSimulator)
	}
	if len(diagnostics) != 1 || diagnostics[0].FieldPath != "proof.ios.golden_simulator" ||
		diagnostics[0].Code != DiagnosticCodeConfigValueNormalized {
		t.Fatalf("diagnostics = %#v, want one normalized proof.ios.golden_simulator", diagnostics)
	}
}

// TestProofIOSSigningNormalized checks that a blank or unknown signing value
// falls back to adhoc with a warning.
func TestProofIOSSigningNormalized(t *testing.T) {
	for _, value := range []string{"", "manual"} {
		t.Run(value, func(t *testing.T) {
			payload := "[proof.ios]\nproject = \"A.xcodeproj\"\nscheme = \"App\"\nsigning = \"" + value + "\"\n"
			cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if cfg.Proof.IOS.Signing != IOSSigningAdhoc {
				t.Fatalf("Signing = %q, want %q", cfg.Proof.IOS.Signing, IOSSigningAdhoc)
			}
			if len(diagnostics) != 1 || diagnostics[0].FieldPath != "proof.ios.signing" ||
				diagnostics[0].Code != DiagnosticCodeConfigValueNormalized {
				t.Fatalf("diagnostics = %#v, want one normalized proof.ios.signing", diagnostics)
			}
		})
	}
}

// TestProofIOSSimulatorsBelowOneNormalized falls back to 2 simulators with a
// warning: with none, every lease would wait forever.
func TestProofIOSSimulatorsBelowOneNormalized(t *testing.T) {
	for _, value := range []string{"0", "-1"} {
		t.Run(value, func(t *testing.T) {
			payload := "[proof.ios]\nproject = \"A.xcodeproj\"\nscheme = \"App\"\nsimulators = " + value + "\n"
			cfg, diagnostics, err := parseWithDiagnostics([]byte(payload))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if cfg.Proof.IOS.Simulators != 2 {
				t.Fatalf("Simulators = %d, want 2", cfg.Proof.IOS.Simulators)
			}
			if len(diagnostics) != 1 || diagnostics[0].FieldPath != "proof.ios.simulators" ||
				diagnostics[0].Code != DiagnosticCodeConfigValueNormalized {
				t.Fatalf("diagnostics = %#v, want one normalized proof.ios.simulators", diagnostics)
			}
		})
	}
}

func TestProofIOSUnknownFieldWarns(t *testing.T) {
	payload := "[proof.ios]\nproject = \"A.xcodeproj\"\nscheme = \"App\"\nflows = \"x\"\n"
	_, diagnostics, err := parseWithDiagnostics([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, d := range diagnostics {
		if d.FieldPath == "proof.ios.flows" && d.Code == DiagnosticCodeConfigFieldUnknown {
			return
		}
	}
	t.Fatalf("expected unknown-field warning for proof.ios.flows, got %#v", diagnostics)
}
