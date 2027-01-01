// Package settingsref renders the key table as the settings reference.
package settingsref

import (
	"beamplay/internal/config"
	"fmt"
	"strconv"
	"strings"
)

// Markdown renders all four overlapping key classes in table order.
func Markdown(keys []config.Key) string {
	var out strings.Builder
	out.WriteString("# Settings reference\n\n" +
		"Generated from `beamplay/internal/config/keys.go`; edit that table, then run\n" +
		"`cd beamplay && go generate ./internal/config`. A test checks that this file is current.\n\n" +
		"Defaults are the built-in values before config files and shaders are applied.\n" +
		"The default shader can choose different values. Numbers must be finite.\n" +
		"Bounds and additional rules must all hold; sentinel values are extra accepted\n" +
		"numbers outside the interval. Enum strings are case-sensitive.\n\n" +
		"Classes overlap: source keys also belong to look and live. Live means a\n" +
		"setting can change during playback. Legacy keys have no class or stored default:\n\n")
	for _, k := range keys {
		if k.Legacy {
			fmt.Fprintf(&out, "- `%s`: %s; %s %s\n", k.Name, k.Kind, rangeWords(k), k.Description)
		}
	}
	out.WriteString("\n")
	classes := []struct {
		name, description string
		includes          func(config.Key) bool
	}{
		{"User", "Settings from your config.toml, never from a shader.", func(k config.Key) bool { return k.User }},
		{"Look", "Picture settings that a shader can supply, including source fixes.", func(k config.Key) bool { return k.Look }},
		{"Source", "Deband and deflicker settings layered over the shader for the source file.", func(k config.Key) bool { return k.Source }},
		{"Live", "Settings that can be changed during playback without restarting.", func(k config.Key) bool { return k.Live }},
	}
	for _, class := range classes {
		fmt.Fprintf(&out, "## %s\n\n%s\n\n", class.name, class.description)
		out.WriteString("| Key | Type | Default | Range and rules | Description |\n|---|---|---|---|---|\n")
		for _, k := range keys {
			if !class.includes(k) {
				continue
			}
			def := "No per-device override"
			if k.Default != nil {
				value, _ := config.FormatValue(k.Name, k.Default)
				def = "`" + value + "`"
			}
			fmt.Fprintf(&out, "| `%s` | %s | %s | %s | %s |\n", k.Name, k.Kind, cell(def), cell(rangeWords(k)), cell(k.Description))
		}
		out.WriteString("\n")
	}
	return out.String()
}

func cell(text string) string { return strings.ReplaceAll(text, "|", "\\|") }
func number(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func rangeWords(k config.Key) string {
	var rules []string
	if k.Min != nil {
		word := "Greater than "
		if k.MinInclusive {
			word = "At least "
		}
		rules = append(rules, word+number(*k.Min))
	}
	if k.Max != nil {
		word := "less than "
		if k.MaxInclusive {
			word = "at most "
		}
		rules = append(rules, word+number(*k.Max))
	}
	text := strings.Join(rules, " and ")
	if len(k.Sentinels) > 0 {
		var values []string
		for _, v := range k.Sentinels {
			values = append(values, number(v))
		}
		text += "; or " + strings.Join(values, " or ")
	}
	if len(k.Allowed) > 0 {
		var choices []string
		for _, v := range k.Allowed {
			choices = append(choices, "`"+v+"`")
		}
		text = "One of " + strings.Join(choices, ", ")
	}
	if text == "" && k.Kind == "bool" {
		text = "True or false (also 1 or 0 on read)"
	}
	if text != "" {
		text += "."
	}
	if k.Note != "" {
		if text != "" {
			text += " "
		}
		text += k.Note
	}
	return text
}
