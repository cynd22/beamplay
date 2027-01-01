package config

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// FormatValue spells one Values entry the way Save writes it and Read
// accepts it: strings quoted, floats in the shortest exact decimal.
func FormatValue(key string, v any) (string, error) {
	switch v := v.(type) {
	case string:
		return strconv.Quote(v), nil
	case bool:
		return strconv.FormatBool(v), nil
	case int:
		return strconv.Itoa(v), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	default:
		return "", fmt.Errorf("config key %s: unsupported type %T", key, v)
	}
}

// Spelled returns every key of c as FormatValue spells it.
func Spelled(c Config) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range Values(c) {
		s, err := FormatValue(k, v)
		if err != nil {
			return nil, err
		}
		out[k] = s
	}
	return out, nil
}

// Assignment is one key=value pair for Assign.
type Assignment struct{ Key, Value string }

// KeyError attributes an Assign failure to the key(s) that caused it.
type KeyError struct {
	Key string
	Err error
}

func (e KeyError) Error() string { return e.Key + ": " + e.Err.Error() }

var linePrefix = regexp.MustCompile(`^config line \d+: `)

// Assign applies pairs to the configuration text base (the file as it is,
// possibly empty) with the same parser Load uses and returns the result.
// Every pair is checked for its key and type, then the complete result is
// validated; any failure returns KeyErrors and no Config. A bare value for a string key is
// quoted, so audio_lang=eng and audio_lang="eng" are the same.
func Assign(base string, pairs []Assignment) (Config, []KeyError) {
	_, c, errs := Edit(base, pairs)
	return c, errs
}

// Edit is Assign that also returns the edited text: base with each touched
// key's line rewritten in place (its last occurrence, keeping indentation and
// a trailing comment) or appended when the file lacks it. Every other line,
// comments and order included, is kept byte for byte. A file that already
// says beam = true gets beam = false: the beam is never saved on. The text
// is checked to parse to exactly the returned Config.
func Edit(base string, pairs []Assignment) (string, Config, []KeyError) {
	text, c, errs := assign(base, pairs)
	if len(errs) > 0 {
		return "", Config{}, errs
	}
	if c.Beam {
		text = setLine(text, "beam", "false")
		c.Beam = false
	}
	got, err := Read(strings.NewReader(text))
	if err != nil || !reflect.DeepEqual(got, c) {
		return "", Config{}, []KeyError{{"config", fmt.Errorf("in-place edit did not round-trip (%v)", err)}}
	}
	return text, c, nil
}

// lineKey is the key a config line sets, as Read sees it ("" for none).
func lineKey(line string) string {
	code := withoutComment(line)
	i := unquotedIndex(code, '=')
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(code[:i])
}

// setLine rewrites the last line of text that sets key to "key = value",
// keeping its indentation, line ending and trailing comment, or appends one.
func setLine(text, key, value string) string {
	lines := strings.SplitAfter(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		body := strings.TrimSuffix(lines[i], "\n")
		body = strings.TrimSuffix(body, "\r")
		if lineKey(body) != key {
			continue
		}
		end := lines[i][len(body):]
		indent := body[:len(body)-len(strings.TrimLeft(body, " \t"))]
		code := withoutComment(body)
		comment := body[len(code):]
		gap := ""
		if comment != "" {
			gap = code[len(strings.TrimRight(code, " \t")):]
			if gap == "" {
				gap = " "
			}
		}
		lines[i] = indent + key + " = " + value + gap + comment + end
		return strings.Join(lines, "")
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + key + " = " + value + "\n"
}

// validKey reports whether k can be written as one config line's key: no
// blanks, '=' or '#', except inside a per-device offset's quoted name
// (audio_device_offset."USB DAC", as Values spells it).
func validKey(k string) bool {
	if name, ok := strings.CutPrefix(k, "audio_device_offset."); ok && strings.HasPrefix(name, `"`) {
		_, err := strconv.Unquote(name)
		return err == nil
	}
	return !strings.ContainsAny(k, " \t=#")
}

func assign(base string, pairs []Assignment) (string, Config, []KeyError) {
	if _, err := Read(strings.NewReader(base)); err != nil {
		return "", Config{}, []KeyError{{"config", err}}
	}
	edited := base
	if base != "" && !strings.HasSuffix(base, "\n") {
		base += "\n"
	}
	defaults := Values(Default())
	var errs []KeyError
	var lines strings.Builder
	var keys []string
	for _, p := range pairs {
		k, v := strings.TrimSpace(p.Key), strings.TrimSpace(p.Value)
		if k == "" {
			errs = append(errs, KeyError{p.Key, fmt.Errorf("empty key")})
			continue
		}
		if strings.ContainsAny(k+v, "\r\n") || !validKey(k) {
			errs = append(errs, KeyError{k, fmt.Errorf("invalid characters")})
			continue
		}
		if _, isString := defaults[k].(string); isString && !strings.HasPrefix(v, `"`) {
			v = strconv.Quote(v)
		}
		line := k + " = " + v + "\n"
		// Cross-key rules apply to the complete batch below. Checking a
		// single new value against old companion values rejects valid edits.
		c := Default()
		known, err := readKey(&c, k, v)
		if err != nil {
			errs = append(errs, KeyError{k, fmt.Errorf("%s", linePrefix.ReplaceAllString(err.Error(), ""))})
			continue
		}
		if _, writable := Values(c)[k]; !known || !writable {
			errs = append(errs, KeyError{k, fmt.Errorf("unknown key")})
			continue
		}
		if k == "beam" && c.Beam {
			errs = append(errs, KeyError{k, fmt.Errorf("the beam always starts off; it is never saved on")})
			continue
		}
		lines.WriteString(line)
		keys = append(keys, k)
		edited = setLine(edited, k, v)
	}
	c, err := Read(strings.NewReader(base + lines.String()))
	if err != nil {
		errs = append(errs, KeyError{strings.Join(keys, ","), fmt.Errorf("%s", linePrefix.ReplaceAllString(err.Error(), ""))})
	}
	if len(errs) > 0 {
		return "", Config{}, errs
	}
	return edited, c, nil
}

// canonKey is a line key in the spelling Values uses, so two spellings of one
// per-device offset's name (escapes) compare equal.
func canonKey(k string) string {
	if name, ok := strings.CutPrefix(k, "audio_device_offset."); ok {
		if n, err := strconv.Unquote(name); err == nil {
			return "audio_device_offset." + strconv.Quote(n)
		}
	}
	return k
}

// Unset removes every line of text that sets one of keys, so the key falls
// back to its default (a per-device offset is gone entirely). Every other
// line, comments included, is kept byte for byte. A key the text doesn't set
// is fine; an unknown key is a KeyError and nothing changes.
func Unset(text string, keys []string) (string, Config, []KeyError) {
	if _, err := Read(strings.NewReader(text)); err != nil {
		return "", Config{}, []KeyError{{"config", err}}
	}
	defaults := Values(Default())
	drop := map[string]bool{}
	var errs []KeyError
	for _, k := range keys {
		k = strings.TrimSpace(k)
		_, device := strings.CutPrefix(k, "audio_device_offset.")
		if _, known := defaults[k]; !validKey(k) || (!known && !(device && strings.Contains(k, `"`))) {
			errs = append(errs, KeyError{k, fmt.Errorf("unknown key")})
			continue
		}
		drop[canonKey(k)] = true
	}
	if len(errs) > 0 {
		return "", Config{}, errs
	}
	lines := strings.SplitAfter(text, "\n")
	var out strings.Builder
	for _, line := range lines {
		body := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if k := lineKey(body); k != "" && drop[canonKey(k)] {
			continue
		}
		out.WriteString(line)
	}
	edited := out.String()
	c, err := Read(strings.NewReader(edited))
	if err != nil {
		return "", Config{}, []KeyError{{"config", err}}
	}
	return edited, c, nil
}

// ReadText returns the file's text, or "" and exists=false when it is missing.
func ReadText(path string) (text string, exists bool, err error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	return string(b), err == nil, err
}

// SortedKeys returns the keys of m in order.
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
