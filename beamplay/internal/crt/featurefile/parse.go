package featurefile

import (
	"fmt"
	"io/fs"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

const Start = "// Details (beamplay-feature: 2)\n"
const Legend = "// Legend: uniform name=Go field glsl=shader name pass=mode slot=offset width=components host_only=C dispatcher; shared-key setting=setting reason=dependency.\n"
const End = "// end-beamplay-feature\n"

// Record is one source file. Feature-level values repeat in legacy multi-file
// features so every file explains itself; Load checks that the copies agree.
type Record struct {
	Feature     Feature
	Shader      ShaderFile
	Index, Part int
}

var fieldNames = []string{"feature-order", "part", "keys", "uses", "precedence", "idea", "why", "where", "run", "check", "unknown", "stage", "order", "entries", "borrowed", "reference", "test", "exception"}

// Parse reads the seven-line summary and trailing Details block, preserving prose.
// It never interprets GLSL, opens files or changes the shader body.
func Parse(filename string, data []byte) (r Record, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", filename, err)
		}
	}()
	lines := strings.SplitN(string(data), "\n", 8)
	if len(lines) != 8 || !strings.HasPrefix(lines[0], "// ") || strings.TrimSpace(lines[0][3:]) == "" {
		return r, fmt.Errorf("missing feature name and six summary lines")
	}
	r.Feature.Name = strings.TrimPrefix(lines[0], "// ")
	if strings.TrimSpace(r.Feature.Name) != r.Feature.Name {
		return r, fmt.Errorf("feature name must not have surrounding whitespace")
	}
	for i, label := range []string{"Idea", "Why", "Settings", "Turn it on", "Proof", "Not known"} {
		text, ok := strings.CutPrefix(lines[i+1], "// "+label+": ")
		if !ok || len(text) < 2 || strings.TrimSpace(text) != text || !strings.HasSuffix(text, ".") || strings.ContainsAny(text, "\t\r") {
			return r, fmt.Errorf("summary %s must be one nonempty sentence on one line", label)
		}
		reflect.ValueOf(&r.Feature.Summary).Elem().Field(i).SetString(text)
	}
	body, block, ok := strings.Cut(lines[7], Start)
	if !ok || strings.Count(string(data), Start) != 1 || (body != "" && !strings.HasSuffix(body, "\n")) {
		return r, fmt.Errorf("missing or duplicate version 2 Details block")
	}
	block, after, ok := strings.Cut(block, End)
	if !ok {
		return r, fmt.Errorf("unterminated feature block")
	}
	if strings.TrimSpace(after) != "" {
		return r, fmt.Errorf("Details block must follow all shader code")
	}
	block, ok = strings.CutPrefix(block, Legend)
	if !ok {
		return r, fmt.Errorf("missing machine-field legend")
	}
	detailsLine := strings.Count(string(data)[:strings.Index(string(data), Start)], "\n") + 3
	var uniforms, sharedKeys []string
	values := map[string]string{}
	continuations := map[string][]string{}
	current := ""
	for i, line := range strings.Split(strings.TrimSuffix(block, "\n"), "\n") {
		continuation, continued := strings.CutPrefix(line, "//   ")
		if line == "//" {
			continuation, continued = "", true
		}
		if continued {
			if current == "" {
				return r, fmt.Errorf("line %d: continuation without key", i+detailsLine)
			}
			switch current {
			case "idea", "why", "where", "run", "check", "unknown":
			default:
				return r, fmt.Errorf("line %d: %s cannot have continuations", i+detailsLine, current)
			}
			continuations[current] = append(continuations[current], continuation)
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "// "), ":")
		if !strings.HasPrefix(line, "// ") || !ok {
			return r, fmt.Errorf("line %d: expected // key: value", i+detailsLine)
		}
		known := key == "uniform" || key == "shared-key"
		for _, name := range fieldNames {
			if key == name {
				known = true
				break
			}
		}
		if !known {
			return r, fmt.Errorf("line %d: unknown key %q", i+detailsLine, key)
		}
		if _, exists := values[key]; exists {
			return r, fmt.Errorf("line %d: duplicate key %q", i+detailsLine, key)
		}
		if value != "" && !strings.HasPrefix(value, " ") {
			return r, fmt.Errorf("line %d: expected a space after colon", i+detailsLine)
		}
		value = strings.TrimPrefix(value, " ")
		if strings.HasPrefix(value, "\"") {
			decoded, err := strconv.Unquote(value)
			if err != nil {
				return r, fmt.Errorf("line %d: invalid quoted value: %w", i+detailsLine, err)
			}
			value = decoded
		}
		switch key {
		case "uniform":
			uniforms = append(uniforms, value)
		case "shared-key":
			sharedKeys = append(sharedKeys, value)
		default:
			values[key] = value
		}
		current = key
	}
	for _, key := range fieldNames {
		if _, ok := values[key]; !ok {
			return r, fmt.Errorf("missing key %s", key)
		}
	}
	integer := func(key string) (int, error) {
		n, e := strconv.Atoi(values[key])
		if e != nil {
			return 0, fmt.Errorf("invalid integer %s: %q", key, values[key])
		}
		return n, nil
	}
	if r.Index, err = integer("feature-order"); err != nil {
		return r, err
	}
	if r.Part, err = integer("part"); err != nil {
		return r, err
	}
	if r.Index < 1 || r.Part < 1 {
		return r, fmt.Errorf("feature-order and part must be positive")
	}
	f := &r.Feature
	f.Keys = words(values["keys"])
	f.Uses = words(values["uses"])
	f.Precedence = values["precedence"]
	for _, line := range sharedKeys {
		key, reason, ok := strings.Cut(line, " reason=")
		key, labelled := strings.CutPrefix(key, "setting=")
		if !ok || !labelled || key == "" || strings.ContainsAny(key, " \t") || reason == "" {
			return r, fmt.Errorf("shared-key needs setting=setting reason=dependency: %q", line)
		}
		for _, previous := range f.SharedKeys {
			if previous.Key == key {
				return r, fmt.Errorf("duplicate shared key %q", key)
			}
		}
		f.SharedKeys = append(f.SharedKeys, SharedKey{key, reason})
	}
	for _, line := range uniforms {
		fields := strings.Fields(line)
		labels := []string{"name", "glsl", "pass", "slot", "width", "host_only"}
		if len(fields) != len(labels) {
			return r, fmt.Errorf("uniform needs labelled name/glsl/pass/slot/width/host_only: %q", line)
		}
		values := map[string]string{}
		for _, field := range fields {
			key, value, ok := strings.Cut(field, "=")
			if !ok || value == "" || values[key] != "" {
				return r, fmt.Errorf("invalid or duplicate uniform field %q", field)
			}
			values[key] = value
		}
		for _, label := range labels {
			if values[label] == "" {
				return r, fmt.Errorf("uniform missing %s: %q", label, line)
			}
		}
		slot, e1 := strconv.Atoi(values["slot"])
		width, e2 := strconv.Atoi(values["width"])
		host, e3 := strconv.ParseBool(values["host_only"])
		if e1 != nil || e2 != nil || e3 != nil || (values["host_only"] != "true" && values["host_only"] != "false") {
			return r, fmt.Errorf("invalid uniform %q", line)
		}
		f.Uniforms = append(f.Uniforms, Uniform{values["name"], values["glsl"], values["pass"], slot, width, host})
	}
	for i, key := range []string{"idea", "why", "where", "run", "check", "unknown"} {
		if values[key] != "draft" && values[key] != "reviewed" {
			return r, fmt.Errorf("%s status must be draft or reviewed", key)
		}
		text := strings.Join(continuations[key], "\n")
		if text == "" {
			return r, fmt.Errorf("empty documentation %s", key)
		}
		reflect.ValueOf(&f.Doc).Elem().Field(i).SetString(text)
		if values[key] == "draft" {
			f.DraftFields = append(f.DraftFields, strings.ToUpper(key[:1])+key[1:])
		}
	}
	s := &r.Shader
	s.File = filename
	s.Stage = values["stage"]
	s.Entries = words(values["entries"])
	s.Borrowed = words(values["borrowed"])
	s.Reference = values["reference"]
	s.Test = values["test"]
	s.Exception = values["exception"]
	if s.Order, err = integer("order"); err != nil {
		return r, err
	}
	if s.Test == "" || (s.Reference == "" && s.Exception == "") {
		return r, fmt.Errorf("reference and test are required (document partial coverage in the prose)")
	}
	switch s.Stage {
	case "none":
		if strings.TrimSpace(body) != "" {
			return r, fmt.Errorf(".feature descriptors cannot contain shader code")
		}
		if !strings.HasSuffix(filename, ".feature") || s.Order != 0 || r.Part != 1 || len(s.Entries) != 0 || len(s.Borrowed) != 0 || s.Exception != "" {
			return r, fmt.Errorf("stage none requires a standalone .feature with order 0 and no GLSL contract")
		}
	case "native", "look":
		if !strings.HasSuffix(filename, ".glsl") || s.Order <= 0 {
			return r, fmt.Errorf("shader requires .glsl and positive order")
		}
	default:
		return r, fmt.Errorf("unknown stage %q", s.Stage)
	}
	return r, nil
}

// Load builds the old ordered table from embedded files. Stage none records
// contribute metadata and uniforms but never an assembled GLSL source unit.
func Load(files fs.FS) ([]Feature, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, err
	}
	var records []Record
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == "uniforms.glsl" || (!strings.HasSuffix(name, ".glsl") && !strings.HasSuffix(name, ".feature")) {
			continue
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		r, err := Parse(name, data)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("no feature files")
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Index == records[j].Index {
			return records[i].Part < records[j].Part
		}
		return records[i].Index < records[j].Index
	})
	var out []Feature
	var common Feature
	part := 0
	standalone := false
	names := map[string]bool{}
	for _, r := range records {
		if r.Index == len(out)+1 {
			if names[r.Feature.Name] {
				return nil, fmt.Errorf("duplicate feature name %q", r.Feature.Name)
			}
			names[r.Feature.Name] = true
			common = r.Feature
			out = append(out, r.Feature)
			part = 0
			standalone = r.Shader.Stage == "none"
		} else if r.Index != len(out) {
			return nil, fmt.Errorf("%s: feature-order must be contiguous from 1", r.Shader.File)
		}
		if !reflect.DeepEqual(common, r.Feature) {
			return nil, fmt.Errorf("%s: feature metadata disagrees with another part", r.Shader.File)
		}
		part++
		if standalone && part > 1 {
			return nil, fmt.Errorf("%s: .feature cannot share a feature", r.Shader.File)
		}
		if r.Part != part {
			return nil, fmt.Errorf("%s: parts must be contiguous from 1", r.Shader.File)
		}
		if r.Shader.Stage == "none" {
			if part != 1 {
				return nil, fmt.Errorf("%s: stage none cannot share a feature", r.Shader.File)
			}
		} else {
			out[len(out)-1].Shaders = append(out[len(out)-1].Shaders, r.Shader)
		}
	}
	return out, nil
}

// Preserve nil slices from the original public table for an empty list.
func words(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Fields(value)
}
