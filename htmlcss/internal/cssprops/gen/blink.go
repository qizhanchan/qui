package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// blinkProp is the subset of a css_properties.json5 entry the table keeps.
// These are facts (names, flags, longhand lists), not code.
type blinkProp struct {
	Name          string
	Inherited     bool
	Longhands     []string
	AliasFor      string
	RuntimeFlag   string
	FlagStatus    string // stable / experimental / test / "" (off)
	Property      bool
	Descriptor    bool
	AffectedByAll bool
	LogicalGroup  string
	// Keywords is the json5 "keywords" list; CustomParse records whether
	// the property has its own parser (ParseSingleValue / ParseShorthand)
	// rather than Blink's generic keyword fast path.
	Keywords    []string
	CustomParse bool
	// KeywordOnly: keywords and no custom parser (ParseSingleValue,
	// ParseShorthand or a parse_helper), i.e. parsed by Blink's keyword
	// fast path alone.
	KeywordOnly bool
}

type blinkDB struct {
	props   map[string]*blinkProp
	version string
}

func loadBlink(propsPath, featuresPath string) (*blinkDB, error) {
	raw, err := os.ReadFile(propsPath)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(json5ToJSON(raw), &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", propsPath, err)
	}
	flags := map[string]string{}
	if fr, err := os.ReadFile(featuresPath); err == nil {
		var fd struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(json5ToJSON(fr), &fd); err != nil {
			return nil, fmt.Errorf("%s: %w", featuresPath, err)
		}
		for _, f := range fd.Data {
			name, _ := f["name"].(string)
			switch st := f["status"].(type) {
			case string:
				flags[name] = st
			case map[string]any:
				if d, ok := st["default"].(string); ok {
					flags[name] = d
				} else {
					flags[name] = "platform-specific"
				}
			default:
				flags[name] = ""
			}
		}
	}
	db := &blinkDB{props: map[string]*blinkProp{}, version: chromiumVersion()}
	for _, e := range doc.Data {
		p := &blinkProp{Property: true, AffectedByAll: true}
		p.Name, _ = e["name"].(string)
		if p.Name == "" || strings.HasPrefix(p.Name, "-internal-") {
			continue
		}
		if v, ok := e["inherited"].(bool); ok {
			p.Inherited = v
		}
		if v, ok := e["is_property"].(bool); ok {
			p.Property = v
		}
		if v, ok := e["is_descriptor"].(bool); ok {
			p.Descriptor = v
		}
		if v, ok := e["affected_by_all"].(bool); ok {
			p.AffectedByAll = v
		}
		p.AliasFor, _ = e["alias_for"].(string)
		if lg, ok := e["logical_property_group"].(map[string]any); ok {
			p.LogicalGroup, _ = lg["name"].(string)
		}
		if lh, ok := e["longhands"].([]any); ok {
			for _, x := range lh {
				if s, ok := x.(string); ok {
					p.Longhands = append(p.Longhands, s)
				}
			}
		}
		if kw, ok := e["keywords"].([]any); ok {
			for _, x := range kw {
				if s, ok := x.(string); ok {
					p.Keywords = append(p.Keywords, s)
				}
			}
		}
		if pm, ok := e["property_methods"].([]any); ok {
			for _, x := range pm {
				if s, _ := x.(string); s == "ParseSingleValue" || s == "ParseShorthand" {
					p.CustomParse = true
				}
			}
		}
		if _, ok := e["parse_helper"]; ok {
			p.CustomParse = true
		}
		keywordTyped := true
		if tt, ok := e["typedom_types"].([]any); ok {
			for _, x := range tt {
				if s, _ := x.(string); s != "Keyword" {
					keywordTyped = false
				}
			}
		}
		if !p.CustomParse && keywordTyped && len(p.Keywords) > 0 && len(p.Longhands) == 0 {
			p.KeywordOnly = true
		}
		if rf, ok := e["runtime_flag"].(string); ok {
			p.RuntimeFlag = rf
			p.FlagStatus = flags[rf]
		}
		if p.AliasFor != "" {
			// Aliases inherit flags from their target.
			p.AffectedByAll = true
		}
		db.props[p.Name] = p
	}
	return db, nil
}

func chromiumVersion() string {
	b, err := os.ReadFile(filepath.Join(*chromiumDir, "chrome", "VERSION"))
	if err != nil {
		return "unknown"
	}
	v := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, val, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			v[k] = val
		}
	}
	return fmt.Sprintf("%s.%s.%s.%s (%s)", v["MAJOR"], v["MINOR"], v["BUILD"], v["PATCH"], gitHead(*chromiumDir))
}

// json5ToJSON converts the JSON5 dialect Chromium's .json5 files use
// (comments, unquoted keys, single-quoted strings, trailing commas) to JSON.
func json5ToJSON(src []byte) []byte {
	var out strings.Builder
	s := string(src)
	isIdent := func(c byte) bool {
		return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				i = len(s)
			} else {
				i += j + 4
			}
		case c == '"' || c == '\'':
			q := c
			out.WriteByte('"')
			i++
			for i < len(s) && s[i] != q {
				if s[i] == '\\' && i+1 < len(s) {
					if s[i+1] == '\'' {
						out.WriteByte('\'')
					} else {
						out.WriteByte(s[i])
						out.WriteByte(s[i+1])
					}
					i += 2
					continue
				}
				if s[i] == '"' {
					out.WriteString(`\"`)
				} else {
					out.WriteByte(s[i])
				}
				i++
			}
			out.WriteByte('"')
			i++
		case c == ',':
			// Drop trailing commas.
			j := i + 1
			for j < len(s) {
				if s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r' {
					j++
				} else if strings.HasPrefix(s[j:], "//") {
					for j < len(s) && s[j] != '\n' {
						j++
					}
				} else if strings.HasPrefix(s[j:], "/*") {
					k := strings.Index(s[j+2:], "*/")
					if k < 0 {
						j = len(s)
					} else {
						j += k + 4
					}
				} else {
					break
				}
			}
			if j < len(s) && (s[j] == '}' || s[j] == ']') {
				i++
				continue
			}
			out.WriteByte(c)
			i++
		case isIdent(c) && !(c >= '0' && c <= '9'):
			j := i
			for j < len(s) && (isIdent(s[j]) || s[j] == '-') {
				j++
			}
			word := s[i:j]
			k := j
			for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
				k++
			}
			if k < len(s) && s[k] == ':' {
				out.WriteString(`"` + word + `"`)
			} else {
				out.WriteString(word)
			}
			i = j
		default:
			out.WriteByte(c)
			i++
		}
	}
	return []byte(out.String())
}

// attachLonghands sets each shorthand's final longhand list: Blink's list
// when Blink has the shorthand (a fact about shipped behaviour), else the
// spec heuristic.
func attachLonghands(db *specDB, blink *blinkDB) {
	for _, r := range db.props {
		if !r.Shorthand {
			continue
		}
		if bp := blink.props[r.Name]; bp != nil && len(bp.Longhands) > 0 {
			r.Longhands = bp.Longhands
			r.LonghandSource = "blink"
		} else {
			r.Longhands = r.SpecLonghands
			r.LonghandSource = "spec-heuristic"
		}
	}
}

func crossCheck(db *specDB, blink *blinkDB) string {
	var b strings.Builder
	fmt.Fprintf(&b, "cssprops generator report\n")
	fmt.Fprintf(&b, "spec properties: %d, productions: %d, descriptors: %d, Blink entries: %d\n\n",
		len(db.props), len(db.prods), len(db.descs), len(blink.props))

	var missingInSpec, aliases, inhMismatch, lhMismatch, notInBlink, shorthandMismatch []string
	for _, n := range sortedKeys(blink.props) {
		bp := blink.props[n]
		if !bp.Property {
			continue
		}
		if bp.AliasFor != "" {
			aliases = append(aliases, fmt.Sprintf("%s -> %s", n, bp.AliasFor))
			continue
		}
		r := db.props[n]
		if r == nil {
			flag := ""
			if bp.RuntimeFlag != "" {
				flag = fmt.Sprintf(" [flag %s: %s]", bp.RuntimeFlag, orOff(bp.FlagStatus))
			}
			missingInSpec = append(missingInSpec, n+flag)
			continue
		}
		specInh := strings.HasPrefix(strings.ToLower(r.Inherited), "yes")
		if specInh != bp.Inherited && !r.Shorthand && len(bp.Longhands) == 0 {
			inhMismatch = append(inhMismatch, fmt.Sprintf("%s: spec %q (%s), blink inherited=%v", n, r.Inherited, r.Module, bp.Inherited))
		}
		if r.Shorthand != (len(bp.Longhands) > 0) {
			shorthandMismatch = append(shorthandMismatch, fmt.Sprintf("%s: spec shorthand=%v (%s), blink longhands=%v", n, r.Shorthand, r.Module, bp.Longhands))
		}
		if r.Shorthand && len(bp.Longhands) > 0 {
			bl := map[string]bool{}
			for _, l := range expand(bp.Longhands, blink) {
				bl[l] = true
			}
			// Spec references that Blink's list does not reach.
			var extra []string
			for _, l := range r.SpecLonghands {
				ok := bl[l]
				if !ok {
					for _, e := range expandOne(l, blink) {
						if bl[e] {
							ok = true
						}
					}
				}
				if !ok {
					extra = append(extra, l)
				}
			}
			// Blink longhands the spec grammar/prose never mentions.
			sl := map[string]bool{}
			for _, l := range r.SpecLonghands {
				sl[l] = true
				for _, e := range expandOne(l, blink) {
					sl[e] = true
				}
			}
			var missing []string
			for _, l := range bp.Longhands {
				if !sl[l] {
					missing = append(missing, l)
				}
			}
			if len(extra) > 0 || len(missing) > 0 {
				lhMismatch = append(lhMismatch, fmt.Sprintf("%s (%s): spec mentions not in blink %v; blink longhands not in spec text %v", n, r.Module, extra, missing))
			}
		}
	}
	for _, n := range sortedKeys(db.props) {
		if blink.props[n] == nil {
			notInBlink = append(notInBlink, n+" ("+db.props[n].Module+")")
		}
	}
	section := func(title string, xs []string) {
		fmt.Fprintf(&b, "== %s (%d)\n", title, len(xs))
		for _, x := range xs {
			fmt.Fprintf(&b, "  %s\n", x)
		}
		b.WriteString("\n")
	}
	section("Blink properties with no spec propdef", missingInSpec)
	section("Blink aliases (exposed as Aliases)", aliases)
	var legacy []string
	for _, a := range sortedKeys(db.aliases) {
		bp := blink.props[a]
		switch {
		case bp == nil:
			legacy = append(legacy, fmt.Sprintf("%s -> %s (%s): Blink lacks it", a, db.aliases[a], db.aliasModule[a]))
		case bp.AliasFor == "":
			legacy = append(legacy, fmt.Sprintf("%s -> %s (%s): Blink has it as its own property", a, db.aliases[a], db.aliasModule[a]))
		case bp.AliasFor != db.aliases[a]:
			legacy = append(legacy, fmt.Sprintf("%s -> %s (%s): Blink aliases it to %s", a, db.aliases[a], db.aliasModule[a], bp.AliasFor))
		}
	}
	section(fmt.Sprintf("Spec legacy name aliases (%d) that differ from Blink", len(db.aliases)), legacy)
	section("Inherited flag mismatches", inhMismatch)
	section("Shorthand/longhand kind mismatches", shorthandMismatch)
	section("Shorthand longhand-list mismatches (spec list is a grammar+prose heuristic)", lhMismatch)
	section("Spec properties Blink does not have", notInBlink)
	var dups []string
	for _, n := range sortedKeys(db.props) {
		if r := db.props[n]; len(r.OtherDefs) > 0 {
			dups = append(dups, fmt.Sprintf("%s: %s wins over %v", n, r.Module, r.OtherDefs))
		}
	}
	section("Properties defined in several modules (winner first)", dups)
	var ext []string
	for _, n := range sortedKeys(db.props) {
		for _, e := range db.props[n].Extensions {
			ext = append(ext, n+" += "+e)
		}
	}
	section("Partial propdefs merged into the grammar", ext)
	return b.String()
}

func orOff(s string) string {
	if s == "" {
		return "off"
	}
	return s
}

func expand(ls []string, blink *blinkDB) []string {
	var out []string
	for _, l := range ls {
		out = append(out, expandOne(l, blink)...)
	}
	return out
}

func expandOne(l string, blink *blinkDB) []string {
	bp := blink.props[l]
	if bp == nil || len(bp.Longhands) == 0 {
		return []string{l}
	}
	out := []string{l}
	for _, x := range bp.Longhands {
		out = append(out, expandOne(x, blink)...)
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
