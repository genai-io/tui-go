package theme

import (
	"strings"
	"testing"
)

func TestStyleRenderAndNeutral256(t *testing.T) {
	dark := DefaultDark().WithProfile(ProfileTrueColor)
	s := dark.Style().Fg(dark.Accent).Bold().Render("hi")
	if !strings.HasPrefix(s, "\x1b[1;38;2;") || !strings.HasSuffix(s, "\x1b[0m") {
		t.Fatalf("unexpected truecolor output: %q", s)
	}

	// Slate gray should map into the grayscale ramp (232..255), not blue cube.
	c := Hex("#64748B")
	idx := rgbToANSI256(c.R, c.G, c.B)
	if idx < 232 || idx > 255 {
		t.Fatalf("expected grayscale 256 index for slate #64748B, got %d", idx)
	}
}

func TestDarkAndLightContrastRatios(t *testing.T) {
	dark := DefaultDark()
	darkBg := Hex("#18181B")
	for name, fg := range map[string]Color{
		"Text":    dark.Text,
		"Muted":   dark.Muted,
		"Dim":     dark.Dim,
		"Accent":  dark.Accent,
		"Success": dark.Success,
		"Warning": dark.Warning,
		"Error":   dark.Error,
	} {
		if ratio := ContrastRatio(fg, darkBg); ratio < 4.5 {
			t.Errorf("dark.%s contrast on dark bg = %.2f (< 4.5)", name, ratio)
		}
	}
	if ratio := ContrastRatio(dark.SelectionFg, dark.SelectionBg); ratio < 7.0 {
		t.Errorf("dark selection contrast = %.2f (< 7.0)", ratio)
	}

	light := DefaultLight()
	lightBg := Hex("#FFFFFF")
	for name, fg := range map[string]Color{
		"Text":    light.Text,
		"Muted":   light.Muted,
		"Dim":     light.Dim,
		"Accent":  light.Accent,
		"Success": light.Success,
		"Warning": light.Warning,
		"Error":   light.Error,
	} {
		if ratio := ContrastRatio(fg, lightBg); ratio < 4.5 {
			t.Errorf("light.%s contrast on light bg = %.2f (< 4.5)", name, ratio)
		}
	}
	if ratio := ContrastRatio(light.SelectionFg, light.SelectionBg); ratio < 7.0 {
		t.Errorf("light selection contrast = %.2f (< 7.0)", ratio)
	}

	// ProfileNone must strip styling completely (NO_COLOR compliance).
	plain := dark.WithProfile(ProfileNone).Style().Fg(dark.Accent).Bold().Render("plain")
	if plain != "plain" {
		t.Errorf("ProfileNone rendered %q, want %q", plain, "plain")
	}
}
