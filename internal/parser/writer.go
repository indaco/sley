package parser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	yamlparser "github.com/goccy/go-yaml/parser"
	"github.com/indaco/sley/internal/core"
	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/sjson"
)

// Writer provides version writing capabilities for multiple file formats.
type Writer struct {
	fs core.FileSystem
}

// NewWriter creates a new Writer with the given filesystem.
func NewWriter(fs core.FileSystem) *Writer {
	return &Writer{fs: fs}
}

// Write writes a version to a file based on the provided configuration.
func (w *Writer) Write(ctx context.Context, cfg FileConfig, version string) error {
	if cfg.Path == "" {
		return fmt.Errorf("file path is required")
	}

	if !cfg.Format.IsValid() {
		return fmt.Errorf("invalid format: %s", cfg.Format)
	}

	switch cfg.Format {
	case FormatJSON:
		return w.writeJSON(ctx, cfg.Path, cfg.Field, version)
	case FormatYAML:
		return w.writeYAML(ctx, cfg.Path, cfg.Field, version)
	case FormatTOML:
		return w.writeTOML(ctx, cfg.Path, cfg.Field, version)
	case FormatRaw:
		return w.writeRaw(ctx, cfg.Path, version)
	case FormatRegex:
		return w.writeRegex(ctx, cfg.Path, cfg.Pattern, version)
	default:
		return fmt.Errorf("unsupported format: %s", cfg.Format)
	}
}

// Check reports why Write would refuse a JSON or YAML file. It does not write.
// Other formats are not checked.
func (w *Writer) Check(ctx context.Context, cfg FileConfig) error {
	// The probe stands for the version. For YAML, a version that does not read
	// back as it is written, such as one with " #", passes here and Write refuses it.
	var err error
	switch cfg.Format {
	case FormatJSON:
		_, err = w.updateJSON(ctx, cfg.Path, cfg.Field, versionProbe)
	case FormatYAML:
		_, err = w.updateYAML(ctx, cfg.Path, cfg.Field, versionProbe)
	}
	return err
}

// writeJSON writes a version to a JSON file using sjson to preserve formatting.
func (w *Writer) writeJSON(ctx context.Context, path, field, version string) error {
	updated, err := w.updateJSON(ctx, path, field, version)
	if err != nil {
		return err
	}

	// Ensure trailing newline
	if len(updated) > 0 && updated[len(updated)-1] != '\n' {
		updated = append(updated, '\n')
	}

	if err := w.fs.WriteFile(ctx, path, updated, core.PermOwnerRW); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}

	return nil
}

// updateJSON returns the content of the file with the new version. It does not write.
func (w *Writer) updateJSON(ctx context.Context, path, field, version string) ([]byte, error) {
	if field == "" {
		return nil, fmt.Errorf("field is required for JSON format")
	}

	data, err := w.fs.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %q: %w", path, err)
	}

	// sjson does not validate its input, and can drop the content of an invalid file.
	before, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("failed to parse JSON in %q: %w", path, err)
	}

	// sjson updates only the specified field, and keeps the structure and the key order.
	set := func(value string) ([]byte, error) {
		out, err := sjson.SetBytes(data, field, value)
		if err != nil {
			return nil, fmt.Errorf("failed to set version in %q: %w", path, err)
		}
		return out, nil
	}
	if containsString(before, versionProbe) {
		return nil, fmt.Errorf("%q contains the reserved text %q", path, versionProbe)
	}

	// Probe with a value that the file does not have. It shows the result of the write,
	// also when the file has the new version already.
	probed, err := set(versionProbe)
	if err != nil {
		return nil, err
	}

	// sjson also replaces a value of the wrong shape, and drops its content.
	after, err := decodeJSON(probed)
	if err != nil || !keepsContent(before, after) {
		return nil, fmt.Errorf("field %q does not fit the content of %q", field, path)
	}

	// With duplicate keys, sjson changes the first and readers take the last.
	if !containsString(after, versionProbe) {
		return nil, fmt.Errorf("field %q in %q does not give the new version", field, path)
	}

	return set(version)
}

// versionProbe marks the value that a write changes. A file that contains it is refused.
const versionProbe = "sley-version-probe"

// containsString reports whether a string value in the document is want.
func containsString(value any, want string) bool {
	switch v := value.(type) {
	case map[string]any:
		for _, item := range v {
			if containsString(item, want) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, func(item any) bool { return containsString(item, want) })
	}
	return value == want
}

// decodeJSON parses a full JSON document. Numbers stay as text, so any size is valid.
func decodeJSON(data []byte) (any, error) {
	// Unmarshal rejects data after the document, which a Decoder accepts.
	var raw json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var value any
	err := dec.Decode(&value)
	return value, err
}

// keepsContent reports whether after has all the keys and elements of before,
// with each object and array still an object or array.
func keepsContent(before, after any) bool {
	switch old := before.(type) {
	case map[string]any:
		object, ok := after.(map[string]any)
		if !ok {
			return false
		}
		for key, value := range old {
			next, ok := object[key]
			if !ok || !keepsContent(value, next) {
				return false
			}
		}
		return true
	case []any:
		array, ok := after.([]any)
		if !ok || len(array) < len(old) {
			return false
		}
		for i, value := range old {
			if !keepsContent(value, array[i]) {
				return false
			}
		}
		return true
	default:
		switch after.(type) {
		case map[string]any, []any:
			return false
		}
		return true
	}
}

// writeYAML writes a version to a YAML file. It changes only the version text.
func (w *Writer) writeYAML(ctx context.Context, path, field, version string) error {
	updated, err := w.updateYAML(ctx, path, field, version)
	if err != nil {
		return err
	}

	if err := w.fs.WriteFile(ctx, path, updated, core.PermOwnerRW); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}

	return nil
}

// updateYAML returns the content of the file with the new version. It does not write.
func (w *Writer) updateYAML(ctx context.Context, path, field, version string) ([]byte, error) {
	data, err := w.fs.ReadFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("failed to read file %q: %w", path, err)
	}

	// The same reader as bump, so both refuse a file with the same text.
	reader := NewReader(w.fs)
	current, err := reader.readYAML(data, path, field)
	if err != nil {
		return nil, err
	}

	// An encode of the document loses the other documents, the comments and the
	// text of other values. Thus only the bytes of the version change.
	start, ok := findYAMLValue(data, field, current)
	if !ok {
		return nil, fmt.Errorf("cannot edit field %q in %q: an anchor, alias, merge key, tag, block text, escape, explicit key, CR line end or version on two lines is not supported", field, path)
	}
	updated := slices.Concat(data[:start], []byte(version), data[start+len(current):])

	if got, err := reader.readYAML(updated, path, field); err != nil || got != version {
		return nil, fmt.Errorf("field %q in %q does not give the new version", field, path)
	}

	return updated, nil
}

// lineEndSpaces matches the spaces after the text of a line. A line of only
// spaces does not match: block text can need them.
var lineEndSpaces = regexp.MustCompile(`(?m)([^ \n]) +$`)

// findYAMLValue returns the byte index of the text of a field in the first document.
func findYAMLValue(data []byte, field, value string) (int, bool) {
	body := bytes.TrimPrefix(data, yamlBOM)
	// The library gives a wrong line or column after a CRLF comment line, a tab
	// or a space after the text of a line. The copy that it reads has none of these.
	plain := bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
	plain = bytes.ReplaceAll(plain, []byte("\t"), []byte(" "))
	file, err := yamlparser.ParseBytes(lineEndSpaces.ReplaceAll(plain, []byte("$1")), 0)
	if err != nil {
		return 0, false
	}

	// The parser gives a directive, such as %YAML, as a document.
	first := slices.IndexFunc(file.Docs, func(doc *ast.DocumentNode) bool {
		_, directive := doc.Body.(*ast.DirectiveNode)
		return !directive
	})
	if first < 0 {
		return 0, false
	}

	// Path.FilterFile is not used: it also looks in the next documents.
	path := (&yaml.PathBuilder{}).Root()
	for part := range strings.SplitSeq(field, ".") {
		path = path.Child(part)
	}
	node, err := path.Build().FilterNode(file.Docs[first].Body)
	if err != nil {
		return 0, false
	}
	text, ok := node.(*ast.StringNode)
	if !ok {
		return 0, false
	}

	// Position.Offset counts runes and is not exact after a comment. Line and
	// Column are exact for the copy.
	pos := text.GetToken().Position
	start := len(data) - len(body)
	for range pos.Line - 1 {
		next := bytes.IndexByte(data[start:], '\n')
		if next < 0 {
			return 0, false
		}
		start += next + 1
	}
	for range pos.Column - 1 {
		_, size := utf8.DecodeRune(data[start:])
		start += size
	}
	if start < len(data) && (data[start] == '"' || data[start] == '\'') {
		start++
	}
	return start, bytes.HasPrefix(data[start:], []byte(value))
}

// writeTOML writes a version to a TOML file.
func (w *Writer) writeTOML(ctx context.Context, path, field, version string) error {
	if field == "" {
		return fmt.Errorf("field is required for TOML format")
	}

	data, err := w.fs.ReadFile(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", path, err)
	}

	var obj map[string]any
	if err := toml.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("failed to parse TOML in %q: %w", path, err)
	}

	if err := setNestedValue(obj, field, version); err != nil {
		return fmt.Errorf("in file %q: %w", path, err)
	}

	updated, err := toml.Marshal(obj)
	if err != nil {
		return fmt.Errorf("failed to marshal TOML for %q: %w", path, err)
	}

	if err := w.fs.WriteFile(ctx, path, updated, core.PermOwnerRW); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}

	return nil
}

// writeRaw writes the version as the entire file contents.
func (w *Writer) writeRaw(ctx context.Context, path, version string) error {
	// Ensure version has a trailing newline
	content := version
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	if err := w.fs.WriteFile(ctx, path, []byte(content), core.PermOwnerRW); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}

	return nil
}

// writeRegex replaces the version in a file using a regex pattern.
func (w *Writer) writeRegex(ctx context.Context, path, pattern, version string) error {
	if pattern == "" {
		return fmt.Errorf("pattern is required for regex format")
	}

	data, err := w.fs.ReadFile(ctx, path)
	if err != nil {
		return fmt.Errorf("failed to read file %q: %w", path, err)
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("invalid regex pattern %q: %w", pattern, err)
	}

	// Find the first match to ensure pattern is valid
	if !re.Match(data) {
		return fmt.Errorf("pattern %q does not match contents of %q", pattern, path)
	}

	// Replace using ReplaceAllFunc to preserve surrounding text
	updated := re.ReplaceAllFunc(data, func(match []byte) []byte {
		// Find submatch to get the structure
		submatches := re.FindSubmatch(match)
		if len(submatches) < 2 {
			return match
		}
		// Replace the first capturing group
		return []byte(strings.Replace(string(match), string(submatches[1]), version, 1))
	})

	if err := w.fs.WriteFile(ctx, path, updated, core.PermOwnerRW); err != nil {
		return fmt.Errorf("failed to write file %q: %w", path, err)
	}

	return nil
}

// setNestedValue sets a value in a nested map using dot notation.
// Example: "tool.poetry.version" sets obj["tool"]["poetry"]["version"] = value
func setNestedValue(obj map[string]any, field string, value any) error {
	if field == "" {
		return fmt.Errorf("field path cannot be empty")
	}

	parts := strings.Split(field, ".")
	current := obj

	// Navigate to the parent of the target field
	for i := 0; i < len(parts)-1; i++ {
		part := parts[i]

		next, exists := current[part]
		if !exists {
			// Create intermediate maps if they don't exist
			newMap := make(map[string]any)
			current[part] = newMap
			current = newMap
			continue
		}

		nextMap, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("field %q is not an object at path %q", strings.Join(parts[:i+1], "."), part)
		}

		current = nextMap
	}

	// Set the final value
	current[parts[len(parts)-1]] = value
	return nil
}

// Exists checks if a file exists at the given path.
func (w *Writer) Exists(ctx context.Context, path string) bool {
	_, err := w.fs.Stat(ctx, path)
	return err == nil
}

// ReadWriter combines Reader and Writer functionality.
type ReadWriter struct {
	*Reader
	*Writer
}

// NewReadWriter creates a new ReadWriter with the given filesystem.
func NewReadWriter(fs core.FileSystem) *ReadWriter {
	return &ReadWriter{
		Reader: NewReader(fs),
		Writer: NewWriter(fs),
	}
}

// FieldForFormat returns the typical field path for common file types.
func FieldForFormat(filename string) string {
	// Map common file names to their version field paths
	fields := map[string]string{
		"package.json":   "version",
		"composer.json":  "version",
		"Cargo.toml":     "package.version",
		"pyproject.toml": "project.version",
		"Chart.yaml":     "version",
		"pubspec.yaml":   "version",
	}

	// Check both the full path and just the filename
	if field, ok := fields[filename]; ok {
		return field
	}

	// Try to extract just the filename
	parts := strings.Split(filename, "/")
	basename := parts[len(parts)-1]
	if field, ok := fields[basename]; ok {
		return field
	}

	return "version"
}

// FormatForFile detects the format based on file extension or name.
func FormatForFile(filename string) Format {
	lower := strings.ToLower(filename)

	switch {
	case strings.HasSuffix(lower, ".json"):
		return FormatJSON
	case strings.HasSuffix(lower, ".yaml"), strings.HasSuffix(lower, ".yml"):
		return FormatYAML
	case strings.HasSuffix(lower, ".toml"):
		return FormatTOML
	case strings.HasSuffix(lower, ".txt"), lower == "version", lower == ".version":
		return FormatRaw
	default:
		// Check specific file names
		switch {
		case strings.HasSuffix(lower, "/package.json"), lower == "package.json":
			return FormatJSON
		case strings.HasSuffix(lower, "/cargo.toml"), lower == "cargo.toml":
			return FormatTOML
		case strings.HasSuffix(lower, "/pyproject.toml"), lower == "pyproject.toml":
			return FormatTOML
		case strings.HasSuffix(lower, "/chart.yaml"), lower == "chart.yaml":
			return FormatYAML
		default:
			return FormatRaw
		}
	}
}
