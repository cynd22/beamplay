package config

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// SourceKeys are the source fixes: they repair the file (banding and
// blocking, film-scan flicker), not the tube, so a normal player sets them
// per file or folder, not per look. The running player keeps them in its
// source layer (play --source, the control socket's source command), which
// sits on top of the look: config.toml < shader < source layer. A shader
// may still set them (they stay look keys and live keys); the source layer,
// where it sets a key, wins.
var SourceKeys = keyList("source")

// IsSourceKey reports whether config-file key k is one of SourceKeys.
func IsSourceKey(k string) bool { return slices.Contains(SourceKeys, k) }

// Source is a source layer: values for some SourceKeys, spelled as a
// config file spells them ("true", "48"). Keys it lacks come from the look
// under it. A Source is never changed in place once in use: With returns
// a new one.
type Source map[string]string

// SourceValue checks one source key's value with the parser Load uses and
// returns it as a config file spells it. The error names the key.
func SourceValue(key, value string) (string, error) {
	if !IsSourceKey(key) {
		return "", fmt.Errorf("%s: not a source key (%s)", key, strings.Join(SourceKeys, ", "))
	}
	value = strings.TrimSpace(value)
	c, err := Read(strings.NewReader(key + " = " + value + "\n"))
	if err != nil {
		return "", fmt.Errorf("%s: %s", key, linePrefix.ReplaceAllString(err.Error(), ""))
	}
	return FormatValue(key, Values(c)[key])
}

// ParseSource reads play --source's text: "key=value" pairs separated by
// commas or spaces ("" = no source layer). Every key must be a source key
// and every value parse; ranges are checked when it is applied (Apply).
func ParseSource(text string) (Source, error) {
	s := Source{}
	for _, pair := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			return nil, fmt.Errorf("source: %q: expected key=value", pair)
		}
		spelled, err := SourceValue(strings.TrimSpace(k), v)
		if err != nil {
			return nil, fmt.Errorf("source: %w", err)
		}
		s[strings.TrimSpace(k)] = spelled
	}
	return s, nil
}

// With returns s with each key of set changed: a value sets it, nil drops
// it (back to the look's value). s itself is not changed.
func (s Source) With(set map[string]*string) Source {
	out := Source{}
	for k, v := range s {
		out[k] = v
	}
	for k, v := range set {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = *v
		}
	}
	return out
}

// Keys are the keys s sets, in SourceKeys order.
func (s Source) Keys() []string {
	var keys []string
	for _, k := range SourceKeys {
		if _, ok := s[k]; ok {
			keys = append(keys, k)
		}
	}
	return keys
}

// String spells s as play --source takes it ("" when empty), keys sorted.
func (s Source) String() string {
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, len(keys))
	for i, k := range keys {
		pairs[i] = k + "=" + s[k]
	}
	return strings.Join(pairs, ",")
}

// Apply lays s over c (the look on screen without a source layer) with the
// parser Load uses, and validates the result: a range error names the
// source fix. c.Diag is kept. An empty s returns c unchanged.
func (s Source) Apply(c Config) (Config, error) {
	if len(s) == 0 {
		return c, nil
	}
	base, err := spell(c, func(string) bool { return true })
	if err != nil {
		return Config{}, err
	}
	var b strings.Builder
	b.WriteString(base)
	for _, k := range s.Keys() {
		fmt.Fprintf(&b, "%s = %s\n", k, s[k])
	}
	if len(s.Keys()) != len(s) {
		return Config{}, errors.New("source: unknown key")
	}
	out, err := Read(strings.NewReader(b.String()))
	if err != nil {
		return Config{}, fmt.Errorf("source: %s", linePrefix.ReplaceAllString(err.Error(), ""))
	}
	out.Diag = c.Diag
	if err := out.Validate(); err != nil {
		return Config{}, fmt.Errorf("source: %w", err)
	}
	return out, nil
}

// WithSourceOf returns c with every source key's value taken from from (c
// with the source layer taken off again, when from is the look under it).
func WithSourceOf(c, from Config) (Config, error) {
	all, err := spell(c, func(string) bool { return true })
	if err != nil {
		return Config{}, err
	}
	src, err := spell(from, IsSourceKey)
	if err != nil {
		return Config{}, err
	}
	out, err := Read(strings.NewReader(all + src))
	if err != nil {
		return Config{}, err
	}
	out.Diag = c.Diag
	return out, nil
}
