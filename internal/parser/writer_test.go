package parser

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/indaco/sley/internal/core"
)

func TestWriter_WriteJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		content     string
		field       string
		newVersion  string
		wantVersion string
		wantErr     bool
	}{
		{
			name:        "simple version",
			content:     `{"version": "1.0.0"}`,
			field:       "version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:        "nested field",
			content:     `{"package": {"version": "1.0.0"}}`,
			field:       "package.version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:        "preserves other fields",
			content:     `{"name": "test", "version": "1.0.0"}`,
			field:       "version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:       "empty field",
			content:    `{"version": "1.0.0"}`,
			field:      "",
			newVersion: "2.0.0",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/test.json", []byte(tt.content))

			writer := NewWriter(fs)
			err := writer.Write(context.Background(), FileConfig{
				Path:   "/test.json",
				Format: FormatJSON,
				Field:  tt.field,
			}, tt.newVersion)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify the version was written
			reader := NewReader(fs)
			result, err := reader.Read(context.Background(), FileConfig{
				Path:   "/test.json",
				Format: FormatJSON,
				Field:  tt.field,
			})
			if err != nil {
				t.Fatalf("failed to read back: %v", err)
			}

			if result.Version != tt.wantVersion {
				t.Errorf("got version %q, want %q", result.Version, tt.wantVersion)
			}
		})
	}
}

func TestWriter_WriteYAML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		content     string
		field       string
		newVersion  string
		wantVersion string
		wantErr     bool
	}{
		{
			name:        "simple version",
			content:     "version: 1.0.0\n",
			field:       "version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:        "nested field",
			content:     "app:\n  version: 1.0.0\n",
			field:       "app.version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:       "empty field",
			content:    "version: 1.0.0\n",
			field:      "",
			newVersion: "2.0.0",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/test.yaml", []byte(tt.content))

			writer := NewWriter(fs)
			err := writer.Write(context.Background(), FileConfig{
				Path:   "/test.yaml",
				Format: FormatYAML,
				Field:  tt.field,
			}, tt.newVersion)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify the version was written
			reader := NewReader(fs)
			result, err := reader.Read(context.Background(), FileConfig{
				Path:   "/test.yaml",
				Format: FormatYAML,
				Field:  tt.field,
			})
			if err != nil {
				t.Fatalf("failed to read back: %v", err)
			}

			if result.Version != tt.wantVersion {
				t.Errorf("got version %q, want %q", result.Version, tt.wantVersion)
			}
		})
	}
}

func TestWriter_WriteTOML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		content     string
		field       string
		newVersion  string
		wantVersion string
		wantErr     bool
	}{
		{
			name:        "cargo style",
			content:     "[package]\nname = \"test\"\nversion = \"1.0.0\"\n",
			field:       "package.version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:        "pyproject style",
			content:     "[project]\nname = \"test\"\nversion = \"1.0.0\"\n",
			field:       "project.version",
			newVersion:  "2.0.0",
			wantVersion: "2.0.0",
		},
		{
			name:       "empty field",
			content:    "[package]\nversion = \"1.0.0\"\n",
			field:      "",
			newVersion: "2.0.0",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/test.toml", []byte(tt.content))

			writer := NewWriter(fs)
			err := writer.Write(context.Background(), FileConfig{
				Path:   "/test.toml",
				Format: FormatTOML,
				Field:  tt.field,
			}, tt.newVersion)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify the version was written
			reader := NewReader(fs)
			result, err := reader.Read(context.Background(), FileConfig{
				Path:   "/test.toml",
				Format: FormatTOML,
				Field:  tt.field,
			})
			if err != nil {
				t.Fatalf("failed to read back: %v", err)
			}

			if result.Version != tt.wantVersion {
				t.Errorf("got version %q, want %q", result.Version, tt.wantVersion)
			}
		})
	}
}

func TestWriter_WriteRaw(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		newVersion string
		wantSuffix string
	}{
		{
			name:       "simple version",
			newVersion: "1.2.3",
			wantSuffix: "1.2.3\n",
		},
		{
			name:       "with prefix",
			newVersion: "v1.2.3",
			wantSuffix: "v1.2.3\n",
		},
		{
			name:       "already has newline",
			newVersion: "1.2.3\n",
			wantSuffix: "1.2.3\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/VERSION", []byte("0.0.0"))

			writer := NewWriter(fs)
			err := writer.Write(context.Background(), FileConfig{
				Path:   "/VERSION",
				Format: FormatRaw,
			}, tt.newVersion)

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Read back the raw content
			data, ok := fs.GetFile("/VERSION")
			if !ok {
				t.Fatal("file not found after write")
			}

			if string(data) != tt.wantSuffix {
				t.Errorf("got content %q, want %q", string(data), tt.wantSuffix)
			}
		})
	}
}

func TestWriter_WriteRegex(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		content     string
		pattern     string
		newVersion  string
		wantContain string
		wantErr     bool
	}{
		{
			name:        "go version constant",
			content:     `const Version = "1.0.0"`,
			pattern:     `Version\s*=\s*"([^"]+)"`,
			newVersion:  "2.0.0",
			wantContain: `"2.0.0"`,
		},
		{
			name:        "python version",
			content:     `__version__ = '1.0.0'`,
			pattern:     `__version__\s*=\s*'([^']+)'`,
			newVersion:  "2.0.0",
			wantContain: `'2.0.0'`,
		},
		{
			name:       "no match",
			content:    `const Name = "test"`,
			pattern:    `Version\s*=\s*"([^"]+)"`,
			newVersion: "2.0.0",
			wantErr:    true,
		},
		{
			name:       "invalid pattern",
			content:    `Version = "1.0.0"`,
			pattern:    `[invalid`,
			newVersion: "2.0.0",
			wantErr:    true,
		},
		{
			name:       "empty pattern",
			content:    `Version = "1.0.0"`,
			pattern:    "",
			newVersion: "2.0.0",
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/test.go", []byte(tt.content))

			writer := NewWriter(fs)
			err := writer.Write(context.Background(), FileConfig{
				Path:    "/test.go",
				Format:  FormatRegex,
				Pattern: tt.pattern,
			}, tt.newVersion)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify the content contains the new version
			data, ok := fs.GetFile("/test.go")
			if !ok {
				t.Fatal("file not found after write")
			}

			if !strings.Contains(string(data), tt.wantContain) {
				t.Errorf("content %q does not contain %q", string(data), tt.wantContain)
			}
		})
	}
}

func TestWriter_FileNotFound(t *testing.T) {
	t.Parallel()
	fs := core.NewMockFileSystem()
	writer := NewWriter(fs)

	err := writer.Write(context.Background(), FileConfig{
		Path:   "/nonexistent.json",
		Format: FormatJSON,
		Field:  "version",
	}, "1.0.0")

	if err == nil {
		t.Error("expected error for nonexistent file, got nil")
	}
}

func TestWriter_EmptyPath(t *testing.T) {
	t.Parallel()
	fs := core.NewMockFileSystem()
	writer := NewWriter(fs)

	err := writer.Write(context.Background(), FileConfig{
		Path:   "",
		Format: FormatJSON,
		Field:  "version",
	}, "1.0.0")

	if err == nil {
		t.Error("expected error for empty path, got nil")
	}
}

func TestWriter_InvalidFormat(t *testing.T) {
	t.Parallel()
	fs := core.NewMockFileSystem()
	fs.SetFile("/test", []byte("1.0.0"))
	writer := NewWriter(fs)

	err := writer.Write(context.Background(), FileConfig{
		Path:   "/test",
		Format: Format("invalid"),
	}, "2.0.0")

	if err == nil {
		t.Error("expected error for invalid format, got nil")
	}
}

func TestWriter_Exists(t *testing.T) {
	t.Parallel()
	fs := core.NewMockFileSystem()
	fs.SetFile("/exists.json", []byte(`{}`))

	writer := NewWriter(fs)

	if !writer.Exists(context.Background(), "/exists.json") {
		t.Error("expected Exists to return true for existing file")
	}

	if writer.Exists(context.Background(), "/nonexistent.json") {
		t.Error("expected Exists to return false for nonexistent file")
	}
}

func TestReadWriter(t *testing.T) {
	t.Parallel()
	fs := core.NewMockFileSystem()
	fs.SetFile("/package.json", []byte(`{"version": "1.0.0"}`))

	rw := NewReadWriter(fs)

	// Test read
	version, err := rw.ReadVersion(context.Background(), FileConfig{
		Path:   "/package.json",
		Format: FormatJSON,
		Field:  "version",
	})
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if version != "1.0.0" {
		t.Errorf("got version %q, want %q", version, "1.0.0")
	}

	// Test write
	err = rw.Write(context.Background(), FileConfig{
		Path:   "/package.json",
		Format: FormatJSON,
		Field:  "version",
	}, "2.0.0")
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}

	// Verify
	version, err = rw.ReadVersion(context.Background(), FileConfig{
		Path:   "/package.json",
		Format: FormatJSON,
		Field:  "version",
	})
	if err != nil {
		t.Fatalf("read after write failed: %v", err)
	}
	if version != "2.0.0" {
		t.Errorf("got version %q, want %q", version, "2.0.0")
	}
}

func TestWriter_ContextCancellation(t *testing.T) {
	t.Parallel()
	fs := core.NewMockFileSystem()
	fs.SetFile("/test.json", []byte(`{"version": "1.0.0"}`))

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	writer := NewWriter(fs)
	err := writer.Write(ctx, FileConfig{
		Path:   "/test.json",
		Format: FormatJSON,
		Field:  "version",
	}, "2.0.0")

	if err == nil {
		t.Error("expected error for canceled context, got nil")
	}
}

func TestSetNestedValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		initial map[string]any
		field   string
		value   string
		wantErr bool
	}{
		{
			name:    "create nested path",
			initial: map[string]any{},
			field:   "a.b.c",
			value:   "test",
		},
		{
			name:    "update existing",
			initial: map[string]any{"version": "1.0.0"},
			field:   "version",
			value:   "2.0.0",
		},
		{
			name:    "empty field",
			initial: map[string]any{},
			field:   "",
			value:   "test",
			wantErr: true,
		},
		{
			name:    "conflict with non-object",
			initial: map[string]any{"a": "string"},
			field:   "a.b",
			value:   "test",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := setNestedValue(tt.initial, tt.field, tt.value)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			// Verify the value was set
			got, err := getNestedValue(tt.initial, tt.field)
			if err != nil {
				t.Fatalf("failed to get value: %v", err)
			}

			if got != tt.value {
				t.Errorf("got %v, want %v", got, tt.value)
			}
		})
	}
}

func TestWriter_WriteJSON_InvalidFileIsUnchanged(t *testing.T) {
	t.Parallel()
	const obj = `{"version": "1.0.0"}` + "\n"
	tests := []struct {
		name    string
		content string
	}{
		{name: "empty file", content: ""},
		{name: "only spaces", content: "  \n\t\n"},
		{name: "damaged start", content: "{bad\n"},
		{name: "conflict markers around the object", content: "<<<<<<< a\n" + obj + "=======\n" + obj + ">>>>>>> b\n"},
		{name: "conflict markers in the object", content: "{\n<<<<<<< a\n\"version\": \"1.0.0\"\n=======\n\"version\": \"1.0.1\"\n>>>>>>> b\n}\n"},
		{name: "byte order mark", content: "\ufeff" + obj},
		{name: "comment before the object", content: "// app\n" + obj},
		{name: "comment in the object", content: "{\n// app\n\"version\": \"1.0.0\"\n}\n"},
		{name: "trailing comma", content: `{"version": "1.0.0",}`},
		{name: "missing closing brace", content: `{"version": "1.0.0"`},
		{name: "two objects", content: obj + obj},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/package.json", []byte(tt.content))

			cfg := FileConfig{Path: "/package.json", Format: FormatJSON, Field: "version"}
			err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0")

			wantErr := `failed to parse JSON in "/package.json"`
			if err == nil || !strings.Contains(err.Error(), wantErr) {
				t.Errorf("Write(): got error %v, want %q", err, wantErr)
			}
			got, ok := fs.GetFile("/package.json")
			if !ok || string(got) != tt.content {
				t.Errorf("file: got %q, want %q", got, tt.content)
			}
		})
	}
}

func TestWriter_WriteJSON_KeepsValidFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		field   string
		want    string
	}{
		{
			name:    "key order and tabs",
			content: "{\n\t\"z\": 1,\n\t\"version\": \"1.0.0\",\n\t\"a\": 2\n}\n",
			field:   "version",
			want:    "{\n\t\"z\": 1,\n\t\"version\": \"2.0.0\",\n\t\"a\": 2\n}\n",
		},
		{
			name:    "top-level array",
			content: `[{"version": "1.0.0"}]` + "\n",
			field:   "0.version",
			want:    `[{"version": "2.0.0"}]` + "\n",
		},
		{
			name:    "array element",
			content: `{"pkgs": [{"version": "1.0.0"}]}` + "\n",
			field:   "pkgs.0.version",
			want:    `{"pkgs": [{"version": "2.0.0"}]}` + "\n",
		},
		{
			name:    "number out of float range",
			content: `{"version": "1.0.0", "n": 1e999}` + "\n",
			field:   "version",
			want:    `{"version": "2.0.0", "n": 1e999}` + "\n",
		},
		{
			name:    "empty key",
			content: `{"packages": {"": {"version": "1.0.0"}}}` + "\n",
			field:   "packages..version",
			want:    `{"packages": {"": {"version": "2.0.0"}}}` + "\n",
		},
		{
			name:    "escaped dot",
			content: `{"a.b": {"version": "1.0.0"}}` + "\n",
			field:   `a\.b.version`,
			want:    `{"a.b": {"version": "2.0.0"}}` + "\n",
		},
		{
			name:    "every array element",
			content: `{"p": [{"v": "1.0.0"}, {"v": "1.0.0"}]}` + "\n",
			field:   "p.#.v",
			want:    `{"p": [{"v": "2.0.0"}, {"v": "2.0.0"}]}` + "\n",
		},
		{
			name:    "appended array element",
			content: `{"v": ["1.0.0"]}` + "\n",
			field:   "v.-1",
			want:    `{"v": ["1.0.0","2.0.0"]}` + "\n",
		},
		{
			name:    "null target",
			content: `{"version": null}` + "\n",
			field:   "version",
			want:    `{"version": "2.0.0"}` + "\n",
		},
		{
			name:    "version is already current",
			content: `{"version": "2.0.0"}` + "\n",
			field:   "version",
			want:    `{"version": "2.0.0"}` + "\n",
		},
		{
			name:    "missing field",
			content: `{"name": "app"}` + "\n",
			field:   "version",
			want:    `{"name": "app","version":"2.0.0"}` + "\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/package.json", []byte(tt.content))

			cfg := FileConfig{Path: "/package.json", Format: FormatJSON, Field: tt.field}
			if err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0"); err != nil {
				t.Fatalf("Write(): got error %v, want nil", err)
			}
			got, _ := fs.GetFile("/package.json")
			if string(got) != tt.want {
				t.Errorf("file: got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWriter_WriteJSON_FieldDoesNotFit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		field   string
	}{
		{name: "string root", content: `"1.2.0"`, field: "version"},
		{name: "number root", content: `42`, field: "version"},
		{name: "boolean root", content: `true`, field: "version"},
		{name: "null root", content: `null`, field: "version"},
		{name: "string parent", content: `{"package": "app"}`, field: "package.version"},
		{name: "null parent", content: `{"package": null}`, field: "package.version"},
		{name: "scalar array element", content: `{"pkgs": ["app"]}`, field: "pkgs.0.version"},
		{name: "object target", content: `{"version": {"major": 1}}`, field: "version"},
		{name: "array target", content: `{"version": [1, 2]}`, field: "version"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/package.json", []byte(tt.content))

			cfg := FileConfig{Path: "/package.json", Format: FormatJSON, Field: tt.field}
			err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0")

			if err == nil || !strings.Contains(err.Error(), "does not fit") {
				t.Errorf("Write(): got error %v, want a field that does not fit", err)
			}
			if got, _ := fs.GetFile("/package.json"); string(got) != tt.content {
				t.Errorf("file: got %q, want %q", got, tt.content)
			}
		})
	}
}

func TestWriter_WriteJSON_VersionNotVisible(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		field   string
	}{
		{name: "duplicate key", content: `{"version": "1.0.0", "version": "1.0.0"}`, field: "version"},
		{name: "duplicate parent", content: `{"a": {"version": "1.0.0"}, "a": {"x": 1}}`, field: "a.version"},
		{name: "query with no match", content: `{"p": []}`, field: "p.#.v"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/package.json", []byte(tt.content))

			cfg := FileConfig{Path: "/package.json", Format: FormatJSON, Field: tt.field}
			err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0")

			if err == nil || !strings.Contains(err.Error(), "does not give the new version") {
				t.Errorf("Write(): got error %v, want a version that readers do not see", err)
			}
			if got, _ := fs.GetFile("/package.json"); string(got) != tt.content {
				t.Errorf("file: got %q, want %q", got, tt.content)
			}
		})
	}
}

func TestWriter_Check(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		format  Format
		field   string
		content string
		wantErr string
	}{
		{name: "valid JSON", format: FormatJSON, field: "version", content: `{"version": "1.0.0"}`},
		{name: "invalid JSON", format: FormatJSON, field: "version", content: "{bad", wantErr: "failed to parse JSON"},
		{name: "wrong shape", format: FormatJSON, field: "version", content: `42`, wantErr: "does not fit"},
		{name: "duplicate key", format: FormatJSON, field: "version", content: `{"version":"1","version":"1"}`, wantErr: "does not give the new version"},
		{name: "no field", format: FormatJSON, content: `{}`, wantErr: "field is required"},
		{name: "missing file", format: FormatJSON, field: "version", wantErr: "failed to read file"},
		{name: "valid YAML", format: FormatYAML, field: "version", content: "version: 1.0.0\n"},
		{name: "invalid YAML", format: FormatYAML, field: "version", content: "a: [\n", wantErr: "failed to parse YAML"},
		{name: "no YAML field", format: FormatYAML, content: "{}\n", wantErr: "field is required"},
		{name: "missing YAML file", format: FormatYAML, field: "version", wantErr: "failed to read file"},
		{name: "other format", format: FormatTOML, field: "version", content: ": bad"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			if tt.content != "" {
				fs.SetFile("/f", []byte(tt.content))
			}

			err := NewWriter(fs).Check(t.Context(), FileConfig{Path: "/f", Format: tt.format, Field: tt.field})

			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("Check(): got error %v, want nil", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("Check(): got error %v, want %q", err, tt.wantErr)
			}
			if got, _ := fs.GetFile("/f"); string(got) != tt.content {
				t.Errorf("file: got %q, want %q", got, tt.content)
			}
		})
	}
}

func TestWriter_WriteJSON_PathNotAccepted(t *testing.T) {
	t.Parallel()
	const content = `{"pkgs": []}`
	fs := core.NewMockFileSystem()
	fs.SetFile("/package.json", []byte(content))

	cfg := FileConfig{Path: "/package.json", Format: FormatJSON, Field: "pkgs.name"}
	err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0")

	if err == nil || !strings.Contains(err.Error(), "failed to set version") {
		t.Errorf("Write(): got error %v, want a rejected path", err)
	}
	if got, _ := fs.GetFile("/package.json"); string(got) != content {
		t.Errorf("file: got %q, want %q", got, content)
	}
}

func TestWriter_WriteJSON_FileWithProbeText(t *testing.T) {
	t.Parallel()
	const content = `{"version":"1.0.0","version":"1.0.0","x":"sley-version-probe"}`
	fs := core.NewMockFileSystem()
	fs.SetFile("/package.json", []byte(content))

	cfg := FileConfig{Path: "/package.json", Format: FormatJSON, Field: "version"}
	err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0")

	if err == nil || !strings.Contains(err.Error(), "reserved text") {
		t.Errorf("Write(): got error %v, want the reserved text refused", err)
	}
	if got, _ := fs.GetFile("/package.json"); string(got) != content {
		t.Errorf("file: got %q, want %q", got, content)
	}
}

func TestWriter_WriteYAML_EmptyDocumentIsUnchanged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		field   string
	}{
		{name: "empty file", content: "", field: "version"},
		{name: "empty file with a nested field", content: "", field: "app.version"},
		{name: "only spaces", content: "  \n\n", field: "version"},
		{name: "only a comment", content: "# app\n", field: "version"},
		{name: "only a separator", content: "---\n", field: "version"},
		{name: "empty first document", content: "---\n---\nversion: 1.0.0\n", field: "version"},
		{name: "null", content: "null\n", field: "version"},
		{name: "anchored null", content: "&a null\n", field: "version"},
		{name: "only a map tag", content: "!!map\n", field: "version"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/chart.yaml", []byte(tt.content))

			cfg := FileConfig{Path: "/chart.yaml", Format: FormatYAML, Field: tt.field}
			err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0")

			wantErr := `failed to parse YAML in "/chart.yaml"`
			if err == nil || !strings.Contains(err.Error(), wantErr) {
				t.Errorf("Write(): got error %v, want %q", err, wantErr)
			}
			got, ok := fs.GetFile("/chart.yaml")
			if !ok || string(got) != tt.content {
				t.Errorf("file: got %q, want %q", got, tt.content)
			}
		})
	}
}

func TestWriter_AddsMissingField(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		format  Format
		content string
		want    string
	}{
		{name: "empty TOML file", format: FormatTOML, content: "", want: "version = '2.0.0'\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/file", []byte(tt.content))

			cfg := FileConfig{Path: "/file", Format: tt.format, Field: "version"}
			if err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0"); err != nil {
				t.Fatalf("Write(): got error %v, want none", err)
			}
			got, _ := fs.GetFile("/file")
			if string(got) != tt.want {
				t.Errorf("file: got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWriter_WriteYAML_ChangesOnlyTheVersion(t *testing.T) {
	t.Parallel()
	// A "§" marks the place of the version. The field is "version" if not set.
	tests := []struct {
		name    string
		content string
		field   string
		old     string
	}{
		{name: "second document", content: "version: §\n---\nkind: ConfigMap\n"},
		{name: "version in both documents", content: "version: §\n---\nversion: 1.0.0\n"},
		{name: "empty second document", content: "version: §\n---\n"},
		{name: "comment before the separator", content: "# app\n---\nversion: §\n"},
		{name: "YAML directive", content: "%YAML 1.2\n---\nversion: §\n"},
		{name: "end marker", content: "version: §\n...\n"},
		{name: "comments, key order and double quotes", content: "# top\nz: 1\nversion: \"§\" # keep\na: 2\n"},
		{name: "single quotes", content: "version: '§'\n"},
		{name: "key in double quotes", content: "\"version\": §\n"},
		{name: "key in single quotes", content: "'version': §\n"},
		{name: "empty string", content: "version: \"§\"\n", old: `""`},
		{name: "other values", content: "a: 1.10\nb: 0755\nc: 0x1F\nd: .nan\nversion: §\n"},
		{name: "aliases in other fields", content: "base: &b\n  x: 1\nuse: *b\nversion: §\n"},
		{name: "nested field with the same value above it", content: "version: 1.0.0\napp:\n  version: §\n", field: "app.version"},
		{name: "flow map after multibyte text", content: "app: {name: \"àéî\", version: §}\n", field: "app.version"},
		{name: "after block text", content: "# é\ntext: |\n  àé\n  two\nversion: §\n"},
		{name: "CRLF", content: "name: app\r\nversion: §\r\nx: 1\r\n"},
		{name: "CRLF with comments and blank lines", content: "a: 1 # c\r\n# c\r\n\r\nversion: \"§\" # c\r\n"},
		{name: "tab before the value", content: "version:\t§\n"},
		{name: "tabs before a quoted value", content: "a:\t1\nversion:\t\t\"§\"\n"},
		{name: "trailing space", content: "name: app\nversion: § \nappVersion: 1\n"},
		{name: "trailing tab", content: "version: §\t\n"},
		{name: "space before CRLF", content: "version: § \r\n"},
		{name: "trailing spaces in a nested field", content: "app:  \n  version: §   \n", field: "app.version"},
		{name: "line of spaces after indented block text", content: "name: app\nversion: §\ndescription: |2\n    An indented line.\n  Text.\n  \n"},
		{name: "kept block text of only spaces", content: "t: |+\n  \nversion: §\n"},
		{name: "lines of only spaces between fields", content: "a: 1\n   \napp:\n \n  version: §\n      \n", field: "app.version"},
		{name: "no newline at the end", content: "version: §"},
		{name: "byte order mark", content: "\ufeffversion: §\n"},
		{name: "byte order mark before another key", content: "\ufeffname: app\nversion: §\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content := strings.Replace(tt.content, "§", "1.0.0", 1)
			want := strings.Replace(tt.content, "§", "2.0.0-rc.1", 1)
			if tt.old != "" {
				content = strings.Replace(tt.content, `"§"`, tt.old, 1)
			}
			field := cmp.Or(tt.field, "version")
			fs := core.NewMockFileSystem()
			fs.SetFile("/chart.yaml", []byte(content))
			cfg := FileConfig{Path: "/chart.yaml", Format: FormatYAML, Field: field}

			if err := NewWriter(fs).Write(t.Context(), cfg, "2.0.0-rc.1"); err != nil {
				t.Fatalf("Write(): got error %v, want none", err)
			}
			if got, _ := fs.GetFile("/chart.yaml"); string(got) != want {
				t.Errorf("file: got %q, want %q", got, want)
			}
		})
	}
}

func TestWriter_WriteYAML_RefusedFileIsUnchanged(t *testing.T) {
	t.Parallel()
	const (
		notString   = "is not a string"
		notFound    = "not found"
		unsupported = `cannot edit field "version" in "/chart.yaml": an anchor, alias, merge key, tag, block text, escape, explicit key, CR line end or version on two lines is not supported`
	)
	tests := []struct {
		name    string
		content string
		field   string
		wantErr string
	}{
		{name: "map value", content: "version:\n  major: 1\n", wantErr: notString},
		{name: "list value", content: "version:\n  - 1.0.0\n", wantErr: notString},
		{name: "number value", content: "version: 1.2\n", wantErr: notString},
		{name: "null value", content: "version:\n", wantErr: notString},
		{name: "missing field", content: "name: app\n", wantErr: notFound},
		{name: "missing nested field", content: "app:\n  name: x\n", field: "app.version", wantErr: notFound},
		{name: "field only in the second document", content: "name: app\n---\nversion: 1.0.0\n", wantErr: notFound},
		{name: "anchor", content: "version: &v 1.0.0\napp: *v\n", wantErr: unsupported},
		{name: "alias", content: "v: &v 1.0.0\nversion: *v\n", wantErr: unsupported},
		{name: "merged field", content: "base: &b\n  version: 1.0.0\n<<: *b\n", wantErr: unsupported},
		{name: "parent with an anchor", content: "app: &a\n  version: 1.0.0\n", field: "app.version", wantErr: `cannot edit field "app.version"`},
		{name: "tag", content: "version: !!str 1.0.0\n", wantErr: unsupported},
		{name: "block text", content: "version: |-\n  1.0.0\n", wantErr: unsupported},
		{name: "escape", content: "version: \"1\\u002e0.0\"\n", wantErr: unsupported},
		{name: "plain version on two lines", content: "version: 1.0.0\n  beta\n", wantErr: unsupported},
		{name: "explicit key", content: "? version\n: 1.0.0\n", wantErr: unsupported},
		{name: "keys that differ only by a tab", content: "a\tb: 1\na b: 2\nversion: 1.0.0\n", wantErr: unsupported},
		{name: "CR line ends", content: "name: app\rversion: 1.0.0\r", wantErr: unsupported},
		{name: "second document does not parse", content: "version: 1.0.0\n---\na: [\n", wantErr: "failed to parse YAML"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fs := core.NewMockFileSystem()
			fs.SetFile("/chart.yaml", []byte(tt.content))
			cfg := FileConfig{Path: "/chart.yaml", Format: FormatYAML, Field: cmp.Or(tt.field, "version")}
			writer := NewWriter(fs)

			for name, err := range map[string]error{
				"Check": writer.Check(t.Context(), cfg),
				"Write": writer.Write(t.Context(), cfg, "2.0.0"),
			} {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("%s(): got error %v, want %q", name, err, tt.wantErr)
				}
			}
			if got, _ := fs.GetFile("/chart.yaml"); string(got) != tt.content {
				t.Errorf("file: got %q, want %q", got, tt.content)
			}
		})
	}
}

func TestWriter_WriteYAML_WriteError(t *testing.T) {
	t.Parallel()
	writeErr := errors.New("disk full")
	fs := core.NewMockFileSystem()
	fs.SetFile("/chart.yaml", []byte("version: 1.0.0\n"))
	fs.WriteErr = writeErr

	err := NewWriter(fs).Write(t.Context(), FileConfig{Path: "/chart.yaml", Format: FormatYAML, Field: "version"}, "2.0.0")

	if !errors.Is(err, writeErr) {
		t.Errorf("Write(): got error %v, want %v", err, writeErr)
	}
}

// Plain YAML reads " #" as a comment, so this version does not read back.
func TestWriter_WriteYAML_VersionThatDoesNotReadBack(t *testing.T) {
	t.Parallel()
	const content = "version: 1.2.0\n"
	fs := core.NewMockFileSystem()
	fs.SetFile("/chart.yaml", []byte(content))

	cfg := FileConfig{Path: "/chart.yaml", Format: FormatYAML, Field: "version"}
	err := NewWriter(fs).Write(t.Context(), cfg, "1.2.1-rc #1")

	if err == nil || !strings.Contains(err.Error(), "does not give the new version") {
		t.Errorf("Write(): got error %v, want the version refused", err)
	}
	if got, _ := fs.GetFile("/chart.yaml"); string(got) != content {
		t.Errorf("file: got %q, want %q", got, content)
	}
}
