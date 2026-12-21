package printer

import (
	"image/color"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/indaco/herald"
)

func TestResolveTheme(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"empty string defaults to sley", ""},
		{"sley theme", "sley"},
		{"dracula theme", "dracula"},
		{"catppuccin theme", "catppuccin"},
		{"base16 theme", "base16"},
		{"base theme", "base"},
		{"charm theme", "charm"},
		{"unknown falls back to sley", "nonexistent"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			theme := ResolveTheme(tt.input)
			// Theme should have a non-zero H1 style (has foreground color set).
			h1fg := theme.H1.GetForeground()
			if h1fg == (lipgloss.NoColor{}) {
				t.Errorf("ResolveTheme(%q) returned theme with no H1 foreground color", tt.input)
			}
		})
	}
}

func TestNewTypography(t *testing.T) {
	tests := []struct {
		name  string
		theme string
	}{
		{"default", ""},
		{"sley", "sley"},
		{"dracula", "dracula"},
		{"catppuccin", "catppuccin"},
		{"base16", "base16"},
		{"charm", "charm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ty := NewTypography(tt.theme)
			if ty == nil {
				t.Fatalf("NewTypography(%q) returned nil", tt.theme)
			}
			// H1 should produce non-empty output.
			out := ty.H1("test")
			if out == "" {
				t.Errorf("NewTypography(%q).H1(\"test\") returned empty string", tt.theme)
			}
		})
	}
}

func TestSleyTheme(t *testing.T) {
	theme := SleyTheme()
	// Verify key palette-derived styles are non-zero.
	if theme.H1.GetForeground() == (lipgloss.NoColor{}) {
		t.Error("SleyTheme() H1 has no foreground color")
	}
	if theme.Bold.GetBold() != true {
		t.Error("SleyTheme() Bold style is not bold")
	}
}

var themeNames = []string{"", "sley", "dracula", "catppuccin", "base16", "charm", "unknown"}

func styles(th herald.Theme) iter.Seq2[string, lipgloss.Style] {
	return func(yield func(string, lipgloss.Style) bool) {
		for sf, f := range reflect.ValueOf(th).Fields() {
			if s, ok := reflect.TypeAssert[lipgloss.Style](f); ok && !yield(sf.Name, s) {
				return
			}
		}
	}
}

func hasColor(c color.Color) bool {
	_, none := c.(lipgloss.NoColor)
	return c != nil && !none
}

func colors(s lipgloss.Style) []color.Color {
	return []color.Color{
		s.GetForeground(), s.GetBackground(),
		s.GetBorderTopForeground(), s.GetBorderRightForeground(),
		s.GetBorderBottomForeground(), s.GetBorderLeftForeground(),
		s.GetBorderTopBackground(), s.GetBorderRightBackground(),
		s.GetBorderBottomBackground(), s.GetBorderLeftBackground(),
	}
}

func attrs(s lipgloss.Style) [7]bool {
	return [7]bool{
		s.GetBold(), s.GetFaint(), s.GetItalic(), s.GetUnderline(),
		s.GetStrikethrough(), s.GetReverse(), s.GetBlink(),
	}
}

func sample(th herald.Theme) string {
	ty := herald.New(herald.WithTheme(th))
	return ty.H1("Title") + ty.Bold("bold") + ty.Small("small") + ty.CodeBlock("x := 1") + ty.Badge("ok")
}

func isColorSeq(out string) bool {
	return strings.Contains(out, "38;") || strings.Contains(out, "48;")
}

func TestPlainTheme_KeepsThemeForColorProfiles(t *testing.T) {
	want := sample(SleyTheme())
	if !isColorSeq(want) {
		t.Fatalf("sley theme renders no colors: %q", want)
	}
	for _, p := range []colorprofile.Profile{
		colorprofile.Unknown, colorprofile.ANSI, colorprofile.ANSI256, colorprofile.TrueColor,
	} {
		t.Run(p.String(), func(t *testing.T) {
			if got := sample(plainTheme(SleyTheme(), p)); got != want {
				t.Errorf("output changed:\ngot  %q\nwant %q", got, want)
			}
		})
	}
}

func TestPlainTheme_ASCIIRemovesColorsKeepsAttributes(t *testing.T) {
	for _, name := range themeNames {
		t.Run(name, func(t *testing.T) {
			orig := maps.Collect(styles(ResolveTheme(name)))
			plain := plainTheme(ResolveTheme(name), colorprofile.ASCII)
			for field, s := range styles(plain) {
				if slices.ContainsFunc(colors(s), hasColor) {
					t.Errorf("%s keeps a color", field)
				}
				if got, want := attrs(s), attrs(orig[field]); got != want {
					t.Errorf("%s attributes = %v, want %v", field, got, want)
				}
			}
			out := sample(plain)
			if !strings.Contains(out, "\x1b[") || isColorSeq(out) {
				t.Errorf("want attribute sequences and no color sequences, got %q", out)
			}
		})
	}
}

func TestPlainTheme_NoTTYRemovesColorsAndAttributes(t *testing.T) {
	for _, name := range themeNames {
		t.Run(name, func(t *testing.T) {
			plain := plainTheme(ResolveTheme(name), colorprofile.NoTTY)
			for field, s := range styles(plain) {
				if slices.ContainsFunc(colors(s), hasColor) {
					t.Errorf("%s keeps a color", field)
				}
				if attrs(s) != [7]bool{} {
					t.Errorf("%s keeps attributes %v", field, attrs(s))
				}
			}
			if out := sample(plain); strings.Contains(out, "\x1b[") {
				t.Errorf("want no escape sequences, got %q", out)
			}
		})
	}
}

func TestPlainTheme_KeepsNonStyleFields(t *testing.T) {
	orig := SleyTheme()
	plain := plainTheme(orig, colorprofile.NoTTY)
	if plain.BulletChar != orig.BulletChar || plain.HRChar != orig.HRChar ||
		plain.H1UnderlineChar != orig.H1UnderlineChar || plain.ListIndent != orig.ListIndent ||
		plain.TableBorderSet != orig.TableBorderSet || len(plain.Alerts) != len(orig.Alerts) {
		t.Errorf("non-style fields changed")
	}
	if out := sample(plain); !strings.Contains(out, "Title") || !strings.Contains(out, orig.H1UnderlineChar) {
		t.Errorf("text or decoration lost: %q", out)
	}
}

func TestPlainTheme_DoesNotChangeInput(t *testing.T) {
	orig := SleyTheme()
	_ = plainTheme(orig, colorprofile.NoTTY)
	if !hasColor(orig.H1.GetForeground()) || !orig.H1.GetBold() {
		t.Error("input theme changed")
	}
}

func setProfile(t *testing.T, p colorprofile.Profile) {
	t.Helper()
	old := lipgloss.Writer.Profile
	t.Cleanup(func() {
		lipgloss.Writer.Profile = old
		Init("")
	})
	lipgloss.Writer.Profile = p
}

func TestNewTypography_FollowsWriterProfile(t *testing.T) {
	tests := []struct {
		profile   colorprofile.Profile
		wantESC   bool
		wantColor bool
	}{
		{colorprofile.NoTTY, false, false},
		{colorprofile.ASCII, true, false},
		{colorprofile.TrueColor, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.profile.String(), func(t *testing.T) {
			setProfile(t, tt.profile)
			out := NewTypography("").H1("Title")
			if got := strings.Contains(out, "\x1b["); got != tt.wantESC {
				t.Errorf("escape sequences = %v, want %v: %q", got, tt.wantESC, out)
			}
			if got := isColorSeq(out); got != tt.wantColor {
				t.Errorf("color sequences = %v, want %v: %q", got, tt.wantColor, out)
			}
		})
	}
}

func TestSetNoColor_Init(t *testing.T) {
	tests := []struct {
		name      string
		flag      bool
		noColor   string
		wantColor bool
	}{
		{"flag", true, "", false},
		{"NO_COLOR", false, "1", false},
		{"neither", false, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setProfile(t, colorprofile.TrueColor)
			t.Setenv("NO_COLOR", tt.noColor)
			SetNoColor(tt.flag)
			Init("")
			if out := Typography().H1("Title"); isColorSeq(out) != tt.wantColor {
				t.Errorf("color sequences = %v, want %v: %q", !tt.wantColor, tt.wantColor, out)
			}
		})
	}
}
